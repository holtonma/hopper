package guard

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// folders answers questions about the trains folder.
type folders struct {
	home, state, trains string
}

// resolve cleans a path and resolves the links in its longest part that exists.
func resolve(name string) string { return resolveWithin(name, 40) }

// resolveWithin follows at most that many links whose target doesn't exist: writing to one makes it.
func resolveWithin(name string, links int) string {
	name = filepath.Clean(name)
	rest := ""
	for dir := name; ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if target, err := os.Readlink(dir); err == nil && links > 0 {
			if !filepath.IsAbs(target) {
				target = filepath.Join(resolveWithin(filepath.Dir(dir), links-1), target)
			}
			return resolveWithin(filepath.Join(target, rest), links-1)
		}
		if dir == "/" || dir == "." {
			return name
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// inside says that name is folder or something in it. Case doesn't count: macOS ignores it.
func inside(name, folder string) bool {
	name, folder = strings.ToLower(name), strings.ToLower(folder)
	return name == folder || strings.HasPrefix(name, strings.TrimSuffix(folder, "/")+"/")
}

// underTrains says that the absolute path is in the trains folder.
func (f folders) underTrains(name string) bool {
	return inside(filepath.Clean(name), filepath.Clean(f.trains)) || inside(resolve(name), resolve(f.trains))
}

// holdsTrains says that the trains folder is at or under the path.
func (f folders) holdsTrains(name string) bool {
	return inside(filepath.Clean(f.trains), filepath.Clean(name)) || inside(resolve(f.trains), resolve(name))
}

// underRecords says that the absolute path is in a folder of rex-pair's review records.
func underRecords(name string) bool {
	return slices.ContainsFunc([]string{filepath.Clean(name), resolve(name)}, func(name string) bool {
		return slices.Contains(strings.Split(strings.ToLower(name), "/"), "rex-pair-reviews")
	})
}

// pathOf is a word as an absolute path, or "" when it doesn't look like one.
func (f folders) pathOf(text, dir string) string {
	if text == "~" {
		text = f.home
	} else if rest, ok := strings.CutPrefix(text, "~/"); ok {
		text = f.home + "/" + rest
	}
	text = strings.NewReplacer("${HOME}", f.home, "$HOME", f.home,
		"${XDG_STATE_HOME}", f.state, "$XDG_STATE_HOME", f.state).Replace(text)
	if strings.HasPrefix(text, "/") {
		return text
	}
	if dir != "" && strings.Contains(text, "/") {
		return dir + "/" + text
	}
	return ""
}

// pathsIn are the paths that a word may name: itself, and what follows the = of --flag=PATH.
func (f folders) pathsIn(text, dir string) []string {
	texts := []string{text}
	if _, value, ok := strings.Cut(text, "="); ok {
		texts = append(texts, value)
	}
	var found []string
	for _, text := range texts {
		name := f.pathOf(text, dir)
		if name == "" && dir != "" && text != "" { // a name without a / counts when there is such a file
			if _, err := os.Lstat(dir + "/" + text); err == nil {
				name = dir + "/" + text
			}
		}
		if name != "" {
			found = append(found, name)
		}
	}
	return found
}

// globReach says whether a word with a pattern in it can name something in the trains folder, or a
// folder that holds it.
func (f folders) globReach(w word, dir string) (under, holds bool) {
	if !w.globs() {
		return false, false
	}
	var pattern strings.Builder
	for _, p := range w.pieces {
		switch {
		case p.unknown:
			pattern.WriteString("\x00") // matches no name of ours
		case p.quoted:
			pattern.WriteString(escapeGlob(p.text))
		default:
			pattern.WriteString(p.text)
		}
	}
	text := pattern.String()
	if !strings.HasPrefix(text, "/") {
		if dir == "" {
			return false, false
		}
		text = escapeGlob(dir) + "/" + text
	}
	parts := strings.Split(strings.Trim(path.Clean(text), "/"), "/")
	for _, folder := range []string{filepath.Clean(f.trains), resolve(f.trains)} {
		names := strings.Split(strings.Trim(folder, "/"), "/")
		fits := true
		for i := 0; i < min(len(parts), len(names)); i++ {
			fits = fits && globMatch(parts[i], names[i])
		}
		under = under || (fits && len(parts) >= len(names))
		holds = holds || (fits && len(parts) <= len(names))
	}
	return under, holds
}

func escapeGlob(text string) string {
	return strings.NewReplacer(`\`, `\\`, "*", `\*`, "?", `\?`, "[", `\[`).Replace(text)
}

// globMatch is like a shell's: a pattern that starts with a wildcard doesn't match a dot file. One
// that Go can't read matches.
func globMatch(pattern, name string) bool {
	if strings.HasPrefix(name, ".") && pattern != "" && strings.ContainsRune("*?[", rune(pattern[0])) {
		return false
	}
	ok, err := path.Match(strings.ToLower(pattern), strings.ToLower(name))
	return ok || err != nil
}

// enter is the folder that cd NAME ends in, or "" when it can't be entered.
func enter(name string) string {
	real, err := filepath.EvalSymlinks(name)
	if err != nil {
		return ""
	}
	if _, err := os.Stat(real + "/."); err != nil || !isDir(real) {
		return ""
	}
	return real
}
