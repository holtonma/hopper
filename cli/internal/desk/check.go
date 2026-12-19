package desk

import (
	"encoding/json"
	"errors"
	"io"
	"slices"

	"github.com/holtonma/hopper/cli/internal/jsontext"
)

// What another machine answers is data: every field that the brief uses is checked, in every element.

// readable returns a machine's state, or nil when it isn't one that this hopper can read.
func readable(answer []byte) *jsontext.Object {
	values := jsontext.NewDecoder(answer)
	v, err := values.Next()
	if err != nil || !isState(v) {
		return nil
	}
	if _, err := values.Next(); !errors.Is(err, io.EOF) {
		return nil
	}
	return v.(*jsontext.Object)
}

// rule says whether a value is as expected. Of a key that is missing, the value is nil.
type rule func(v any) bool

func text(v any) bool { _, ok := v.(string); return ok }

func number(v any) bool { _, ok := v.(json.Number); return ok }

func flag(v any) bool { _, ok := v.(bool); return ok }

// version takes a 1.
func version(v any) bool {
	n, ok := v.(json.Number)
	if !ok {
		return false
	}
	f, err := n.Float64()
	return err == nil && f == 1
}

// maybe takes null too.
func maybe(is rule) rule { return func(v any) bool { return v == nil || is(v) } }

func listOf(is rule) rule {
	return func(v any) bool {
		list, ok := v.([]any)
		return ok && !slices.ContainsFunc(list, func(v any) bool { return !is(v) })
	}
}

// fields takes an object with these keys.
func fields(want map[string]rule) rule {
	return func(v any) bool {
		o, ok := v.(*jsontext.Object)
		if !ok {
			return false
		}
		for key, is := range want {
			if !is(o.Get(key)) {
				return false
			}
		}
		return true
	}
}

// limited takes what is takes, unless it has a review_limit that isn't a number.
func limited(is rule) rule {
	return func(v any) bool {
		o, ok := v.(*jsontext.Object)
		return ok && is(v) && (!o.Has("review_limit") || number(o.Get("review_limit")))
	}
}

var (
	isReview = maybe(fields(map[string]rule{
		"run": text, "kind": maybe(text), "n": maybe(number), "outcome": maybe(text), "verdict": maybe(text), "reviewer": maybe(text),
	}))
	isPane = maybe(fields(map[string]rule{
		"block": text, "paused_until": maybe(text),
		"state": func(v any) bool {
			state, ok := v.(string)
			return ok && slices.Contains([]string{"working", "idle", "waiting", "gone", "unknown"}, state)
		},
	}))
	isStatus = fields(map[string]rule{
		"enabled": flag, "ready": maybe(number), "today": maybe(number), "budget": maybe(number),
		"stopped":    maybe(fields(map[string]rule{"reason": maybe(text)})),
		"window":     maybe(fields(map[string]rule{"open": flag, "reason": maybe(text)})),
		"open_train": maybe(fields(map[string]rule{"id": text, "phase": maybe(text), "hold": maybe(flag)})),
		"recent": listOf(fields(map[string]rule{
			"id": text, "status": maybe(text), "when": maybe(text), "cars": listOf(number), "merge_only": flag, "notify": flag,
		})),
	})
	isLane = limited(fields(map[string]rule{
		"repo": maybe(text), "lane": maybe(text), "ref": maybe(text), "claimed_at": maybe(text), "block": maybe(text),
		"registered": flag, "pane": isPane, "review": isReview,
	}))
	isConductor = limited(fields(map[string]rule{
		"repo": text, "registered": flag, "train": maybe(text), "phase": maybe(text), "pane": isPane, "review": isReview,
	}))
	isState = fields(map[string]rule{
		"v":           version,
		"cursor":      fields(map[string]rule{"saved": maybe(number), "end": maybe(number), "from": maybe(number), "error": maybe(text)}),
		"notes_error": maybe(text),
		"notes":       listOf(fields(map[string]rule{"n": number, "at": text, "text": text})),
		"trains":      listOf(isTrain),
		"lanes":       listOf(isLane),
		"conductors":  listOf(isConductor),
	})
)

// isTrain takes a repo with its status, or with why that can't be read.
func isTrain(v any) bool {
	o, ok := v.(*jsontext.Object)
	if !ok || !text(o.Get("repo")) {
		return false
	}
	if o.Has("error") {
		return text(o.Get("error"))
	}
	return isStatus(v)
}
