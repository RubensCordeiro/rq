// Package httpscript holds the types of the rq.http-script/1 script that the
// http Fake runs, a builder for Tester authors, and Validate.
package httpscript

import (
	"encoding/json"
	"fmt"
)

const SchemaID = "rq.http-script/1"

const (
	MaxRoutesPerProfile = 64
	MaxProfiles         = 32
	MaxScriptBytes      = 1 << 20
	MaxDelayMS          = 30000
)

type Script struct {
	Schema   string             `json:"schema"`
	Profile  string             `json:"profile,omitempty"`
	Profiles map[string]Profile `json:"profiles"`
	Default  *Entry             `json:"default,omitempty"`
}

type Profile struct {
	Routes []Route `json:"routes"`
}

// Route and Entry carry the builder methods ID, When, Respond, Times, JSON and
// so on, so their fields cannot share those names.
type Route struct {
	RouteID   string  `json:"id,omitempty"`
	Method    string  `json:"method,omitempty"`
	Path      string  `json:"path"`
	Guard     *When   `json:"when,omitempty"`
	Verify    *Verify `json:"verify,omitempty"`
	ETagValue string  `json:"etag,omitempty"`
	ParseMode string  `json:"body_parse,omitempty"`
	Replies   []Entry `json:"respond,omitempty"`
}

type When struct {
	Query   map[string]string `json:"query,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`
	JSON    map[string]any    `json:"json,omitempty"`
}

type Verify struct {
	HMACSHA256 *HMAC `json:"hmac_sha256,omitempty"`
}

type HMAC struct {
	Header    string `json:"header"`
	SecretEnv string `json:"secret_env"`
	Prefix    string `json:"prefix,omitempty"`
	Over      string `json:"over,omitempty"`
}

type Entry struct {
	Repeat    *int              `json:"times,omitempty"`
	Status    int               `json:"status"`
	Headers   map[string]string `json:"headers,omitempty"`
	JSONBody  json.RawMessage   `json:"json,omitempty"`
	TextBody  *string           `json:"text,omitempty"`
	Base64    *string           `json:"body_b64,omitempty"`
	DelayMS   int               `json:"delay_ms,omitempty"`
	Behavior  string            `json:"behavior,omitempty"`
	BytesPerS int               `json:"bytes_per_s,omitempty"`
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
