package main

import (
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"testing"
)

// extraDirectives returns the lines of a go.mod that are anything but its module and go
// directives: requirements, tools, replacements and so on.
func extraDirectives(gomod string) []string {
	var extra []string
	for line := range strings.Lines(gomod) {
		code, _, _ := strings.Cut(line, "//")
		fields := strings.Fields(code)
		if len(fields) == 0 || fields[0] == "module" || fields[0] == "go" {
			continue
		}
		extra = append(extra, strings.TrimSpace(line))
	}
	return extra
}

func TestStandardLibraryOnly(t *testing.T) {
	gomod, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if extra := extraDirectives(string(gomod)); len(extra) > 0 {
		t.Errorf("go.mod has %q; map/ uses the standard library only, so ask the owner before adding anything", extra)
	}
	if _, err := os.Stat("go.sum"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("go.sum should not exist (stat: %v); map/ uses the standard library only", err)
	}
}

func TestExtraDirectives(t *testing.T) {
	const gomod = "module example.com/m\n\ngo 1.27.5\n"
	tests := []struct {
		name, add string
		want      []string
	}{
		{"nothing extra", "", nil},
		{"comment", "// require example.com/x v1.0.0\n", nil},
		{"require", "require example.com/x v1.0.0\n", []string{"require example.com/x v1.0.0"}},
		{"require block", "require (\n\texample.com/x v1.0.0\n)\n", []string{"require (", "example.com/x v1.0.0", ")"}},
		{"tool", "tool example.com/x\n", []string{"tool example.com/x"}},
		{"replace", "replace example.com/x => ../x\n", []string{"replace example.com/x => ../x"}},
		{"toolchain", "toolchain go1.99.0\n", []string{"toolchain go1.99.0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := extraDirectives(gomod + tt.add); !slices.Equal(got, tt.want) {
				t.Errorf("extraDirectives = %q, want %q", got, tt.want)
			}
		})
	}
}
