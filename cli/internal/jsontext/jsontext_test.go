package jsontext

import (
	"errors"
	"io"
	"slices"
	"testing"
)

func all(t *testing.T, text string) (out []string, err error) {
	t.Helper()
	for values := NewDecoder([]byte(text)); ; {
		v, err := values.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, Compact(v))
	}
}

// What jq 1.7 printed for the same input with jq -c, unless a test says otherwise.
func TestCompactIsJqs(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"order and spaces", `  { "b" : 1 , "a" : [ ] , "c" : { } }  `, `{"b":1,"a":[],"c":{}}`},
		{"a repeated key", `{"kind":"first","kind":"last","n":-0,"q":1.00}`, `{"kind":"last","n":-0,"q":1.00}`},
		{"a repeated key keeps its place", `{"a":1,"b":2,"a":3}`, `{"a":3,"b":2}`},
		{"a repeated key inside", `[{"o":{"a":1,"b":2,"a":null}}]`, `[{"o":{"a":null,"b":2}}]`},
		{"words", `[true,false,null]`, `[true,false,null]`},
		{"large numbers", `[12345678901234567890,0.5,-12.250]`, `[12345678901234567890,0.5,-12.250]`},
		{
			"escapes", `"é \u007f\u0001\u0000\/\b\f\n\r\t\"\\😀<&>"`,
			"\"é \\u007f\\u0001\\u0000/\\b\\f\\n\\r\\t\\\"\\\\\U0001f600<&>\"",
		},
		{"a key with escapes", `{"a\"\n":1}`, `{"a\"\n":1}`},
		{"broken UTF-8", "\"a\xc3\xe2\x82z\xff\"", "\"a��z�\""},
		// jq 1.7 prints 1E+2, 1E-7 and 1.0E-7, and 1.6 others: here a number stays as written.
		{"other notations", `[1e2,0.0000001,0.00000010]`, `[1e2,0.0000001,0.00000010]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := all(t, tt.in)
			if err != nil || len(got) != 1 || got[0] != tt.want {
				t.Errorf("got %q, %v; want %q", got, err, tt.want)
			}
		})
	}
}

func TestDecoderStopsAtDamage(t *testing.T) {
	if got, err := all(t, `{"a":1}{"b":2} [3]`); err != nil || len(got) != 3 {
		t.Errorf("got %q, %v; want 3 values", got, err)
	}
	if got, err := all(t, ""); err != nil || len(got) != 0 {
		t.Errorf("got %q, %v; want nothing", got, err)
	}
	for _, in := range []string{`{"a":1} junk`, `{"a":1}{"b"`, `{"a":1}{"b" 2}`, `{"a":1}{"b":2,}`, `{"a":1}[1,`} {
		if got, err := all(t, in); err == nil || len(got) != 1 {
			t.Errorf("%s: got %q, %v; want one value and an error", in, got, err)
		}
	}
}

func TestObject(t *testing.T) {
	var o Object
	if o.Get("a") != nil {
		t.Error("an empty object has a value")
	}
	o.Set("n", 7)
	o.Set("b", true)
	o.Set("n", nil)
	if got := Compact(&o); got != `{"n":null,"b":true}` || o.Get("b") != true {
		t.Errorf("Compact = %s", got)
	}
}

func TestText(t *testing.T) {
	if got := Text("a\n\"b\""); got != "a\n\"b\"" {
		t.Errorf("Text of a string = %q", got)
	}
	if got := Text([]any{"a", 1, int64(3 << 30)}); got != `["a",1,3221225472]` {
		t.Errorf("Text of a list = %q", got)
	}
}

func TestCompactOfAnUnknownType(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Error("printing a type that isn't JSON must not pass unseen")
		}
	}()
	Compact(struct{}{})
}

func TestClean(t *testing.T) {
	tests := []struct{ name, in, want string }{
		{"good", "aé\U0001f600�", "aé\U0001f600�"},
		{"good and broken", "é\xff�", "é��"},
		{"cut off", "\xf0\x9f\x98", "�"},
		{"a lone follower", "\x80\x80", "��"},
		{"too long a form", "\xe0\x80\x80|\xc0\x80", "�|��"},
		{"a surrogate", "\xed\xa0\x80", "�"},
		{"past the last character", "\xf4\x90\x80\x80|\xf5\x80", "�|��"},
		{"a new character in between", "\xe2é", "�é"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(Clean([]byte(tt.in))); got != tt.want {
				t.Errorf("Clean = %q, want %q", got, tt.want)
			}
		})
	}
}

// What jq 1.7 printed for the same input without options.
func TestIndentIsJqs(t *testing.T) {
	v, err := NewDecoder([]byte(`{"a":[1,{"b":[],"c":{}},[2]],"d":"x"}`)).Next()
	if err != nil {
		t.Fatal(err)
	}
	const want = `{
  "a": [
    1,
    {
      "b": [],
      "c": {}
    },
    [
      2
    ]
  ],
  "d": "x"
}`
	if got := Indent(v); got != want {
		t.Errorf("got %s", got)
	}
	for _, empty := range []any{[]any{}, &Object{}} {
		if got := Indent(empty); got != Compact(empty) {
			t.Errorf("an empty one is %q", got)
		}
	}
}

func TestKeys(t *testing.T) {
	var o Object
	if o.Has("a") || len(o.Keys()) != 0 {
		t.Error("an empty object has no keys")
	}
	o.Set("b", nil)
	o.Set("a", 1)
	o.Keys()[0] = "changed"
	if !o.Has("b") || o.Has("c") || !slices.Equal(o.Keys(), []string{"b", "a"}) {
		t.Errorf("keys are %q", o.Keys())
	}
}

func TestLower(t *testing.T) {
	if got := Lower("AZ az É \u212a ſ"); got != "az az É \u212a ſ" {
		t.Errorf("got %q", got)
	}
}

func TestDelete(t *testing.T) {
	o := &Object{}
	o.Delete("none")
	for _, key := range []string{"a", "b", "c"} {
		o.Set(key, key)
	}
	o.Delete("b")
	o.Delete("b")
	o.Set("d", nil)
	if got := Compact(o); got != `{"a":"a","c":"c","d":null}` || o.Has("b") {
		t.Errorf("got %s", got)
	}
}

func TestChildGivenAndParseObject(t *testing.T) {
	o := ParseObject([]byte(`{"a":{"b":1},"c":2} more`))
	if o == nil || Text(Child(o, "a").Get("b")) != "1" || len(Child(o, "c").Keys()) != 0 || len(Child(o, "d").Keys()) != 0 {
		t.Errorf("got %v", o)
	}
	if ParseObject([]byte("[]")) != nil || ParseObject([]byte("nope")) != nil {
		t.Error("what isn't an object must be nil")
	}
	if Given(nil) || Given(false) || !Given("") || !Given(true) {
		t.Error("only null and false count as missing")
	}
}
