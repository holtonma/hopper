package gh

import (
	"context"
	"errors"
	"strings"

	"github.com/holtonma/hopper/cli/internal/run"
)

// Available says whether there is a gh to run: $HOPPER_GH, or gh on PATH.
func Available(env run.Env) bool { return env.Getenv("HOPPER_GH") != "" || Installed() }

// ErrNoLogin says that GitHub answered, but not with the login of a user.
var ErrNoLogin = errors.New("GitHub gave no login")

// User asks GitHub who gh is logged in as: a real call, which gh auth status isn't. It says nothing
// to the user, also when gh takes too long, so that a wait can ask again and again quietly.
func (c *Client) User(ctx context.Context) (string, error) {
	login, err := c.retry(ctx, c.quiet, c.short, nil, "api", "user", "--jq", ".login")
	if err != nil {
		return "", err
	}
	if login == "" {
		return "", ErrNoLogin
	}
	return login, nil
}

// ErrNoStore says that gh auth status named no login for github.com.
var ErrNoStore = errors.New("gh auth status names no login for github.com")

// LoginStore says where gh keeps its login for github.com, as gh auth status names it: "keyring", a
// variable such as GH_TOKEN, or the path of gh's own file. It never asks for the token. gh fails when any
// of its accounts has a problem, so what it printed counts also then. gh 2.40 and later list every
// account, and the active one counts; older ones list one.
func (c *Client) LoginStore(ctx context.Context) (string, error) {
	var stderr strings.Builder
	out, err := c.quiet(ctx, c.one, &stderr, "auth", "status", "--hostname", "github.com")
	if store, ok := activeStore(out + "\n" + stderr.String()); ok {
		return store, nil
	}
	if err != nil {
		return "", err
	}
	return "", ErrNoStore
}

// activeStore reads gh auth status: one block for each account, from its "Logged in to github.com" line, or
// its "Failed to log in to github.com" line, which names no store that works. When gh says which account is
// active, only that one counts; else, as older gh lists one account, the first.
func activeStore(text string) (string, bool) {
	var first, store string
	found, saidActive := false, false
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.Contains(line, "Logged in to github.com"):
			store = ""
			if open := strings.LastIndex(line, "("); open >= 0 && strings.HasSuffix(strings.TrimSpace(line), ")") {
				store = strings.TrimSuffix(strings.TrimSpace(line[open+1:]), ")")
			}
			if !found {
				first, found = store, true
			}
		case strings.Contains(line, "Failed to log in to github.com"):
			store, found = "", true
		case strings.Contains(line, "Active account: true"):
			return store, store != ""
		case strings.Contains(line, "Active account:"):
			saidActive = true
		}
	}
	if saidActive {
		return "", false
	}
	return first, first != ""
}
