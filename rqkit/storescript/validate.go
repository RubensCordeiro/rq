package storescript

import (
	"encoding/base64"
	"fmt"
	"regexp"
	"strings"
)

var keyPattern = regexp.MustCompile(KeyPatternText)

func Validate(s Script) []Error {
	var errs []Error
	add := func(path, format string, args ...any) {
		errs = append(errs, Error{Path: path, Message: fmt.Sprintf(format, args...)})
	}

	if s.Schema != "" && s.Schema != SchemaID {
		add("schema", "must be %q, got %q", SchemaID, s.Schema)
	}
	if len(s.Seed) > MaxObjects {
		add("seed", "at most %d objects, got %d", MaxObjects, len(s.Seed))
	}
	seen := map[string]bool{}
	total := 0
	for i, o := range s.Seed {
		p := fmt.Sprintf("seed[%d]", i)
		if !keyPattern.MatchString(o.Key) {
			add(p+".key", "must match %s, got %q", KeyPatternText, o.Key)
		} else if strings.Contains(o.Key, "..") {
			add(p+".key", "must not hold .., got %q", o.Key)
		}
		if seen[o.Key] {
			add(p+".key", "key %q is used twice", o.Key)
		}
		seen[o.Key] = true
		if o.TextBody != nil && o.Base64 != nil {
			add(p, "at most one of text and body_b64")
		}
		if o.TextBody != nil {
			total += len(*o.TextBody)
		}
		if o.Base64 != nil {
			raw, err := base64.StdEncoding.DecodeString(*o.Base64)
			if err != nil {
				add(p+".body_b64", "is not valid base64")
			}
			total += len(raw)
		}
	}
	if total > MaxBodyBytes {
		add("seed", "bodies are %d bytes in total, at most 1 MB (%d)", total, MaxBodyBytes)
	}
	return errs
}
