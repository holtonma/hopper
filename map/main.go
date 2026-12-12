// Command map will serve hopper's live map of repos and release trains.
// For now it only prints its version.
package main

import (
	"fmt"
	"io"
	"os"
)

const version = "0.1.0"

func main() {
	if err := printVersion(os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "hopper-map:", err)
		os.Exit(1)
	}
}

func printVersion(w io.Writer) error {
	_, err := fmt.Fprintf(w, "hopper-map %s\n", version)
	return err
}
