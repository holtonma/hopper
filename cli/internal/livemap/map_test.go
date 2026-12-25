package livemap

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestOptions(t *testing.T) {
	b := newBox(t)
	for args, want := range map[string]string{
		"--json --repo":                  "--repo needs a value.",
		"--json --repo app":              "--repo takes owner/repo: app",
		"--json --board-max-age":         "--board-max-age needs a number of seconds.",
		"--json --board-max-age 1.5":     "--board-max-age takes seconds, like 60: 1.5",
		"--json --board-max-age 1234567": "--board-max-age takes seconds, like 60: 1234567",
		"--port":                         "--port needs a number.",
		"--port 0":                       "--port takes a number from 1 to 65535: 0",
		"--port 65536":                   "--port takes a number from 1 to 65535: 65536",
		"--port 08":                      "--port takes a number from 1 to 65535: 08",
		"--json --port 9":                "--port, --no-open, --lan, --link and --new-token don't go with --json.",
		"--json --no-open":               "--port, --no-open, --lan, --link and --new-token don't go with --json.",
		"--json --lan":                   "--port, --no-open, --lan, --link and --new-token don't go with --json.",
		"--lan --link":                   "--lan and --link don't go together.",
		"--new-token --port 7811":        "--new-token takes no other option.",
		"--new-token --no-open":          "--new-token takes no other option.",
		"--link --no-open":               "--no-open doesn't go with --link.",
		"--repo o/app":                   "--repo and --board-max-age go with --json.",
		"--x":                            "unknown option for map: --x (see hopper map --help)",
		"install --x":                    "unknown option for map install: --x (see hopper map --help)",
		"install --port":                 "--port needs a number.",
		"uninstall x":                    "usage: hopper map uninstall",
	} {
		b.want(2, b.run(strings.Fields(args)...), "", "hopper: "+want+"\n")
	}
	t.Setenv("PATH", "/nowhere")
	b.want(1, b.run("--json"), "", "hopper: jq is needed (brew install jq, or apt install jq).\n")
}

func TestExit(t *testing.T) {
	b := newBox(t)
	if code := exit(b.env(), errors.New("plain")); code != 1 || b.stderr.String() != "hopper: plain\n" {
		t.Errorf("%d %q", code, &b.stderr)
	}
}

func TestTerminal(t *testing.T) {
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close(); _ = w.Close() }()
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = null.Close() }()
	file, err := os.Create(t.TempDir() + "/f")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = file.Close() }()
	for name, out := range map[string]any{"a pipe": w, "/dev/null": null, "a file": file, "a buffer": &bytes.Buffer{}} {
		if terminal(out.(interface{ Write([]byte) (int, error) })) {
			t.Errorf("%s isn't a terminal", name)
		}
	}
}

func TestHost(t *testing.T) {
	b := newBox(t)
	ctx := context.Background()
	b.program("uname", `[ "$1" = -s ] && { cat "`+b.root+`/system" 2>/dev/null || echo Linux; exit; }; echo "box.example.com"`)
	if h := host(ctx); h != "box.local" {
		t.Errorf("on Linux: %q", h)
	}
	b.write(b.root+"/system", "Darwin\n")
	b.write(b.root+"/hostname", "Mac-Mini\n")
	if h := host(ctx); h != "Mac-Mini.local" {
		t.Errorf("on a Mac: %q", h)
	}
	b.write(b.root+"/hostname", "")
	if h := host(ctx); h != "box.local" {
		t.Errorf("without a LocalHostName: %q", h)
	}
	b.program("uname", `[ "$1" = -s ] && { echo Linux; exit; }; echo "not_a name"`)
	if h := host(ctx); h != "" {
		t.Errorf("a name that can't be in a link: %q", h)
	}
}
