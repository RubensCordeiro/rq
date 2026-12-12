package httpscript

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
)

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
	if s.Profiles == nil {
		s.Profiles = map[string]Profile{}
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
			return Script{}, &DecodeError{Path: ute.Field, Message: "expected " + ute.Type.String() + ", got " + ute.Value, Offset: ute.Offset}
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
	entryShape = &shape{fields: leaf("times", "status", "headers", "json", "text", "body_b64", "delay_ms", "behavior", "bytes_per_s")}
	routeShape = &shape{fields: map[string]*shape{
		"id": nil, "method": nil, "path": nil, "etag": nil, "body_parse": nil,
		"when": {fields: leaf("query", "headers", "json")},
		"verify": {fields: map[string]*shape{
			"hmac_sha256": {fields: leaf("header", "secret_env", "prefix", "over")},
		}},
		"respond": {each: entryShape},
	}}
	scriptShape = &shape{fields: map[string]*shape{
		"schema": nil, "profile": nil,
		"profiles": {each: &shape{fields: map[string]*shape{"routes": {each: routeShape}}}},
		"default":  entryShape,
	}}
)

func leaf(names ...string) map[string]*shape {
	m := make(map[string]*shape, len(names))
	for _, n := range names {
		m[n] = nil
	}
	return m
}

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
			if sh.each != nil {
				if p, ok := unknownField(x[k], sh.each, child); ok {
					return p, true
				}
				continue
			}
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
