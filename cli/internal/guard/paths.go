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

// maxLinks is how many links resolve follows; the system gives up sooner.
const maxLinks = 255

// resolve follows a path the way the system does, one part at a time: .. after a link leads to the
// folder above the link's target, so the path must not be shortened first. What doesn't exist stays,
// because writing to a link whose target is missing makes the target.
func resolve(name string) string {
	if !filepath.IsAbs(name) {
		dir, err := os.Getwd()
		if err != nil {
			return filepath.Clean(name)
		}
		name = dir + "/" + name
	}
	rest := strings.Split(name, "/")
	real, links := "/", 0
	for len(rest) > 0 {
		part := rest[0]
		rest = rest[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			real = filepath.Dir(real)
			continue
		}
		next := filepath.Join(real, part)
		target, err := os.Readlink(next)
		if err != nil || links == maxLinks {
			real = next
			continue
		}
		links++
		if filepath.IsAbs(target) {
			real = "/"
		}
		rest = append(strings.Split(target, "/"), rest...)
	}
	return real
}

// readings are the places that a path may mean. Some programs shorten its text before they use it, as
// a shell's cd does; the others leave it to the system.
func readings(name string) []string {
	short := filepath.Clean(name)
	return []string{short, resolve(short), resolve(name)}
}

// inside says that name is folder or something in it. Case doesn't count: macOS ignores it.
func inside(name, folder string) bool {
	name, folder = strings.ToLower(name), strings.ToLower(folder)
	return name == folder || strings.HasPrefix(name, strings.TrimSuffix(folder, "/")+"/")
}

// underTrains says that the absolute path is in the trains folder.
func (f folders) underTrains(name string) bool {
	return slices.ContainsFunc(readings(name), func(name string) bool {
		return inside(name, filepath.Clean(f.trains)) || inside(name, resolve(f.trains))
	})
}

// holdsTrains says that the trains folder is at or under the path.
func (f folders) holdsTrains(name string) bool {
	return slices.ContainsFunc(readings(name), func(name string) bool {
		return inside(filepath.Clean(f.trains), name) || inside(resolve(f.trains), name)
	})
}

// underRecords says that the absolute path is in a folder of rex-pair's review records.
func underRecords(name string) bool {
	return slices.ContainsFunc(readings(name), func(name string) bool {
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
	for _, text := range []string{text, resolveGlob(text)} {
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
	}
	return under, holds
}

var (
	globSigns  = strings.NewReplacer(`\\`, "", `\*`, "", `\?`, "", `\[`, "")
	globEscape = strings.NewReplacer(`\\`, `\`, `\*`, "*", `\?`, "?", `\[`, "[")
)

// resolveGlob follows the links in the part of an absolute pattern before its first wildcard.
func resolveGlob(pattern string) string {
	parts := strings.Split(pattern, "/")
	first := slices.IndexFunc(parts, func(part string) bool { return strings.ContainsAny(globSigns.Replace(part), "*?[\x00") })
	if first < 0 {
		return pattern
	}
	fixed := resolve("/" + globEscape.Replace(strings.Join(parts[:first], "/")))
	return escapeGlob(fixed) + "/" + strings.Join(parts[first:], "/")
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
