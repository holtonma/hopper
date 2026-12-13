// Package jsontext reads and prints JSON as jq does, for output that must stay as it was when
// shell commands made it with jq: keys keep their order, and only what must be escaped is.
package jsontext

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

// Object is a JSON object that keeps the order of its keys. A value is nil, a bool, a
// json.Number, a string, a []any or an *Object.
type Object struct {
	keys   []string
	values map[string]any
}

// Set sets a key. One that was there keeps its place.
func (o *Object) Set(key string, value any) {
	if o.values == nil {
		o.values = map[string]any{}
	}
	if _, ok := o.values[key]; !ok {
		o.keys = append(o.keys, key)
	}
	o.values[key] = value
}

// Get returns the value of a key, or nil.
func (o *Object) Get(key string) any { return o.values[key] }

// Decoder reads the JSON values of a text, one after another.
type Decoder struct{ from *json.Decoder }

// NewDecoder returns a Decoder for text.
func NewDecoder(text []byte) *Decoder {
	return &Decoder{from: json.NewDecoder(bytes.NewReader(Clean(text)))}
}

// Next returns the next value, or io.EOF after the last.
func (d *Decoder) Next() (any, error) {
	var raw json.RawMessage // checks the whole value before anything is made of it
	if err := d.from.Decode(&raw); err != nil {
		return nil, err
	}
	tokens := json.NewDecoder(bytes.NewReader(raw))
	tokens.UseNumber()
	return value(tokens)
}

func value(tokens *json.Decoder) (any, error) {
	token, err := tokens.Token()
	if err != nil {
		return nil, err
	}
	delim, ok := token.(json.Delim)
	if !ok {
		return token, nil
	}
	list := []any{}
	object := &Object{}
	for tokens.More() {
		var key any
		if delim == '{' {
			if key, err = tokens.Token(); err != nil {
				return nil, err
			}
		}
		v, err := value(tokens)
		if err != nil {
			return nil, err
		}
		if name, ok := key.(string); ok {
			object.Set(name, v)
		} else {
			list = append(list, v)
		}
	}
	if _, err := tokens.Token(); err != nil { // the closing one
		return nil, err
	}
	if delim == '{' {
		return object, nil
	}
	return list, nil
}

// Compact returns a value as JSON on one line.
func Compact(v any) string {
	var b strings.Builder
	write(&b, v)
	return b.String()
}

// Text returns a value as jq puts it into a string: a string as it is, anything else as JSON.
func Text(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return Compact(v)
}

func write(b *strings.Builder, v any) {
	switch v := v.(type) {
	case nil:
		b.WriteString("null")
	case bool:
		b.WriteString(strconv.FormatBool(v))
	case int:
		b.WriteString(strconv.Itoa(v))
	case json.Number:
		b.WriteString(v.String())
	case string:
		writeString(b, v)
	case []any:
		b.WriteByte('[')
		for i, item := range v {
			if i > 0 {
				b.WriteByte(',')
			}
			write(b, item)
		}
		b.WriteByte(']')
	case *Object:
		b.WriteByte('{')
		for i, key := range v.keys {
			if i > 0 {
				b.WriteByte(',')
			}
			writeString(b, key)
			b.WriteByte(':')
			write(b, v.values[key])
		}
		b.WriteByte('}')
	default:
		panic(fmt.Sprintf("jsontext can't print a %T", v))
	}
}

var escapes = map[rune]string{
	'"': `\"`, '\\': `\\`, '\b': `\b`, '\f': `\f`, '\n': `\n`, '\r': `\r`, '\t': `\t`,
}

func writeString(b *strings.Builder, s string) {
	b.WriteByte('"')
	for _, r := range s {
		if short, ok := escapes[r]; ok {
			b.WriteString(short)
		} else if r < ' ' || r == 0x7f {
			fmt.Fprintf(b, `\u%04x`, r)
		} else {
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
}

// Clean returns text with everything that isn't UTF-8 replaced by U+FFFD, as jq does: one for
// each broken character, where Go's own functions put one for each byte or each run.
func Clean(text []byte) []byte {
	if utf8.Valid(text) {
		return text
	}
	var out []byte
	for len(text) > 0 {
		if r, size := utf8.DecodeRune(text); r != utf8.RuneError || size > 1 {
			out = append(out, text[:size]...)
			text = text[size:]
			continue
		}
		out = append(out, "�"...)
		text = text[broken(text):]
	}
	return out
}

// broken returns how many bytes the broken character at the start of text takes.
func broken(text []byte) int {
	want := 1
	switch lead := text[0]; {
	case lead >= 0xF0 && lead <= 0xF4:
		want = 4
	case lead >= 0xE0 && lead < 0xF0:
		want = 3
	case lead >= 0xC2 && lead < 0xE0:
		want = 2
	}
	n := 1
	for n < want && n < len(text) && text[n]&0xC0 == 0x80 {
		n++
	}
	return n
}
