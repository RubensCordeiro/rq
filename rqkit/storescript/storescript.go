// Package storescript holds the types of the rq.store-script/1 script that the
// store Fake takes, a builder for Tester authors, and Validate.
package storescript

import "fmt"

const SchemaID = "rq.store-script/1"

const (
	MaxObjects     = 64
	MaxBodyBytes   = 1 << 20
	MaxKeyLength   = 200
	KeyPatternText = "^[A-Za-z0-9._/-]{1,200}$"
)

type Script struct {
	Schema string  `json:"schema"`
	Seed   []Entry `json:"seed"`
}

// Entry is one seeded object. It carries the builder methods ContentType,
// CacheControl, Text and BodyB64, so its fields cannot share those names.
type Entry struct {
	Key       string  `json:"key"`
	Type      string  `json:"content_type,omitempty"`
	TextBody  *string `json:"text,omitempty"`
	Base64    *string `json:"body_b64,omitempty"`
	CacheCtrl string  `json:"cache_control,omitempty"`
}

type Error struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (e Error) Error() string {
	if e.Path == "" {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", e.Path, e.Message)
}
