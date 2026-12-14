package server

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/holtonma/hopper/map/internal/follow"
)

const (
	heartbeat  = 15 * time.Second // the page takes a stream that is silent for two of these as down
	writeLimit = 10 * time.Second // for one write: a reader that takes nothing for so long is gone
)

// Follower follows the events log.
type Follower interface {
	Start(ctx context.Context, line int64) (follow.Position, error)
	Read(at follow.Position) (follow.News, error)
}

// stream sends the events after a line as they are written, as Server-Sent Events: "event" with
// the line number as its id, "reset" when the log started again, and "heartbeat". A heartbeat is
// a message, not a comment, so that the page sees it, and has no id, so that it doesn't move the
// line a reconnecting browser asks for. The stream ends, with nothing more sent, once its request
// may no longer be answered.
func stream(log Follower, g guard) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		line, ok := sinceLine(r)
		// A browser that connects again by itself repeats the address, and says here what it has.
		if last := r.Header.Get("Last-Event-ID"); last != "" {
			n, err := strconv.ParseUint(last, 10, 63)
			line, ok = int64(n), err == nil
		}
		if !ok {
			fail(w, http.StatusBadRequest, "since and Last-Event-ID take a line number, like /events?since=12")
			return
		}
		at, err := log.Start(r.Context(), line)
		if !g.still(r) {
			g.refuse(w, r)
			return
		}
		if err != nil {
			fail(w, http.StatusServiceUnavailable, err.Error())
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		if r.Method == http.MethodHead {
			return
		}

		control := http.NewResponseController(w)
		say := func(message []byte) bool {
			if !g.still(r) {
				return false
			}
			if err := control.SetWriteDeadline(time.Now().Add(writeLimit)); err != nil {
				return false
			}
			if _, err := w.Write(message); err != nil {
				return false
			}
			return control.Flush() == nil
		}
		if !say(nil) { // the headers, so that the page knows it is connected
			return
		}
		ticker := time.NewTicker(heartbeat)
		defer ticker.Stop()
		for {
			news, err := log.Read(at)
			if err != nil {
				return // the page asks /events.json then, which says why
			}
			at = news.Next
			var message []byte
			if news.Reset {
				message = append(message, "id: 0\nevent: reset\ndata: {}\n\n"...)
			}
			for _, line := range news.Lines {
				message = fmt.Appendf(message, "id: %d\nevent: event\ndata: %s\n\n", line.Number, line.Data)
			}
			if len(message) > 0 && !say(message) {
				return
			}
			for waiting := true; waiting; {
				select {
				case <-r.Context().Done():
					return
				case <-news.Changed:
					waiting = false
				case <-ticker.C:
					if !say([]byte("event: heartbeat\ndata: {}\n\n")) {
						return
					}
				}
			}
		}
	}
}
