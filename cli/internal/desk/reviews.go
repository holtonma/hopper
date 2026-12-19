package desk

import (
	"context"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/checkout"
	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
	"github.com/holtonma/hopper/cli/internal/refs"
)

// searched is how many of rex-pair's newest reviews are searched; more take too long to ask for.
const searched = 50

// reviews are rex-pair's newest reviews.
type reviews struct {
	full bool // there can be older ones that it left out
	list []review
}

type review struct {
	run      string
	origin   string // the repo its checkout is of, in lower case, or ""
	reviewer any
	item     *jsontext.Object
}

// readReviews asks rex-pair. It is nil when there is no rex-pair, or when it has no answer.
func readReviews(ctx context.Context, limit time.Duration) *reviews {
	if !proc.Find("rex-pair") {
		return nil
	}
	// Only the answer counts, not the exit code.
	out, _ := proc.Run(ctx, proc.Cmd{Name: "rex-pair", Args: []string{"status", "--json", "--limit", strconv.Itoa(searched)}, Timeout: limit, Stop: time.Second})
	values := jsontext.NewDecoder(out)
	v, err := values.Next()
	answer, ok := v.([]any)
	if err != nil || !ok {
		return nil
	}
	if _, err := values.Next(); !errors.Is(err, io.EOF) {
		return nil
	}
	found := &reviews{full: len(answer) >= searched}
	origins := map[string]string{"": ""}
	for _, one := range objects(answer) {
		id, named := one.Get("run").(string)
		item, ok := one.Get("item").(*jsontext.Object)
		if !named || !ok {
			continue
		}
		dir, _ := one.Get("repo").(string)
		if _, known := origins[dir]; !known {
			// A folder that is gone, or that git can't read, is of no repo.
			origins[dir], _ = checkout.OriginOf(ctx, dir)
		}
		found.list = append(found.list, review{run: id, origin: origins[dir], reviewer: one.Get("reviewer"), item: item})
	}
	return found
}

var later = regexp.MustCompile(`-([1-9][0-9]{0,8})$`)

// ofItem says whether a run is a review of the item ref. refs.ReviewID says what the first one and the K-th
// one are called.
func ofItem(id, ref string) bool {
	repo, number, _ := strings.Cut(ref, "#")
	n, err := strconv.Atoi(number)
	if err != nil {
		return false // no item has a number that long
	}
	if id == refs.ReviewID(repo, n, 1) {
		return true
	}
	last := later.FindStringSubmatch(id)
	if last == nil {
		return false
	}
	k, err := strconv.Atoi(last[1])
	return err == nil && k > 1 && id == refs.ReviewID(repo, n, k)
}

// add sets review in an entry: the newest review of repo that is wanted, or null. Of repo, as two repos can
// have the same review ID: a-b/c and a/b-c do. With null, review_limit says that older ones weren't searched.
// Without rex-pair it adds nothing.
func (r *reviews) add(entry *jsontext.Object, repo string, wanted func(run string) bool) {
	if r == nil {
		return
	}
	var newest review
	latest := ""
	for _, one := range r.list {
		if one.origin != jsontext.Lower(repo) || !wanted(one.run) {
			continue
		}
		if started, _ := one.item.Get("started_at").(string); newest.item == nil || started >= latest {
			newest, latest = one, started
		}
	}
	if newest.item == nil {
		entry.Set("review", nil)
		if r.full {
			entry.Set("review_limit", searched)
		}
		return
	}
	item := newest.item
	entry.Set("review", object("run", newest.run, "kind", item.Get("kind"), "n", item.Get("n"), "outcome", item.Get("outcome"),
		"verdict", item.Get("verdict"), "reviewer", or(item.Get("reviewer"), newest.reviewer)))
}
