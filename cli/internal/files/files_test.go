package files

import (
	"os"
	"strconv"
	"strings"
	"testing"
)

func TestPublish(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, text := range []string{"one\n", "two\n"} {
		if err := Publish("f", text); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile("f"); string(got) != text || err != nil {
			t.Errorf("f has %q, %v, want %q", got, err, text)
		}
	}
	if err := Publish("none/f", "x"); err == nil {
		t.Error("a folder that isn't there must be an error")
	}
	// A folder in its place: what was written beside it goes too.
	if err := os.MkdirAll("d/sub", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := Publish("d", "x"); err == nil {
		t.Error("a folder in the file's place must be an error")
	}
	entries, err := os.ReadDir(".")
	if err != nil || len(entries) != 2 {
		t.Errorf("left behind: %v, %v", entries, err)
	}
}

func TestWhatIsLeftIsNamed(t *testing.T) {
	t.Chdir(t.TempDir())
	temp := "f.tmp." + strconv.Itoa(os.Getpid())
	if err := os.MkdirAll(temp+"/sub", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := Publish("f", "x"); err == nil || !strings.Contains(err.Error(), "remove "+temp) {
		t.Errorf("a file that can't be removed must be in the error: %v", err)
	}
}

func TestPublishPrivate(t *testing.T) {
	dir := t.TempDir()
	// A file already in its place is replaced, by one that only its owner may read.
	if err := os.WriteFile(dir+"/token", []byte("old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := PublishPrivate(dir+"/token", "new\n"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(dir + "/token")
	if text, _ := os.ReadFile(dir + "/token"); err != nil || string(text) != "new\n" || info.Mode().Perm() != 0o600 {
		t.Errorf("got %q, %v", text, info.Mode())
	}
	// When it can't be put in place, the old one stays and nothing is left behind.
	rename = func(string, string) error { return os.ErrPermission }
	defer func() { rename = os.Rename }()
	if err := PublishPrivate(dir+"/token", "newer\n"); err == nil {
		t.Error("a failed rename must fail")
	}
	entries, _ := os.ReadDir(dir)
	if text, _ := os.ReadFile(dir + "/token"); string(text) != "new\n" || len(entries) != 1 {
		t.Errorf("kept %q, left %v", text, entries)
	}
	if err := PublishPrivate(dir+"/none/token", "x"); err == nil {
		t.Error("a missing folder must fail")
	}
}

func TestParent(t *testing.T) {
	for path, want := range map[string]string{
		"/a/link/../b": "/a/link/..", "a/b/": "a", "/b": "/", "b": ".", "/": "/", "a//b": "a/",
	} {
		if got := Parent(path); got != want {
			t.Errorf("Parent(%q) = %q, want %q", path, got, want)
		}
	}
}

// A .. after a link is the link's parent, as the shell's dirname and mkdir -p have it (#347 audit).
func TestPublishPrivateThroughALink(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(dir+"/far/in", 0o777); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"/far/in", dir+"/link"); err != nil {
		t.Fatal(err)
	}
	if err := PublishPrivate(dir+"/link/../token", "t\n"); err != nil {
		t.Fatal(err)
	}
	if text, _ := os.ReadFile(dir + "/far/token"); string(text) != "t\n" {
		t.Errorf("far/token has %q", text)
	}
	if _, err := os.Stat(dir + "/token"); err == nil {
		t.Error("written beside the link instead")
	}
}
