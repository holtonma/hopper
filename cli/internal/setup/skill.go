package setup

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/holtonma/hopper/cli/internal/config"
	"github.com/holtonma/hopper/cli/internal/run"
)

// marker is in a copy of the skill that install-skill made, so it may replace it.
const marker = ".installed-by-hopper"

// RunSkill is hopper install-skill: link (or with --copy, copy) skill/hopper into Claude Code's skills
// folder. It never replaces a skill that it didn't install.
func RunSkill(_ context.Context, args []string, env run.Env) int {
	copying := false
	for _, arg := range args {
		if arg != "--copy" {
			return env.Fail(run.Usage, "unknown option for install-skill: "+arg)
		}
		copying = true
	}
	home := env.Getenv("HOPPER_HOME")
	src := home + "/skill/hopper"
	if info, err := os.Stat(src + "/SKILL.md"); err != nil || !info.Mode().IsRegular() {
		return env.Fail(run.Error, "the skill isn't in this install: "+src+"/SKILL.md is missing.")
	}
	// The hopper plugin's guard finds hopper here when it isn't on the session's PATH.
	cfg, err := config.Load(env)
	if err == nil {
		err = cfg.Set("bin", home+"/bin/hopper")
	}
	if err != nil {
		file, _ := config.Path(env) // "" only without XDG_CONFIG_HOME and HOME, when Load said so
		env.Note("couldn't record hopper's path in " + file + "; the plugin's guard will look on PATH.")
	}
	base := env.Getenv("CLAUDE_CONFIG_DIR")
	if base == "" {
		base = env.Getenv("HOME") + "/.claude"
	}
	skills := base + "/skills"
	dest := skills + "/hopper"
	mine, err := filepath.EvalSymlinks(src)
	if err != nil {
		return env.Fail(run.Error, "the skill isn't in this install: "+src+"/SKILL.md is missing.")
	}
	if info, err := os.Lstat(dest); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		cur, err := filepath.EvalSymlinks(dest)
		if err != nil || !isDir(cur) {
			cur = ""
		}
		if cur != mine {
			return env.Fail(run.Error, dest+" links somewhere else. Remove it first if it's an old Hopper skill.")
		}
		if !copying {
			say(env, "already installed: "+dest+" -> "+src)
			return run.OK
		}
		if os.Remove(dest) != nil {
			return env.Fail(run.Error, "couldn't link "+dest)
		}
	} else if err == nil {
		if m, err := os.Stat(dest + "/" + marker); err != nil || !m.Mode().IsRegular() {
			return env.Fail(run.Error, "a different skill is already at "+dest+". Move it away first.")
		}
		if os.RemoveAll(dest) != nil {
			return env.Fail(run.Error, "couldn't copy the skill to "+dest)
		}
	}
	if os.MkdirAll(skills, 0o777) != nil {
		return env.Fail(run.Error, "can't create "+skills)
	}
	if copying {
		if copyTree(src, dest) != nil || os.WriteFile(dest+"/"+marker, nil, 0o666) != nil {
			return env.Fail(run.Error, "couldn't copy the skill to "+dest)
		}
		say(env, "copied the skill to "+dest)
		return run.OK
	}
	if os.Symlink(src, dest) != nil {
		return env.Fail(run.Error, "couldn't link "+dest)
	}
	say(env, "linked "+dest+" -> "+src)
	return run.OK
}

func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// copyTree copies a folder as cp -R does: links as links, and each file with its mode.
func copyTree(src, dest string) error {
	return filepath.WalkDir(src, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		to := dest // not filepath.Join, which takes a .. after a link in dest for the wrong folder
		if rel != "." {
			to += "/" + filepath.ToSlash(rel)
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		switch {
		case entry.Type()&fs.ModeSymlink != 0:
			target, err := os.Readlink(path)
			if err != nil {
				return err
			}
			return os.Symlink(target, to)
		case entry.IsDir():
			return os.Mkdir(to, info.Mode().Perm()|0o700)
		case info.Mode().IsRegular():
			return copyFile(path, to, info.Mode().Perm())
		}
		return errors.New(path + " is neither a file, a folder nor a link")
	})
}

func copyFile(from, to string, mode fs.FileMode) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }() // only read
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	return errors.Join(err, out.Close())
}
