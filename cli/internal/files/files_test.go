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
