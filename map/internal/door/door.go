// Package door decides who may read the map when it is open to the local network: a device that
// has opened the private link, which holds a token, and so got a cookie. The token is in a file
// that hopper map makes and replaces; this package only reads it, on every request, so a new
// token shuts everyone out at once.
package door

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// elsewhere is an address reserved for documentation, outside every local network.
const elsewhere = "192.0.2.1:9"

const (
	cookieName  = "hopper_map"
	cookieLabel = "hopper map cookie v1"
	cookieAge   = 90 * 24 * time.Hour
	tokenBytes  = 32
	fix         = "run hopper map --new-token"
)

// Door checks links and cookies against the token in a file.
type Door struct{ file string }

// Open returns the door for a token file, or an error when the file can't be used.
func Open(file string) (*Door, error) {
	d := &Door{file}
	_, err := d.token()
	return d, err
}

// token reads the token. Its errors say what to do, and never what is in the file.
func (d *Door) token() (token string, err error) {
	// Opening a named pipe would wait for somebody to write to it; this way it doesn't.
	f, err := os.OpenFile(d.file, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", fmt.Errorf("can't read the private link's token (%w); %s", err, fix)
	}
	defer func() { err = errors.Join(err, f.Close()) }()
	info, err := f.Stat()
	if err != nil {
		return "", fmt.Errorf("can't read the private link's token (%w); %s", err, fix)
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("%s isn't a regular file; %s", d.file, fix)
	}
	owner, ok := info.Sys().(*syscall.Stat_t)
	if info.Mode().Perm()&0o077 != 0 || !ok || int64(owner.Uid) != int64(os.Getuid()) {
		return "", fmt.Errorf("other users may have read the token in %s; %s", d.file, fix)
	}
	data, err := io.ReadAll(io.LimitReader(f, 64))
	if err != nil {
		return "", fmt.Errorf("can't read the private link's token (%w); %s", err, fix)
	}
	token = strings.TrimSuffix(string(data), "\n")
	raw, err := base64.RawURLEncoding.Strict().DecodeString(token)
	if err != nil || len(raw) != tokenBytes || strings.ContainsAny(token, "\r\n") {
		return "", fmt.Errorf("the token in %s is damaged; %s", d.file, fix)
	}
	return token, nil
}

// Link says whether a link's token is the current one.
func (d *Door) Link(given string) bool {
	token, err := d.token()
	return err == nil && same(given, token)
}

// Cookie says whether a request has the current cookie. A browser may send more than one of
// the name, so each is tried.
func (d *Door) Cookie(r *http.Request) bool {
	cookies := r.CookiesNamed(cookieName)
	if len(cookies) == 0 {
		return false
	}
	token, err := d.token()
	if err != nil {
		return false
	}
	want, found := cookieValue(token), false
	for _, c := range cookies {
		found = same(c.Value, want) || found
	}
	return found
}

// NewCookie returns the cookie for a device that opened the link with this token. It can't be
// Secure: the map is served over plain HTTP.
func NewCookie(token string) *http.Cookie {
	return &http.Cookie{
		Name: cookieName, Value: cookieValue(token), Path: "/", MaxAge: int(cookieAge / time.Second),
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	}
}

// cookieValue is made from the token, so a new token ends every cookie, and a copied cookie
// can't be turned back into a link.
func cookieValue(token string) string {
	mac := hmac.New(sha256.New, []byte(token))
	mac.Write([]byte(cookieLabel))
	return base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// same compares in a time that doesn't depend on where the two differ, nor on their lengths.
func same(a, b string) bool {
	x, y := sha256.Sum256([]byte(a)), sha256.Sum256([]byte(b))
	return subtle.ConstantTimeCompare(x[:], y[:]) == 1
}

// Links returns the private links to the map on a port: by this machine's name, when it has
// one, and by its address on the local network, when it is on one.
func (d *Door) Links(ctx context.Context, name string, port int) ([]string, error) {
	token, err := d.token()
	if err != nil {
		return nil, err
	}
	var hosts []string
	if name != "" {
		hosts = append(hosts, name)
	}
	if address := localAddress(ctx, elsewhere); address != "" {
		hosts = append(hosts, address)
	}
	if len(hosts) == 0 {
		hosts = []string{"localhost"}
	}
	var links []string
	for _, host := range hosts {
		link := url.URL{
			Scheme: "http", Host: net.JoinHostPort(host, strconv.Itoa(port)), Path: "/",
			RawQuery: url.Values{"t": {token}}.Encode(),
		}
		links = append(links, link.String())
	}
	return links, nil
}

// localAddress is this machine's address on the network that its traffic to an address leaves by,
// or "" when there is none. "Connecting" UDP only picks a route: nothing is sent.
func localAddress(ctx context.Context, to string) string {
	conn, err := (&net.Dialer{}).DialContext(ctx, "udp4", to)
	if err != nil {
		return ""
	}
	address, ok := conn.LocalAddr().(*net.UDPAddr)
	if err := conn.Close(); err != nil || !ok {
		return ""
	}
	return address.IP.String()
}
