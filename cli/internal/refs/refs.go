// Package refs reads the names of repos, issues and pull requests.
package refs

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	repoName = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	number   = regexp.MustCompile(`^[1-9][0-9]*$`)
)

// ValidRepo says whether a text is an owner/repo.
func ValidRepo(repo string) bool { return repoName.MatchString(repo) }

// Ref is an issue or a pull request.
type Ref struct {
	Repo   string // owner/repo, as it was written
	Number int
}

func (r Ref) String() string { return fmt.Sprintf("%s#%d", r.Repo, r.Number) }

// Parse reads 12, #12 or owner/repo#12. Only a ref without a repo asks current for the one we are
// in. An error is the sentence for the user, about how the command was used.
func Parse(text string, current func() (string, error)) (Ref, error) {
	wrong := fmt.Errorf("not an issue ref: %s (use 12, #12 or owner/repo#12)", text)
	repo, digits, found := strings.Cut(text, "#")
	if !found {
		repo, digits = "", text
	}
	n, err := strconv.Atoi(digits)
	if err != nil || !number.MatchString(digits) {
		return Ref{}, wrong
	}
	if repo == "" {
		if repo, err = current(); err != nil || repo == "" {
			return Ref{}, fmt.Errorf("can't tell which repo #%d is in here; use owner/repo#%d", n, n)
		}
	}
	if !ValidRepo(repo) {
		return Ref{}, wrong
	}
	return Ref{Repo: repo, Number: n}, nil
}
