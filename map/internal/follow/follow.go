// Package follow reads hopper's events log as it grows, once for any number of readers. It
// never writes the log. Lines are numbered from 1, as wc -l and hopper events --since do.
package follow

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"sync"
	"time"
)

const (
	every   = time.Second
	keep    = 10000   // lines in memory
	maxLine = 1 << 20 // a longer line is skipped, so one without an end can't fill the memory
	maxText = 1000    // characters of an event's text; a bump can carry a whole test log
)

// Line is one event of the log. Data is its JSON object, encoded again, so that it holds no raw
// line break whatever was written to the log.
type Line struct {
	Number int64
	Data   []byte
}

// Position is how far a reader has read.
type Position struct {
	generation int
	line       int64
}

// News is what the log holds after a position.
type News struct {
	Reset   bool // the log was cut short or replaced, so Lines starts again from its first line
	Lines   []Line
	Next    Position
	Changed <-chan struct{} // closed when there is more
}

// Log is the events log, as far as it was read.
type Log struct {
	path    string
	changed func()
	same    func(a, b os.FileInfo) bool // os.SameFile, but for tests

	// Only Run uses these.
	info    os.FileInfo // the file being read; nil when there is none
	offset  int64
	partial []byte // the last line, so far without its newline
	long    bool   // that line is over maxLine, and is being skipped
	lost    bool   // a read failed since the last good one

	mu         sync.Mutex
	loaded     bool // the first read is done
	err        error
	generation int           // goes up each time the log starts again
	kept       window        // the newest lines
	more       chan struct{} // closed, and replaced, when there is something new
	polled     chan struct{} // the same, after each read of the file
}

// window is the newest lines of a log, never more than keep of them.
type window struct {
	dropped int64    // lines before the first one kept
	lines   [][]byte // encoded; nil for a line that isn't an event
}

func (w *window) end() int64 { return w.dropped + int64(len(w.lines)) }

func (w *window) add(line []byte) {
	w.lines = append(w.lines, line)
	if len(w.lines) > keep {
		w.lines[0] = nil // the array behind the slice would hold on to it
		w.lines = w.lines[1:]
		w.dropped++
	}
}

// join adds the lines that came after w's.
func (w *window) join(next window) {
	if next.dropped > 0 { // next is full, so nothing of w is among the newest
		w.dropped, w.lines = w.end()+next.dropped, next.lines
		return
	}
	for _, line := range next.lines {
		w.add(line)
	}
}

// New returns a Log for the file at path, which may not exist yet. After the first read, changed
// is called whenever the log has changed, before any reader hears of it.
func New(path string, changed func()) *Log {
	return &Log{path: path, changed: changed, same: os.SameFile, more: make(chan struct{}), polled: make(chan struct{})}
}

// Run reads the log at once and then once a second, until ctx ends.
func (l *Log) Run(ctx context.Context) {
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		l.poll()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// Start returns the position after the given line, or at the log's end when line is negative.
// It waits for the first read. A line past the end may have been written since the last read, so
// then it also waits for two more reads: the first may have begun before this call. An error
// means the log can't be read.
func (l *Log) Start(ctx context.Context, line int64) (Position, error) {
	for past := 0; ; {
		l.mu.Lock()
		loaded, err, polled, end := l.loaded, l.err, l.polled, l.kept.end()
		at := Position{generation: l.generation, line: line}
		if line < 0 {
			at.line = end
		}
		l.mu.Unlock()
		if loaded {
			if err != nil || line <= end || past == 2 {
				return at, err
			}
			past++
		}
		select {
		case <-polled:
		case <-ctx.Done():
			return Position{}, ctx.Err()
		}
	}
}

// Read returns what came after a position. A reader further behind than the lines in memory
// gets those.
func (l *Log) Read(at Position) (News, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.err != nil {
		return News{}, l.err
	}
	news := News{Next: Position{generation: l.generation, line: l.kept.end()}, Changed: l.more}
	if at.generation != l.generation || at.line > l.kept.end() {
		news.Reset = true
		at.line = 0
	}
	for i := max(at.line, l.kept.dropped); i < l.kept.end(); i++ {
		if data := l.kept.lines[i-l.kept.dropped]; data != nil {
			news.Lines = append(news.Lines, Line{Number: i + 1, Data: data})
		}
	}
	return news, nil
}

// poll reads what is new in the file and tells the readers.
func (l *Log) poll() {
	restart, fresh, err := l.read()
	defer func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		close(l.polled)
		l.polled = make(chan struct{})
	}()
	if err != nil {
		err = fmt.Errorf("can't read the events log; check the file: %w", err)
	}
	l.mu.Lock()
	first := !l.loaded
	same := (err == nil) == (l.err == nil)
	l.mu.Unlock()
	if !first && !restart && fresh.end() == 0 && same {
		return
	}
	if !first {
		l.changed()
	}

	l.mu.Lock()
	defer l.mu.Unlock()
	l.loaded, l.err = true, err
	if restart {
		l.generation++
		l.kept = window{}
	}
	l.kept.join(fresh)
	close(l.more)
	l.more = make(chan struct{})
}

// read returns the whole lines added to the file since the last read, encoded. Only the newest of
// them are kept while reading, so a long backlog is never all in memory. restart says that they are
// from the start of another log than the one read before. After an error the log starts again: it may
// have been replaced meanwhile, and a new file can get the old one's inode number, so comparing the
// files wouldn't show it.
func (l *Log) read() (restart bool, fresh window, err error) {
	restart, fresh, err = l.readOn()
	if err != nil {
		l.lost = l.lost || l.info != nil
		l.begin(nil)
		return false, window{}, err
	}
	restart = restart || l.lost
	l.lost = false
	return restart, fresh, nil
}

// readOn reads from where the last read ended, or from the start of another file.
func (l *Log) readOn() (restart bool, fresh window, err error) {
	file, err := os.Open(l.path)
	if errors.Is(err, fs.ErrNotExist) {
		restart = l.info != nil
		l.begin(nil)
		return restart, window{}, nil
	}
	if err != nil {
		return false, window{}, err
	}
	defer func() { err = errors.Join(err, file.Close()) }()
	info, err := file.Stat()
	if err != nil {
		return false, window{}, err
	}
	if l.info == nil {
		l.begin(info)
	} else if !l.same(l.info, info) || info.Size() < l.offset {
		restart = true
		l.begin(info)
	}
	if info.Size() == l.offset {
		return restart, window{}, nil
	}
	if _, err := file.Seek(l.offset, io.SeekStart); err != nil {
		return restart, window{}, err
	}
	buf := make([]byte, 64<<10)
	for {
		n, err := file.Read(buf)
		l.offset += int64(n)
		l.split(&fresh, buf[:n])
		if errors.Is(err, io.EOF) {
			return restart, fresh, nil
		}
		if err != nil {
			return restart, fresh, err
		}
	}
}

func (l *Log) begin(info os.FileInfo) {
	l.info, l.offset, l.partial, l.long = info, 0, nil, false
}

// split adds the lines that end in part to fresh, and keeps the rest for the next time.
func (l *Log) split(fresh *window, part []byte) {
	for {
		line, rest, whole := bytes.Cut(part, []byte("\n"))
		if l.long = l.long || len(l.partial)+len(line) > maxLine; l.long {
			l.partial = nil
		} else {
			l.partial = append(l.partial, line...)
		}
		if !whole {
			return
		}
		fresh.add(encode(l.partial))
		l.partial, l.long = nil, false
		part = rest
	}
}

// encode returns a line's event as JSON on one line, or nil when the line isn't an event.
func encode(line []byte) []byte {
	var event map[string]json.RawMessage
	if err := json.Unmarshal(line, &event); err != nil || event == nil {
		return nil
	}
	var text string
	if err := json.Unmarshal(event["text"], &text); err == nil {
		if chars := []rune(text); len(chars) > maxText {
			short, err := json.Marshal(string(chars[:maxText]) + "…")
			if err != nil {
				return nil
			}
			event["text"] = short
		}
	}
	data, err := json.Marshal(event)
	if err != nil {
		return nil
	}
	return data
}
