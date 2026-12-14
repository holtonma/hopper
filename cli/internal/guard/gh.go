package guard

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// unknownRepo is a target that can't be told; it counts as every enabled repo.
const unknownRepo = "?"

func shown(repo string) string {
	if repo == unknownRepo {
		return "unknown repo"
	}
	return repo
}

func sayMerge(repo string) string {
	return "merging into a release-train repo goes only through hopper train depart (" + shown(repo) + ")."
}

const (
	sayAliases = "aliases for merging or pushing aren't allowed while release trains are on; ask the owner."
	sayGraphQL = "merging through the GitHub API is blocked while release trains are on; use hopper train depart."
	sayQuery   = "the release-train guard can't read this GraphQL query; write it out in the command."
	sayGhWhat  = "the release-train guard can't tell what this gh command does; write it out."
)

// blocked says that the target is enabled or unknown.
func (c *checker) blocked(repo string) bool { return repo == unknownRepo || c.enabled(repo) }

// aliasDangerous says that an alias text merges, pushes or deploys.
func (c *checker) aliasDangerous(text string) bool {
	text = strings.ToLower(text)
	return strings.Contains(text, "merge") || strings.Contains(text, "push") ||
		slices.ContainsFunc(c.blocks, func(block string) bool { return strings.Contains(text, strings.ToLower(block)) })
}

// repoName is the owner/repo of what -R takes: [HOST/]OWNER/REPO or a URL.
func repoName(w word) string {
	text := w.text
	if _, rest, ok := strings.Cut(text, "://"); ok {
		text = rest
	}
	parts := strings.Split(strings.TrimSuffix(strings.Trim(text, "/"), ".git"), "/")
	if len(parts) < 2 || !w.known() {
		return unknownRepo
	}
	if len(parts) > 2 { // with a host first
		parts = parts[1:]
	}
	return parts[0] + "/" + parts[1]
}

// repoFlag reads -R at args[i], in every form gh takes: its value and how many words it is, 0 when
// it is something else. The letters are the one-letter flags without a value that may stand before
// the R.
func repoFlag(args []word, i int, letters string) (string, int) {
	text := args[i].text
	if value, ok := strings.CutPrefix(text, "--repo="); ok {
		return repoName(part(args[i], value)), 1
	}
	if text != "--repo" {
		if !strings.HasPrefix(text, "-") || strings.HasPrefix(text, "--") {
			return "", 0
		}
		rest, ok := strings.CutPrefix(strings.TrimLeft(text[1:], letters), "R")
		if !ok {
			return "", 0
		}
		if value := strings.TrimPrefix(rest, "="); value != "" {
			return repoName(part(args[i], value)), 1
		}
	}
	if i+1 >= len(args) {
		return unknownRepo, 2
	}
	return repoName(args[i+1]), 2
}

// skipFlags skips the flags before a subcommand, and returns the repos that -R names there.
func skipFlags(args []word) (repos []string, rest []word) {
	i := 0
	for i < len(args) && args[i].isFlag() {
		repo, n := repoFlag(args, i, "")
		if n > 0 {
			repos = append(repos, repo)
		}
		i += max(n, 1)
	}
	return repos, args[min(i, len(args)):]
}

func (c *checker) checkGh(one call, text string, sc scope) string {
	targets, args := skipFlags(one.args)
	if len(args) == 0 {
		return ""
	}
	if !args[0].known() && !one.guess {
		return sayGhWhat
	}
	defer c.changed.noteGh(args)
	switch args[0].text {
	case "alias":
		if len(args) > 1 && (args[1].text == "set" || args[1].text == "import") && c.aliasDangerous(join(args)) {
			return sayAliases
		}
	case "pr":
		return c.checkPr(one, args[1:], targets, sc)
	case "api":
		return c.checkAPI(one, args[1:], text, sc)
	}
	return ""
}

func (c *checker) checkPr(one call, args []word, targets []string, sc scope) string {
	more, args := skipFlags(args)
	targets = append(targets, more...)
	if len(args) == 0 {
		return ""
	}
	if !args[0].known() && !one.guess {
		if len(targets) > 0 && !slices.ContainsFunc(targets, c.blocked) {
			return ""
		}
		return sayGhWhat
	}
	if args[0].text != "merge" {
		return ""
	}
	values := []string{"-b", "--body", "-F", "--body-file", "-t", "--subject", "-A", "--author-email", "--match-head-commit"}
	for i := 1; i < len(args); i++ {
		if repo, n := repoFlag(args, i, "dmrs"); n > 0 {
			targets = append(targets, repo)
			i += n - 1
		} else if slices.Contains(values, args[i].text) {
			i++
		} else if repo, ok := pullRepo(args[i]); ok {
			targets = append(targets, repo)
		}
	}
	if len(targets) == 0 {
		targets = []string{c.ghTarget(one, sc)}
	}
	if i := slices.IndexFunc(targets, c.blocked); i >= 0 {
		return sayMerge(targets[i])
	}
	return ""
}

var pullURL = regexp.MustCompile(`^(?i:https?://)?[^/=]+/([^/]+/[^/]+)/pull/`)

// pullRepo is the repo of a pull request's URL. Anything else, also a variable, is taken for a number
// or a branch, which is looked up in the repo that gh uses here.
func pullRepo(w word) (string, bool) {
	found := pullURL.FindStringSubmatch(w.text)
	if w.isFlag() {
		return "", false
	}
	if !w.known() && strings.Contains(w.text, "/pull/") && (found == nil || strings.ContainsAny(found[1], "$`")) {
		return unknownRepo, true
	}
	if found == nil {
		return "", false
	}
	return found[1], true
}

// ghTarget is the repo that a bare gh uses: GH_REPO, then what gh repo set-default chose, then the
// only GitHub remote. Unknown when it can't be told, or when several remotes have an enabled one.
func (c *checker) ghTarget(one call, sc scope) string {
	for _, a := range slices.Backward(one.env) {
		if a.name == "GH_REPO" {
			return repoName(a.value)
		}
	}
	if sc.assigned["GH_REPO"] || sc.dir == "" || c.changed.settings || c.changed.gh {
		return unknownRepo
	}
	if line, ok := c.git(sc.dir, "config", "--get-regexp", `^remote\..*\.gh-resolved$`); ok {
		line, _, _ = strings.Cut(line, "\n")
		key, value, _ := strings.Cut(line, " ")
		if strings.Contains(value, "/") { // another repo than the remote's
			return repoName(plain(value))
		}
		name := strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".gh-resolved")
		address, _ := c.git(sc.dir, "config", "--get", "remote."+name+".url")
		if repo, ok := githubRepo(address); ok {
			return repo
		}
		return unknownRepo
	}
	lines, _ := c.git(sc.dir, "config", "--get-regexp", `^remote\..*\.url$`)
	var repos []string
	for line := range strings.Lines(lines) {
		_, address, _ := strings.Cut(strings.TrimSpace(line), " ")
		if repo := c.repoOf(address); repo != notGitHub {
			repos = append(repos, repo)
		}
	}
	if len(repos) == 0 || len(repos) > 1 && slices.ContainsFunc(repos, c.blocked) {
		return unknownRepo
	}
	return repos[0]
}

// request is what a gh api command asks for.
type request struct {
	path   word
	method word // empty when none is given
	fields []word
	file   bool // --input: the body comes from a file
	unsure bool // options that can't be told
}

func readRequest(args []word) request {
	var r request
	found := false
	for i := 0; i < len(args); i++ {
		w := args[i]
		text := w.text
		if w.isFlag() && !strings.HasPrefix(text, "--") { // -iX PUT: -i takes no value
			text = "-" + strings.TrimLeft(text[1:], "i")
		}
		name, value, attached := strings.Cut(text, "=")
		if !strings.HasPrefix(name, "--") && len(name) > 1 && w.isFlag() {
			value, attached = strings.TrimPrefix(text[2:], "="), len(text) > 2
			name = name[:2]
		}
		take := func() word {
			if attached {
				return part(w, value)
			}
			if i++; i < len(args) {
				return args[i]
			}
			return word{}
		}
		switch name {
		case "-X", "--method":
			r.method = take()
		case "-f", "-F", "--field", "--raw-field":
			r.fields = append(r.fields, take())
		case "--input":
			r.file = true
			take()
		case "-H", "--header", "-q", "--jq", "-t", "--template", "--hostname", "--cache", "-p", "--preview":
			take()
		default:
			switch {
			case w.isFlag():
				r.unsure = r.unsure || unknownFlag(w)
			case w.onlyUnknown() && w.splits(): // $ARGS may hold options too
				r.unsure = true
				if !found {
					r.path = w
				}
			case !found || !strings.Contains(r.path.text, "/"): // after an unknown option, its value can come first
				r.path, found = w, true
			}
		}
	}
	return r
}

// reads says that the request changes nothing.
func (r request) reads() bool {
	if r.unsure {
		return false
	}
	if r.method.text == "" {
		return len(r.fields) == 0 && !r.file
	}
	method := strings.ToLower(r.method.text)
	return method == "get" || method == "head"
}

var (
	mutation  = regexp.MustCompile(`(?is)mutation.*(merge|updateref|createcommitonbranch|deleteref)|(merge|updateref|createcommitonbranch|deleteref).*mutation`)
	mergePath = regexp.MustCompile(`/merges?$|/merge/|/auto-merge`)
	// harmless are the parts of the API that can't change a branch, whatever follows them.
	harmless = regexp.MustCompile(`/(issues|labels|comments|statuses|check-runs|check-suites|actions|releases|hooks|deployments|milestones|reviews|requested_reviewers|search|user|gists|notifications|projects)(/|$)`)
)

func (c *checker) checkAPI(one call, args []word, text string, sc scope) string {
	r := readRequest(args)
	address, _, _ := strings.Cut(r.path.text, "?")
	if host := "https://api.github.com/"; len(address) > len(host) && strings.EqualFold(address[:len(host)], host) {
		address = address[len(host):]
	}
	if decoded, err := url.PathUnescape(address); err == nil {
		address = decoded
	}
	address = "/" + strings.TrimPrefix(address, "/")
	if address == "/graphql" {
		return c.checkQuery(one, r, join(args), text)
	}
	if r.reads() {
		return ""
	}
	target := c.apiTarget(one, r.path, address, sc)
	if !c.blocked(target) {
		return ""
	}
	lower := strings.ToLower(address)
	const heads = "/git/refs/heads/"
	branch := ""
	switch {
	case mergePath.MatchString(lower):
		return sayMerge(target)
	case strings.Contains(lower, heads):
		branch = address[strings.Index(lower, heads)+len(heads):]
		if !r.path.known() {
			branch = "*"
		}
	case r.file && (strings.HasSuffix(lower, "/git/refs") || strings.Contains(lower, "/contents/")):
		branch = "*" // the file says which; fields only go into the address then
	case strings.HasSuffix(lower, "/git/refs"):
		branch = "*"
		if name, ok := strings.CutPrefix(field(r.fields, "ref"), "refs/heads/"); ok {
			branch = name
		}
	case strings.Contains(lower, "/contents/"):
		branch = strings.TrimPrefix(field(r.fields, "branch"), "refs/heads/")
	case !one.guess && !r.path.known() && !harmless.MatchString(lower):
		return sayGhWhat
	default:
		return ""
	}
	if branch == "*" || slices.Contains(c.defaults(target), branch) {
		return "changes to a release-train repo's default branch go only through hopper train depart (" + shown(target) + ")."
	}
	return ""
}

// field is the value of a request's field, or * when it is missing or can't be told.
func field(fields []word, name string) string {
	value := "*"
	for _, w := range fields {
		if rest, ok := strings.CutPrefix(w.text, name+"="); ok {
			if !w.known() || strings.HasPrefix(rest, "@") {
				return "*"
			}
			value = rest
		}
	}
	return value
}

// checkQuery looks for a mutation that changes a branch. A query that is in a variable is judged by
// the whole command, where the variable got its text; one in a file can't be read here.
func (c *checker) checkQuery(one call, r request, args, text string) string {
	if mutation.MatchString(args) {
		return sayGraphQL
	}
	file := r.file
	for _, w := range r.fields {
		value, ok := strings.CutPrefix(w.text, "query=")
		if ok && !w.known() && mutation.MatchString(text) {
			return sayGraphQL
		}
		file = file || ok && strings.HasPrefix(value, "@")
	}
	if file && !one.guess {
		return sayQuery
	}
	return ""
}

func (c *checker) apiTarget(one call, w word, address string, sc scope) string {
	for _, name := range []string{"{owner}", "{repo}", ":owner", ":repo"} {
		if strings.Contains(address, name) {
			return unknownRepo
		}
	}
	parts := strings.Split(address, "/") // "", repos, owner, repo, ...
	if strings.EqualFold(parts[1], "repos") && len(parts) >= 5 {
		if !w.known() && strings.ContainsAny(parts[2]+parts[3], "$`") {
			return unknownRepo
		}
		return parts[2] + "/" + parts[3]
	}
	if !w.known() {
		return unknownRepo
	}
	return c.ghTarget(one, sc)
}
