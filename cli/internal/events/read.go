package events

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"slices"
	"strings"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// count returns the number of whole lines in the log, and whether there is one.
func count(path string) (end int64, exists bool, err error) {
	text, exists, err := read(path)
	return int64(bytes.Count(text, []byte("\n"))), exists, err
}

// after returns the number of whole lines in the log, and the text of those after line since. A
// last line without its line end is still being written, so it isn't there yet.
func after(path string, since int64) (end int64, text []byte, err error) {
	text, _, err = read(path)
	if err != nil {
		return 0, nil, err
	}
	text = text[:bytes.LastIndexByte(text, '\n')+1]
	end = int64(bytes.Count(text, []byte("\n")))
	if since >= end {
		return end, nil, nil
	}
	for range since {
		_, text, _ = bytes.Cut(text, []byte("\n"))
	}
	return end, text, nil
}

func read(path string) (text []byte, exists bool, err error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && !info.Mode().IsRegular()) {
		return nil, false, nil
	}
	if err == nil {
		text, err = os.ReadFile(path)
	}
	if err != nil {
		return nil, false, fmt.Errorf("can't read the events log; check the file: %w", err)
	}
	return text, true, nil
}

// filter is what to show: an empty one is everything.
type filter struct {
	repo  string // in lower case
	kinds []string
}

// events returns the events in text that the filter lets through. The log can hold anything, so
// when the text isn't all good, each line counts for itself. unusable is how many lines were damaged
// or held something else than an event.
func (f filter) events(text []byte) (found []*jsontext.Object, unusable int) {
	found, unusable, err := f.decode(text)
	if err == nil {
		return found, unusable
	}
	found, unusable = nil, 0
	for line := range bytes.Lines(text) {
		// What came before the damage on a line counts.
		good, others, err := f.decode(line)
		found = append(found, good...)
		unusable += others
		if err != nil {
			unusable++
		}
	}
	return found, unusable
}

// decode returns the matching events up to the first damage, and how many values before it weren't
// objects. An event that can't be compared is passed by, and is an error at the end, as in jq.
func (f filter) decode(text []byte) (found []*jsontext.Object, others int, bad error) {
	for values := jsontext.NewDecoder(text); ; {
		value, err := values.Next()
		if errors.Is(err, io.EOF) {
			return found, others, bad
		}
		if err != nil {
			return found, others, err
		}
		event, ok := value.(*jsontext.Object)
		if !ok {
			others++
			continue
		}
		keep, err := f.matches(event)
		if err != nil {
			bad = err
		}
		if keep {
			found = append(found, event)
		}
	}
}

func (f filter) matches(event *jsontext.Object) (bool, error) {
	if f.repo != "" {
		repo, ok := orEmpty(event.Get("repo")).(string)
		if !ok {
			return false, errors.New("the event's repo isn't text")
		}
		if !sameRepo(repo, f.repo) {
			return false, nil
		}
	}
	if f.kinds == nil {
		return true, nil
	}
	kind, ok := orEmpty(event.Get("kind")).(string)
	return ok && slices.Contains(f.kinds, kind), nil
}

// sameRepo compares as GitHub does: the case of ASCII letters doesn't matter, and nothing else
// is folded.
func sameRepo(a, b string) bool { return len(a) == len(b) && strings.EqualFold(a, b) }

// given says whether jq takes a value as true: null and false count as missing.
func given(v any) bool { return v != nil && v != false }

func orEmpty(v any) any {
	if given(v) {
		return v
	}
	return ""
}

// print writes the events, as one JSON document or one line each.
func (o options) print(out io.Writer, end int64, found []*jsontext.Object) error {
	var b strings.Builder
	if o.json {
		fmt.Fprintf(&b, `{"end":%d,"events":[`, end)
		for i, event := range found {
			if i > 0 {
				b.WriteByte(',')
			}
			b.WriteString(jsontext.Compact(event))
		}
		b.WriteString("]}\n")
	} else {
		for _, event := range found {
			b.WriteString(line(event))
		}
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return fmt.Errorf("couldn't print the events: %w", err)
	}
	return nil
}

func line(event *jsontext.Object) string {
	part := func(key string) string { return jsontext.Text(event.Get(key)) }
	repo, ref := "-", ""
	if given(event.Get("repo")) {
		repo = part("repo")
	}
	if given(event.Get("ref")) {
		ref = "  " + part("ref")
	}
	return part("time") + "  " + part("kind") + "  " + repo + ref + "  " + part("text") + "\n"
}
