// Package config reads hopper's config, ${XDG_CONFIG_HOME:-~/.config}/hopper/config. Its lines are
//
//	owner=<login>  project=<number>  root=<dir> (repeatable)  checkout.<owner>/<repo>=<dir>
//	machine=<ssh host> (repeatable)
//
// and others are left alone. A leading ~ in a root means $HOME.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/holtonma/hopper/cli/internal/files"
	"github.com/holtonma/hopper/cli/internal/run"
)

// Config is the config as it was when it was read.
type Config struct {
	File   string // where it is, or would be
	getenv func(string) string
	lines  []string
}

// Project is the GitHub Project that hopper keeps its queue on.
type Project struct {
	Owner  string
	Number string // digits
}

var digits = regexp.MustCompile(`^[0-9]+$`)

// Load reads the config. One that isn't there is empty.
func Load(env run.Env) (*Config, error) {
	file, err := Path(env)
	if err != nil {
		return nil, err
	}
	c := &Config{File: file, getenv: env.Getenv}
	text, err := os.ReadFile(c.File)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("can't read hopper's config; check the file: %w", err)
	}
	c.lines = strings.Split(string(text), "\n")
	return c, nil
}

// Path is where the config file is, there or not.
func Path(env run.Env) (string, error) {
	base := env.Getenv("XDG_CONFIG_HOME")
	if base == "" {
		home := env.Getenv("HOME")
		if home == "" {
			return "", errors.New("neither XDG_CONFIG_HOME nor HOME is set, so there is no place for hopper's config; set HOME")
		}
		base = home + "/.config"
	}
	// Not filepath.Join, which takes a .. after a link for the wrong folder.
	return base + "/hopper/config", nil
}

// Get returns the value of a key, the last one when it is there more than once.
func (c *Config) Get(key string) (value string, found bool) {
	for _, line := range c.lines {
		if v, ok := strings.CutPrefix(line, key+"="); ok {
			value, found = v, true
		}
	}
	return value, found
}

// All returns every value of a key that can be there more than once, in their order, but for empty ones.
func (c *Config) All(key string) []string {
	var values []string
	for _, line := range c.lines {
		if v, ok := strings.CutPrefix(line, key+"="); ok && v != "" {
			values = append(values, v)
		}
	}
	return values
}

// project returns the project as it is set. Parts of it can be empty.
func (c *Config) project() Project {
	p := Project{Owner: c.getenv("HOPPER_OWNER"), Number: c.getenv("HOPPER_PROJECT")}
	if p.Owner == "" {
		p.Owner, _ = c.Get("owner")
	}
	if p.Number == "" {
		p.Number, _ = c.Get("project")
	}
	return p
}

// HasProject says whether a project is set up, right or wrong.
func (c *Config) HasProject() bool {
	p := c.project()
	return p.Owner != "" && p.Number != ""
}

// Project returns the project, which HOPPER_OWNER and HOPPER_PROJECT can override. An error is the
// sentence for the user.
func (c *Config) Project() (Project, error) {
	p := c.project()
	if p.Owner == "" || p.Number == "" {
		return Project{}, errors.New("no Hopper project is set up yet. Run: hopper init")
	}
	if !digits.MatchString(p.Number) {
		return Project{}, fmt.Errorf("the project number in %s is not a number: %s", c.File, p.Number)
	}
	return p, nil
}

// Roots returns the folders that checkouts are in, ~/git when none is set.
func (c *Config) Roots() []string {
	var roots []string
	for _, line := range c.lines {
		if dir, ok := strings.CutPrefix(line, "root="); ok && dir != "" {
			roots = append(roots, c.ExpandTilde(dir))
		}
	}
	if len(roots) == 0 {
		return []string{c.getenv("HOME") + "/git"}
	}
	return roots
}

// Checkout returns the folder set for a repo with checkout.OWNER/REPO=DIR, as it is written there.
// GitHub ignores the case of a repo, and so does this; the last one wins.
func (c *Config) Checkout(repo string) (dir string, found bool) {
	want := strings.ToLower("checkout." + repo)
	for _, line := range c.lines {
		key, value, ok := strings.Cut(line, "=")
		if ok && strings.HasPrefix(key, "checkout.") && strings.ToLower(key) == want {
			dir, found = value, true
		}
	}
	return dir, found
}

// Checkouts returns the folders of all checkout.OWNER/REPO=DIR lines, in their order.
func (c *Config) Checkouts() []string {
	var dirs []string
	for _, line := range c.lines {
		if rest, ok := strings.CutPrefix(line, "checkout."); ok {
			if _, dir, _ := strings.Cut(rest, "="); dir != "" {
				dirs = append(dirs, c.ExpandTilde(dir))
			}
		}
	}
	return dirs
}

// sshHost is what can be an ssh destination, and never an option.
var sshHost = regexp.MustCompile(`^[A-Za-z0-9._][A-Za-z0-9._@-]*$`)

// Machines returns the hosts of the machine=SSH-HOST lines, each once, in their order. What follows a host
// after a space is a comment. An error is the sentence for the user.
func (c *Config) Machines() ([]string, error) {
	var hosts []string
	for _, line := range c.lines {
		host, ok := strings.CutPrefix(line, "machine=")
		if !ok {
			continue
		}
		if at := strings.IndexFunc(host, unicode.IsSpace); at >= 0 {
			host = host[:at]
		}
		if !sshHost.MatchString(host) {
			return nil, fmt.Errorf("machine= in %s takes an ssh host, like mini or me@mini: %s", c.File, host)
		}
		if !slices.Contains(hosts, host) {
			hosts = append(hosts, host)
		}
	}
	return hosts, nil
}

// ExpandTilde replaces a leading ~ with $HOME.
func (c *Config) ExpandTilde(dir string) string {
	if rest, ok := strings.CutPrefix(dir, "~"); ok && (rest == "" || rest[0] == '/') {
		return c.getenv("HOME") + rest
	}
	return dir
}

// Set writes KEY=VALUE into the config, in place of any KEY= lines, keeping every other line.
func (c *Config) Set(key, value string) error {
	return c.rewrite(func(line string) bool { return strings.HasPrefix(line, key+"=") }, key+"="+value)
}

// WriteProject writes owner= and project= into the config, keeping every other line.
func (c *Config) WriteProject(owner, number string) error {
	return c.rewrite(func(line string) bool {
		return strings.HasPrefix(line, "owner=") || strings.HasPrefix(line, "project=")
	}, "owner="+owner, "project="+number)
}

// rewrite writes the config whole, without the lines that drop says to leave out, and with add at its
// end. It reads the file again first, so what another hopper wrote since Load stays.
// The folder is made when it isn't there. An error is the sentence for the user.
func (c *Config) rewrite(drop func(string) bool, add ...string) error {
	if dir := files.Parent(c.File); os.MkdirAll(dir, 0o777) != nil {
		return errors.New("can't create " + dir)
	}
	now, err := os.ReadFile(c.File)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return errors.New("can't write " + c.File)
	}
	lines := strings.Split(string(now), "\n")
	if n := len(lines); n > 0 && lines[n-1] == "" { // the line end of the last line
		lines = lines[:n-1]
	}
	var text strings.Builder
	var kept []string
	for _, line := range lines {
		if !drop(line) {
			text.WriteString(line + "\n")
			kept = append(kept, line)
		}
	}
	for _, line := range add {
		text.WriteString(line + "\n")
	}
	if files.Publish(c.File, text.String()) != nil {
		return errors.New("can't write " + c.File)
	}
	c.lines = append(append(kept, add...), "")
	return nil
}
