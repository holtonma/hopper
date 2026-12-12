package main

import (
	"bytes"
	"testing"
)

func TestPrintVersion(t *testing.T) {
	var out bytes.Buffer
	if err := printVersion(&out); err != nil {
		t.Fatal(err)
	}
	if got, want := out.String(), "hopper-map "+version+"\n"; got != want {
		t.Errorf("printVersion wrote %q, want %q", got, want)
	}
}
