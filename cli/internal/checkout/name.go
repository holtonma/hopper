package checkout

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/refs"
)

const (
	nameMax = 40
	repoMax = 24
)

// stop are words that say little about what an issue is: articles, prepositions, conjunctions,
// pronouns, the verbs most titles start with, and issue jargon.
var stop = strings.Fields(`a about above after again all also an and any are as at be been before being below
between both but by can cannot could did do does doing down during each else every few for
from further had has have having here how if in into is it its itself just more most no nor
not now of off on once only onto or other our out over own same should so some such than that
the their them then there these they this those through too under until up upon very via was
we were what when where which while who why will with within without would yet you your
add adds added fix fixes fixed make makes use uses using update updates remove removes show
shows allow allows support supports stop stops check checks send sends open opens decide
default let lets get set sets run runs need needs want wants new automate automatically
better handle handles ensure improve improves change changes issue issues ref bug bugs
feature task`)

var (
	notInSlug = regexp.MustCompile(`[^a-z0-9]+`)
	usable    = regexp.MustCompile(`^[a-z0-9]{3,}$`)
	number    = regexp.MustCompile(`^[0-9]+$`)
)

// Name is a short name for work on an issue, a session or a worktree: <repo>-<keywords> within 40
// characters, or <repo>-<N> when the title gives no usable word. It is always a valid
// rex-pair open --name.
func Name(ref refs.Ref, title string) string {
	_, repo, _ := strings.Cut(ref.Repo, "/")
	repo = strings.Trim(notInSlug.ReplaceAllString(strings.ToLower(repo), "-"), "-")
	if len(repo) > repoMax {
		cut := repo[:repoMax]
		// At a whole word when the limit falls inside one: a-very-long-repository, not ...-n.
		if last := strings.LastIndexByte(cut, '-'); repo[repoMax] != '-' && last >= 0 {
			cut = cut[:last]
		}
		repo = strings.TrimSuffix(cut, "-")
	}
	if repo == "" {
		repo = "repo"
	}
	// The name already starts with the repo's own words.
	if words := keywords(title, strings.Split(repo, "-"), nameMax-len(repo)-1); words != "" {
		return repo + "-" + words
	}
	return repo + "-" + strconv.Itoa(ref.Number)
}

// keywords are the first three words of a title that say something, up to the first that doesn't fit
// in room.
func keywords(title string, repo []string, room int) string {
	all, kept := "", 0
	for _, word := range strings.FieldsFunc(title, between) {
		word = jsontext.Lower(word)
		if !usable.MatchString(word) || number.MatchString(word) || slices.Contains(stop, word) || slices.Contains(repo, word) {
			continue
		}
		if kept == 3 || len(all)+len(word) > room {
			break
		}
		all += word
		kept++
	}
	return all
}

// between says whether a character separates words: white space, or punctuation in ASCII.
func between(r rune) bool {
	return unicode.IsSpace(r) || r > ' ' && r < 0x7f && !unicode.IsLetter(r) && !unicode.IsDigit(r)
}
