package livemap

import (
	"crypto/rand"
	"encoding/base64"
	"os"
	"regexp"

	"github.com/holtonma/hopper/cli/internal/mapserver"
	"github.com/holtonma/hopper/cli/internal/run"
)

// The private link of --lan. The token is made here, since the server never writes a file. The server reads
// it on every request, so a new one counts at once. It never goes into an argument or a message.

func tokenFile(dir string) string { return dir + "/token" }

var tokenText = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// random is crypto/rand's Read; the tests make it fail.
var random = rand.Read

// newToken puts 32 random bytes in the token file, as base64url, for this user only.
func newToken(env run.Env) error {
	dir, err := mapserver.Dir(env)
	if err != nil {
		return fail(err.Error())
	}
	file := tokenFile(dir)
	if info, err := os.Stat(file); err == nil && info.IsDir() {
		return fail(file + " is a folder; remove it and run this again.")
	}
	bytes := make([]byte, 32)
	if _, err := random(bytes); err != nil {
		return fail("couldn't make a token; check that head, base64 and tr work here.")
	}
	token := base64.RawURLEncoding.EncodeToString(bytes)
	if !tokenText.MatchString(token) {
		return fail("couldn't make a token; check that head, base64 and tr work here.")
	}
	if os.MkdirAll(dir, 0o700) != nil || publishPrivate(file, token+"\n") != nil {
		return fail("can't write the token in " + dir + "; check that the folder is yours.")
	}
	return nil
}
