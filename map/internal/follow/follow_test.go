package follow

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// following starts a Log of a file with this content, in a synctest bubble: its polls happen
// each second of fake time.
func following(t *testing.T, content string, test func(t *testing.T, l *Log, path string)) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "events.jsonl")
	put(t, path, content)
	synctest.Test(t, func(t *testing.T) {
		l := New(path, func() {})
		go l.Run(t.Context())
		synctest.Wait()
		test(t, l, path)
	})
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func add(t *testing.T, path, content string) {
	t.Helper()
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func events(from, to int) string {
	var b strings.Builder
	for n := from; n <= to; n++ {
		fmt.Fprintf(&b, `{"n":%d}`+"\n", n)
	}
	return b.String()
}

func start(t *testing.T, l *Log, line int64) Position {
	t.Helper()
	at, err := l.Start(t.Context(), line)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// expect reads on from a position, checks the news as "reset 1:{...} 2:{...}", and returns the next.
func expect(t *testing.T, l *Log, at Position, want string) Position {
	t.Helper()
	news, err := l.Read(at)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	if news.Reset {
		got = append(got, "reset")
	}
	for _, line := range news.Lines {
		got = append(got, fmt.Sprintf("%d:%s", line.Number, line.Data))
	}
	if have := strings.Join(got, " "); have != want {
		t.Errorf("news = %q, want %q", have, want)
	}
	return news.Next
}

func tick() {
	time.Sleep(every)
	synctest.Wait()
}

func TestLinesArriveInOrderWithTheirNumbers(t *testing.T) {
	following(t, events(1, 2), func(t *testing.T, l *Log, path string) {
		at := expect(t, l, start(t, l, -1), "")
		add(t, path, events(3, 4))
		tick()
		at = expect(t, l, at, `3:{"n":3} 4:{"n":4}`)
		tick()
		at = expect(t, l, at, "")
		add(t, path, events(5, 5))
		tick()
		expect(t, l, at, `5:{"n":5}`)
		expect(t, l, start(t, l, 3), `4:{"n":4} 5:{"n":5}`)
		expect(t, l, start(t, l, 5), "")
		expect(t, l, start(t, l, 9), `reset 1:{"n":1} 2:{"n":2} 3:{"n":3} 4:{"n":4} 5:{"n":5}`)
	})
}

// hopper events reads the file itself, so a page can ask for a line that Run hasn't read yet. That
// isn't a log that was cut short.
func TestALineWrittenSinceTheLastRead(t *testing.T) {
	following(t, events(1, 2), func(t *testing.T, l *Log, path string) {
		time.Sleep(every / 2)
		add(t, path, events(3, 3))
		at := expect(t, l, start(t, l, 3), "")
		add(t, path, events(4, 4))
		tick()
		expect(t, l, at, `4:{"n":4}`)
	})
}

func TestAnotherLogStartsFromZero(t *testing.T) {
	tests := []struct {
		name   string
		change func(t *testing.T, path string)
		want   string
	}{
		{"cut short", func(t *testing.T, path string) { put(t, path, `{"a":1}`+"\n") }, `reset 1:{"a":1}`},
		{"emptied", func(t *testing.T, path string) { put(t, path, "") }, "reset"},
		{"replaced by a longer one", func(t *testing.T, path string) {
			put(t, path+".new", events(11, 15))
			if err := os.Rename(path+".new", path); err != nil {
				t.Fatal(err)
			}
		}, `reset 1:{"n":11} 2:{"n":12} 3:{"n":13} 4:{"n":14} 5:{"n":15}`},
		{"removed", func(t *testing.T, path string) {
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}
		}, "reset"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			following(t, events(1, 3), func(t *testing.T, l *Log, path string) {
				at := start(t, l, 2)
				tt.change(t, path)
				tick()
				at = expect(t, l, at, tt.want)
				tick()
				expect(t, l, at, "")
			})
		})
	}
}

func TestALogThatDoesNotExistYet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	synctest.Test(t, func(t *testing.T) {
		l := New(path, func() {})
		go l.Run(t.Context())
		at := expect(t, l, start(t, l, -1), "")
		put(t, path, events(1, 1))
		tick()
		expect(t, l, at, `1:{"n":1}`)
	})
}

func TestAHalfWrittenLineWaits(t *testing.T) {
	following(t, events(1, 1)+`{"n":`, func(t *testing.T, l *Log, path string) {
		at := expect(t, l, start(t, l, 0), `1:{"n":1}`)
		add(t, path, "2")
		tick()
		at = expect(t, l, at, "")
		add(t, path, "}\n"+`{"n":3}`)
		tick()
		at = expect(t, l, at, `2:{"n":2}`)
		add(t, path, "\n")
		tick()
		expect(t, l, at, `3:{"n":3}`)
	})
}

// A forged line can't end an SSE line early, and one that isn't an event still has its number.
func TestOnlyEventsAreSentEncodedAgain(t *testing.T) {
	long := strings.Repeat("é", maxText+1)
	lines := []string{
		"{\"n\":1,\r\"b\": 2}",      // a carriage return between two fields
		"{\"n\":\"x\rid: 9\"}",      // and a raw one in a string, which JSON forbids
		`{"n":"x\r\nevent: reset"}`, // escaped ones stay escaped
		`[1]`, `null`, `"x"`, `3`, ``, `{"n":`, `{} {}`,
		`{"text":"` + long + `","kind":"bumped"}`,
		`{"text":7}`,
		`{"n":"` + strings.Repeat("x", maxLine) + `"}`,
		`{"n":14}`,
	}
	following(t, strings.Join(lines, "\n")+"\n", func(t *testing.T, l *Log, _ string) {
		expect(t, l, start(t, l, 0), strings.Join([]string{
			`1:{"b":2,"n":1}`, `3:{"n":"x\r\nevent: reset"}`,
			`11:{"kind":"bumped","text":"` + long[:2*maxText] + `…"}`, `12:{"text":7}`, `14:{"n":14}`,
		}, " "))
	})
}

func TestOnlyTheNewestLinesAreKept(t *testing.T) {
	following(t, events(1, keep+5), func(t *testing.T, l *Log, path string) {
		news, err := l.Read(start(t, l, 2))
		if err != nil {
			t.Fatal(err)
		}
		if len(news.Lines) != keep || news.Lines[0].Number != 6 || news.Reset {
			t.Errorf("%d lines from %d, reset %v; want %d from 6", len(news.Lines), news.Lines[0].Number, news.Reset, keep)
		}
		add(t, path, events(1, 1))
		tick()
		expect(t, l, news.Next, fmt.Sprintf(`%d:{"n":1}`, keep+6))
	})
}

// A log can be far longer than what is kept, when the server starts and when a lot is written at once.
func TestALongBacklogIsNeverAllInMemory(t *testing.T) {
	const backlog = 5*keep + 3
	path := filepath.Join(t.TempDir(), "events.jsonl")
	put(t, path, events(1, backlog))
	_, fresh, err := New(path, func() {}).read()
	if err != nil {
		t.Fatal(err)
	}
	if len(fresh.lines) != keep || cap(fresh.lines) > 2*keep || fresh.end() != backlog {
		t.Errorf("read holds %d lines with room for %d, up to line %d; want %d up to %d",
			len(fresh.lines), cap(fresh.lines), fresh.end(), keep, backlog)
	}

	newest := func(t *testing.T, l *Log, at Position, end int) Position {
		t.Helper()
		news, err := l.Read(at)
		if err != nil {
			t.Fatal(err)
		}
		if len(news.Lines) != keep || news.Reset {
			t.Fatalf("%d lines, reset %v; want %d", len(news.Lines), news.Reset, keep)
		}
		for i, line := range news.Lines {
			n := end - keep + 1 + i
			if want := fmt.Sprintf(`{"n":%d}`, n); line.Number != int64(n) || string(line.Data) != want {
				t.Fatalf("line %d is %s, want %d, %s", line.Number, line.Data, n, want)
			}
		}
		return news.Next
	}
	following(t, events(1, backlog), func(t *testing.T, l *Log, path string) {
		at := newest(t, l, start(t, l, 0), backlog)
		add(t, path, events(backlog+1, 2*backlog))
		tick()
		at = newest(t, l, at, 2*backlog)
		add(t, path, events(2*backlog+1, 2*backlog+1))
		tick()
		expect(t, l, at, fmt.Sprintf(`%d:{"n":%d}`, 2*backlog+1, 2*backlog+1))
	})
}

// The snapshot must be marked old before a page can hear of the event and ask for it.
func TestChangedIsCalledBeforeReadersHear(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	put(t, path, events(1, 1))
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		var l *Log
		var at Position
		l = New(path, func() {
			calls++
			expect(t, l, at, "")
		})
		go l.Run(t.Context())
		at = start(t, l, -1)
		news, err := l.Read(at)
		if err != nil {
			t.Fatal(err)
		}
		tick()
		if calls != 0 {
			t.Errorf("changed was called %d times without a change", calls)
		}
		add(t, path, events(2, 3))
		<-news.Changed
		if calls != 1 {
			t.Errorf("changed was called %d times, want once", calls)
		}
		expect(t, l, at, `2:{"n":2} 3:{"n":3}`)
	})
}

func TestALogThatCannotBeRead(t *testing.T) {
	following(t, events(1, 1), func(t *testing.T, l *Log, path string) {
		at := start(t, l, -1)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil { // opens, but can't be read
			t.Fatal(err)
		}
		tick()
		if _, err := l.Read(at); err == nil || !strings.Contains(err.Error(), "can't read the events log") {
			t.Errorf("Read's error = %v", err)
		}
		if _, err := l.Start(t.Context(), -1); err == nil {
			t.Error("Start gave no error")
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		put(t, path, events(7, 7))
		tick()
		expect(t, l, at, `reset 1:{"n":7}`)
	})
}

// Linux often gives a new file the inode number of the one just removed, so the folder, and then the
// new log, can pass for the old log. The new one is also exactly as long as the old one here.
func TestALogReplacedWhileItCannotBeReadStartsFromZero(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.jsonl")
	put(t, path, events(1, 1))
	synctest.Test(t, func(t *testing.T) {
		calls := 0
		l := New(path, func() { calls++ })
		l.same = func(_, _ os.FileInfo) bool { return true }
		go l.Run(t.Context())
		at := start(t, l, -1)
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
		tick()
		tick()
		if _, err := l.Read(at); err == nil {
			t.Error("Read gave no error for a folder")
		}
		if calls != 1 {
			t.Errorf("changed was called %d times while the log couldn't be read, want once", calls)
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		put(t, path, events(7, 7))
		tick()
		at = expect(t, l, at, `reset 1:{"n":7}`)
		add(t, path, events(8, 8))
		tick()
		expect(t, l, at, `2:{"n":8}`)
	})
}

func TestStartEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := New("/nowhere", func() {}).Start(ctx, 0); err == nil {
		t.Error("Start returned before the log was read")
	}
}
