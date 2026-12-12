package storescript

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
)

var indexSegment = regexp.MustCompile(`\.(\d+)`)

func indexPath(p string) string { return indexSegment.ReplaceAllString(p, "[$1]") }

type DecodeError struct {
	Path    string
	Message string
	Offset  int64
}

func (e *DecodeError) Error() string {
	if e.Path != "" {
		return fmt.Sprintf("%s: %s", e.Path, e.Message)
	}
	if e.Offset > 0 {
		return fmt.Sprintf("invalid JSON at byte %d: %s", e.Offset, e.Message)
	}
	return e.Message
}

func Marshal(s Script) ([]byte, error) {
	if s.Schema == "" {
		s.Schema = SchemaID
	}
	if s.Seed == nil {
		s.Seed = []Entry{}
	}
	return json.Marshal(s)
}

func Decode(data []byte) (Script, error) {
	var generic any
	dec := json.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&generic); err != nil {
		return Script{}, syntaxError(err)
	}
	if _, err := dec.Token(); err == nil {
		return Script{}, &DecodeError{Message: "unexpected data after the script", Offset: dec.InputOffset()}
	}
	if path, ok := unknownField(generic, scriptShape, ""); ok {
		return Script{}, &DecodeError{Path: path, Message: "unknown field"}
	}
	var s Script
	if err := json.Unmarshal(data, &s); err != nil {
		var ute *json.UnmarshalTypeError
		if errors.As(err, &ute) {
			return Script{}, &DecodeError{Path: indexPath(ute.Field), Message: "expected " + ute.Type.String() + ", got " + ute.Value, Offset: ute.Offset}
		}
		return Script{}, syntaxError(err)
	}
	if s.Schema == "" {
		s.Schema = SchemaID
	}
	return s, nil
}

func syntaxError(err error) error {
	var se *json.SyntaxError
	if errors.As(err, &se) {
		return &DecodeError{Message: se.Error(), Offset: se.Offset}
	}
	return &DecodeError{Message: err.Error(), Offset: 1}
}

type shape struct {
	fields map[string]*shape
	each   *shape
}

var (
	entryShape = &shape{fields: map[string]*shape{
		"key": nil, "content_type": nil, "text": nil, "body_b64": nil, "cache_control": nil,
	}}
	scriptShape = &shape{fields: map[string]*shape{
		"schema": nil,
		"seed":   {each: entryShape},
	}}
)

func unknownField(v any, sh *shape, path string) (string, bool) {
	if sh == nil {
		return "", false
	}
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			child := join(path, k)
			csh, known := sh.fields[k]
			if !known {
				return child, true
			}
			if p, ok := unknownField(x[k], csh, child); ok {
				return p, true
			}
		}
	case []any:
		if sh.each == nil {
			return "", false
		}
		for i, e := range x {
			if p, ok := unknownField(e, sh.each, fmt.Sprintf("%s[%d]", path, i)); ok {
				return p, true
			}
		}
	}
	return "", false
}

func join(path, k string) string {
	if path == "" {
		return k
	}
	return path + "." + k
}
