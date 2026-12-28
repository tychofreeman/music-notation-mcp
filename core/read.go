package core

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// ScoreError says what is wrong. For a bad description it holds every problem
// found, so that a caller can fix them in one pass.
type ScoreError struct{ Problems []string }

func (e *ScoreError) Error() string { return strings.Join(e.Problems, "\n") }

func scoreErrorf(format string, args ...any) error {
	return &ScoreError{[]string{fmt.Sprintf(format, args...)}}
}

// problems collects everything wrong with a description.
type problems []string

func (p *problems) add(format string, args ...any) {
	*p = append(*p, fmt.Sprintf(format, args...))
}

// object is a JSON object being read, with where it is for error messages.
type object struct {
	fields   map[string]any
	where    string
	problems *problems
}

func decode(data []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, scoreErrorf("the score isn't valid JSON: %v", err)
	}
	if d.More() {
		return nil, scoreErrorf("the score isn't valid JSON: there is text after the end of it")
	}
	return v, nil
}

// quote shows a JSON value in an error message.
func quote(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.Encode(v)
	return strings.TrimSpace(b.String())
}

func (o object) has(name string) bool {
	_, ok := o.fields[name]
	return ok
}

func (o object) allowOnly(names ...string) {
	slices.Sort(names)
	for _, k := range slices.Sorted(maps.Keys(o.fields)) {
		if !slices.Contains(names, k) {
			o.problems.add("%s: unknown field %q (allowed: %s)", o.where, k, strings.Join(names, ", "))
		}
	}
}

// text reads an optional string.
func (o object) text(name string) string {
	v, ok := o.fields[name]
	s, isString := v.(string)
	if ok && !isString {
		o.problems.add("%s: %s must be a string", o.where, name)
	}
	return s
}

// flag reads an optional true or false.
func (o object) flag(name string) bool {
	v, ok := o.fields[name]
	b, isBool := v.(bool)
	if ok && !isBool {
		o.problems.add("%s: %s must be true or false", o.where, name)
	}
	return b
}

// list reads an optional list.
func (o object) list(name string) []any {
	v, ok := o.fields[name]
	l, isList := v.([]any)
	if ok && !isList {
		o.problems.add("%s: '%s' must be a list", o.where, name)
	}
	return l
}

// wholeNumber accepts 5 and 5.0, but not "5" or 5.5.
func wholeNumber(v any) (int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	f, err := n.Float64()
	if err != nil || f != float64(int32(f)) {
		return 0, false
	}
	return int(f), true
}
