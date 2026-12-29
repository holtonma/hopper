package overview

import (
	"errors"
	"net/url"
	"path"
	"runtime"
	"strconv"
	"strings"

	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/screens"
)

// This file is the only other one of the board that starts a program: the browser, for o. It starts one
// fixed opener (open on macOS, xdg-open elsewhere) with one argument, an address that hopper built itself
// on https://github.com/ from a repo name and a number, never one from GitHub's answers. Without a browser,
// or over ssh, the board shows the address to copy instead.

// What the opener's choice and start depend on; the tests replace them.
var (
	goos         = runtime.GOOS
	findProgram  = proc.Find
	startProgram = proc.Start
)

// githubURL is the address of an issue or a pull request on GitHub, or an error when the repo or the number
// isn't one that the board would build an address of.
func githubURL(repo string, number int, pull bool) (string, error) {
	owner, name, _ := strings.Cut(repo, "/")
	if !validRepo(repo) || owner == "." || owner == ".." || name == "." || name == ".." || number < 1 || number > maxNumber {
		return "", errors.New("not an item of GitHub: " + repo + "#" + strconv.Itoa(number))
	}
	kind := "issues"
	if pull {
		kind = "pull"
	}
	text := "https://github.com/" + repo + "/" + kind + "/" + strconv.Itoa(number)
	u, err := url.Parse(text)
	if err != nil || u.Scheme != "https" || u.Host != "github.com" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		u.Opaque != "" || path.Clean(u.Path) != u.Path || u.String() != text {
		return "", errors.New("not an address on GitHub: " + text)
	}
	return text, nil
}

// openerFor is the program that opens a browser here, or "" when there is none: over ssh, on Linux without
// a display, or when it isn't installed.
func openerFor(getenv func(string) string) string {
	for _, name := range []string{"SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY"} {
		if getenv(name) != "" {
			return ""
		}
	}
	opener := "xdg-open"
	switch goos {
	case "darwin":
		opener = "open"
	case "linux", "freebsd", "openbsd", "netbsd":
		if getenv("DISPLAY") == "" && getenv("WAYLAND_DISPLAY") == "" {
			return ""
		}
	default:
		return ""
	}
	if !findProgram(opener) {
		return ""
	}
	return opener
}

// startOpener starts the opener with the address as its one argument, and no shell. It reads nothing, its
// output goes nowhere, and nobody waits for it, so it can't draw over the board.
func startOpener(opener, address string) error {
	switch opener {
	case "open":
		return startProgram(proc.Cmd{Name: "open", Args: []string{address}})
	case "xdg-open":
		return startProgram(proc.Cmd{Name: "xdg-open", Args: []string{address}})
	}
	return errors.New("not an opener: " + opener)
}

// browse opens an issue or a pull request in a browser, or shows its address when it can't.
func (b *board) browse(req screens.Request) {
	address, err := githubURL(req.Repo, req.Number, req.Pull)
	if err != nil {
		return
	}
	opener := openerFor(b.env.Getenv)
	if opener == "" || startOpener(opener, address) != nil {
		b.app.ShowAddress(address)
	}
}
