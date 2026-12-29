package train

import (
	"regexp"
	"strings"
	"time"

	"github.com/holtonma/hopper/cli/internal/jsontext"
	"github.com/holtonma/hopper/cli/internal/proc"
)

// What production shows: the version URL and the health checks, read with curl from PATH as the shell read them,
// so that a test's curl answers for the site.

// curlWithin is more than curl's own --max-time 20.
const curlWithin = time.Minute

// curl runs curl with args and returns what it printed, and whether it succeeded.
func (d *departure) curl(args ...string) (string, bool) {
	out, err := proc.Run(d.ctx, proc.Cmd{Name: "curl", Args: args, Unset: proc.HopperOnly, Timeout: curlWithin, Stdin: strings.NewReader("")})
	return string(out), err == nil
}

// httpCode is http_code: the status code a URL answers with, or 000 when there was no whole answer. curl prints 000
// itself then, and also fails.
func (d *departure) httpCode(url string) string {
	code, ok := d.curl("-sS", "-o", "/dev/null", "-w", "%{http_code}", "--max-time", "20", url)
	if !ok || code == "" {
		return "000"
	}
	return code
}

// httpCodeWait is http_code_wait: httpCode, tried again for minutes while there is no answer at all.
func (d *departure) httpCodeWait(url string, minutes int64) (_ string, err error) {
	defer d.endIfStopped(&err)
	w := d.startWait()
	for {
		code := d.httpCode(url)
		if code != "000" || w.waited >= minutes*60 {
			return code, nil
		}
		if err := w.tick(true); err != nil {
			return "", err
		}
	}
}

// probeVersion is probe_version: the version URL read once. It is true when it shows sha, whole or its first 7
// characters. versionBody is the answer, "" when there was none.
func (d *departure) probeVersion(url, sha string) bool {
	body, ok := d.curl("-fsS", "--max-time", "20", url)
	if !ok {
		body = ""
	}
	d.versionBody = strings.TrimRight(body, "\n") // as $(...) kept it
	return strings.Contains(d.versionBody, sha) || strings.Contains(d.versionBody, short(sha))
}

// versionTick is version_tick: the pause after a version URL poll, longer each time when there was no answer.
func (d *departure) versionTick(w *waiter) error { return w.tick(d.versionBody == "") }

// waitVersion is wait_version: the version URL polled until it shows sha. It is false when that didn't happen.
func (d *departure) waitVersion(url, sha string, minutes int64) (_ bool, err error) {
	defer d.endIfStopped(&err)
	w := d.startWait()
	for {
		if d.probeVersion(url, sha) {
			return true, nil
		}
		if w.waited >= minutes*60 {
			return false, nil
		}
		if err := d.versionTick(w); err != nil {
			return false, err
		}
	}
}

// hexWord is a word of a version answer that may be a commit.
var hexWord = regexp.MustCompile(`[0-9a-f]{7,40}`)

// probeLive is probe_live: probeVersion, but a newer commit of the default branch that contains sha counts too, since
// someone may have merged by hand since. liveSHA is the commit that is live. Not for a rollback: the train being
// rolled back contains the commit before it. liveSeen is the last answer already looked at.
func (d *departure) probeLive(url, sha, branch, dir string) bool {
	d.liveSHA = ""
	if d.probeVersion(url, sha) {
		d.liveSHA = sha
		return true
	}
	if d.versionBody == "" || d.versionBody == d.liveSeen {
		return false
	}
	if d.fetchOrigin(dir) {
		d.liveSeen = d.versionBody
	}
	words := []string{}
	for _, line := range strings.Split(d.versionBody, "\n") {
		words = append(words, hexWord.FindAllString(line, -1)...)
	}
	for _, word := range words[:min(len(words), 50)] {
		c, err := d.git(dir, "rev-parse", "-q", "--verify", word+"^{commit}")
		if err != nil {
			continue
		}
		if d.isAncestor(dir, sha, c) && d.isAncestor(dir, c, "refs/remotes/origin/"+branch) {
			d.liveSHA = c
			return true
		}
	}
	return false
}

// offCommit is off_commit: is production off sha? 0 when it answers and shows neither sha nor a newer commit that
// contains it; 1 when it shows one; 2 when that can't be known after tries: no answer, or no fetch to look the answer
// up in.
func (d *departure) offCommit(url, sha, branch, dir string, tries int64) (_ int, err error) {
	defer d.endIfStopped(&err)
	for i := int64(1); i <= tries; i++ {
		d.liveSeen = ""
		if d.probeLive(url, sha, branch, dir) {
			return 1, nil
		}
		if d.versionBody != "" && d.liveSeen == d.versionBody {
			return 0, nil
		}
		if i < tries {
			if err := d.sleep(int64(d.pollSeconds()) * i); err != nil {
				return 2, err
			}
		}
	}
	return 2, nil
}

// waitLive is wait_live: probeLive until it says yes, for minutes.
func (d *departure) waitLive(url, sha string, minutes int64, branch, dir string) (_ bool, err error) {
	defer d.endIfStopped(&err)
	d.liveSeen = ""
	w := d.startWait()
	for {
		if d.probeLive(url, sha, branch, dir) {
			return true, nil
		}
		if w.waited >= minutes*60 {
			return false, nil
		}
		if err := d.versionTick(w); err != nil {
			return false, err
		}
	}
}

// verifySHA is verify_sha: the deployed site shows sha, or a newer commit that contains it, and answers. The deploy
// has finished, so the version gets only a short grace period, for caches and the CDN. It sets liveSHA, and
// versionMissing when the version never showed; whyFailed says what failed.
func (d *departure) verifySHA(s *jsontext.Object, sha, branch, dir string) (bool, error) {
	d.versionMissing = false
	v := deployVerify(s)
	version, health := raw(v.Get("version_url")), raw(v.Get("health_url"))
	grace := minutesOf(v.Get("grace_minutes"), 3)
	live, err := d.waitLive(version, sha, grace, branch, dir)
	if err != nil {
		return false, err
	}
	if !live {
		d.versionMissing = true
		d.whyFailed = version + " didn't show " + short(sha) + " within " + itoa64(grace) + " minutes of the deploy finishing"
		return false, nil
	}
	urls := []string{health}
	if pages, ok := v.Get("pages").([]any); ok {
		for _, p := range pages {
			if u := raw(p); u != "" {
				urls = append(urls, u)
			}
		}
	}
	for _, url := range urls {
		code, err := d.httpCodeWait(url, grace)
		if err != nil {
			return false, err
		}
		if len(code) != 3 || code[0] != '2' {
			d.whyFailed = url + " answered " + code
			return false, nil
		}
	}
	return true, nil
}

// deployVerify is the settings' deploy.verify.
func deployVerify(s *jsontext.Object) *jsontext.Object {
	return jsontext.Child(jsontext.Child(s, "deploy"), "verify")
}

// ---- git in the release folder, as the shell ran it

// gitWithinRead is how long a plain git read may take.
const gitWithinRead = 10 * time.Minute

// git runs a plain git read in dir (git -C DIR ...), without the train's environment, and returns what it printed.
func (d *departure) git(dir string, args ...string) (string, error) {
	out, err := proc.Run(d.ctx, proc.Cmd{Name: "git", Args: append([]string{"-C", dir}, args...), Unset: proc.HopperOnly,
		Timeout: gitWithinRead, Stdin: strings.NewReader("")})
	return strings.TrimRight(string(out), "\n"), err
}

// isAncestor is git merge-base --is-ancestor.
func (d *departure) isAncestor(dir, a, b string) bool {
	_, err := d.git(dir, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// fetchOrigin is fetch_origin: git fetch -q origin in dir, all it says going to the train's log.
func (d *departure) fetchOrigin(dir string) bool {
	return d.te.origin(d.ctx, dir, d.dlog(), "fetch", "-q", "origin") == nil
}

// fetchRetried is retry fetch_origin.
func (d *departure) fetchRetried(dir string) (bool, error) {
	return d.retry(func() bool { return d.fetchOrigin(dir) })
}

// checkoutSHA is checkout_sha: dir on exactly sha (detached), fetched from origin, so a command run there sees that
// commit's files.
func (d *departure) checkoutSHA(dir, sha string) (bool, error) {
	ok, err := d.fetchRetried(dir)
	if err != nil || !ok {
		return false, err
	}
	return d.te.gitIn(d.ctx, dir, d.dlog(), "switch", "-q", "--discard-changes", "--detach", sha) == nil, d.alive()
}

// minutesOf is a number of minutes from the settings, as the shell's arithmetic read `.x // DEFAULT`.
func minutesOf(v any, otherwise int64) int64 {
	if !jsontext.Given(v) {
		return otherwise
	}
	n, err := parseWhole(jsontext.Text(v))
	if err != nil {
		return otherwise
	}
	return n
}
