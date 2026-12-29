package gh

import (
	"context"
	"errors"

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
