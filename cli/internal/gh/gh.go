// Package gh asks GitHub, through the gh command. It is the only package that starts gh, so every
// call is here: a step of the move to Go (#56) adds its calls in a file of its own.
//
// Values always travel as arguments of their own (gh's -f and -F fields), never inside a query.
// Queries are named (query HopperX), and the mock gh in the tests answers them by name.
package gh

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/clock"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/run"
)

const (
	oneCall  = 2 * time.Minute
	allPages = 5 * time.Minute // gh asks for one page after another
)

// ErrMissing says that GitHub has no such thing (HTTP 404).
var ErrMissing = errors.New("GitHub has no such thing")

// Client asks GitHub as the user that gh is logged in as.
type Client struct {
	env     run.Env
	program string
	one     time.Duration // for one call
	short   time.Duration // for a question that someone waits for
}

// New returns a Client that runs $HOPPER_GH, or else gh.
func New(env run.Env) *Client {
	program := env.Getenv("HOPPER_GH")
	if program == "" {
		program = "gh"
	}
	if env.Clock.Sleep == nil {
		env.Clock.Sleep = clock.Real().Sleep
	}
	return &Client{env: env, program: program, one: oneCall, short: 8 * time.Second}
}

// Installed says whether gh is on PATH.
func Installed() bool { return proc.Find("gh") }

// GraphQL sends a query or a mutation. args are gh's: -f name=text, -F name=number, --jq filter.
// What gh says about a failure goes to the user. Only a query is tried again.
func (c *Client) GraphQL(ctx context.Context, query string, args ...string) (string, error) {
	args = append([]string{"api", "graphql", "-f", "query=" + query}, args...)
	if strings.HasPrefix(query, "query ") {
		return c.call(ctx, c.one, c.env.Stderr, args...)
	}
	return c.write(ctx, c.env.Stderr, args...)
}

// pages gets every page of a list from the REST API. What gh says about a failure goes to the user.
func (c *Client) pages(ctx context.Context, args ...string) (string, error) {
	return c.call(ctx, allPages, c.env.Stderr, append([]string{"api", "--paginate"}, args...)...)
}

// once runs gh and returns what it printed, without the line ends at the end. Reads use call.
func (c *Client) once(ctx context.Context, limit time.Duration, stderr io.Writer, args ...string) (string, error) {
	out, err := c.quiet(ctx, limit, stderr, args...)
	c.slow(limit, err)
	return out, err
}

// slow tells the user when err says that gh took too long.
func (c *Client) slow(limit time.Duration, err error) {
	if errors.Is(err, proc.ErrTimeout) {
		c.env.Note(fmt.Sprintf("gh didn't answer in %s; check your network and try again.", limit))
	}
}

// quiet is once without a word to the user about a gh that takes too long.
func (c *Client) quiet(ctx context.Context, limit time.Duration, stderr io.Writer, args ...string) (string, error) {
	out, err := proc.Run(ctx, proc.Cmd{Name: c.program, Args: args, Stderr: stderr, Unset: proc.HopperOnly, Timeout: limit})
	return strings.TrimRight(string(out), "\n"), err
}

// CurrentRepo returns the owner/repo of the folder we are in.
func (c *Client) CurrentRepo(ctx context.Context) (string, error) {
	return c.call(ctx, c.one, nil, "repo", "view", "--json", "nameWithOwner", "-q", ".nameWithOwner")
}

const defaultBranch = `query HopperDefaultBranch($owner: String!, $name: String!) {
  repository(owner: $owner, name: $name) { defaultBranchRef { name } }
}`

// DefaultBranch returns the name of a repo's default branch. A repo without one is an error.
func (c *Client) DefaultBranch(ctx context.Context, repo string) (string, error) {
	owner, name, _ := strings.Cut(repo, "/")
	branch, err := c.GraphQL(ctx, defaultBranch, "-f", "owner="+owner, "-f", "name="+name,
		"--jq", ".data.repository.defaultBranchRef.name // empty")
	if err == nil && branch == "" {
		err = fmt.Errorf("%s has no default branch", repo)
	}
	return branch, err
}

// SettingsPath is where a repo has its train settings.
const SettingsPath = ".hopper/conductor.json"

// SettingsFile returns the train settings that are committed on a branch, or ErrMissing. The user
// doesn't see what gh says: the caller has a better sentence.
func (c *Client) SettingsFile(ctx context.Context, repo, branch string) (string, error) {
	var said bytes.Buffer
	text, err := c.call(ctx, c.one, &said, "api", "-H", "Accept: application/vnd.github.raw",
		"repos/"+repo+"/contents/"+SettingsPath+"?ref="+url.QueryEscape(branch))
	if err != nil && strings.Contains(text+said.String(), "HTTP 404") {
		return "", ErrMissing
	}
	return text, err
}
