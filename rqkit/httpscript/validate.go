package httpscript

import (
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
)

func Validate(s Script) []Error {
	var errs []Error
	add := func(path, format string, args ...any) {
		errs = append(errs, Error{Path: path, Message: fmt.Sprintf(format, args...)})
	}

	if s.Schema != "" && s.Schema != SchemaID {
		add("schema", "must be %q, got %q", SchemaID, s.Schema)
	}
	if s.Profile != "" {
		if _, ok := s.Profiles[s.Profile]; !ok {
			add("profile", "profile %q is not in profiles", s.Profile)
		}
	}
	if len(s.Profiles) > MaxProfiles {
		add("profiles", "at most %d profiles, got %d", MaxProfiles, len(s.Profiles))
	}

	names := make([]string, 0, len(s.Profiles))
	for n := range s.Profiles {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		validateProfile("profiles."+name, s.Profiles[name], add)
	}
	if s.Default != nil {
		validateEntry("default", *s.Default, add)
	}

	if b, err := Marshal(s); err == nil && len(b) > MaxScriptBytes {
		add("", "script is %d bytes when encoded, at most %d", len(b), MaxScriptBytes)
	}
	return errs
}

type adder func(path, format string, args ...any)

func validateProfile(path string, p Profile, add adder) {
	routesPath := path + ".routes"
	if len(p.Routes) > MaxRoutesPerProfile {
		add(routesPath, "at most %d routes in a profile, got %d", MaxRoutesPerProfile, len(p.Routes))
	}
	seen := map[string]bool{}
	for i, r := range p.Routes {
		rp := fmt.Sprintf("%s[%d]", routesPath, i)
		if r.RouteID != "" {
			if seen[r.RouteID] {
				add(rp+".id", "route id %q is used twice in this profile", r.RouteID)
			}
			seen[r.RouteID] = true
		}
		validatePath(rp+".path", r.Path, add)
		validateRoute(rp, r, add)
	}
}

func validatePath(path, p string, add adder) {
	if !strings.HasPrefix(p, "/") {
		add(path, "must start with /, got %q", p)
		return
	}
	segs := strings.Split(p[1:], "/")
	for i, seg := range segs {
		if strings.Contains(seg, "*") && (seg != "*" || i != len(segs)-1) {
			add(path, "* is allowed only as the whole last segment, got %q", p)
		}
		if seg == "{}" {
			add(path, "empty {name} segment in %q", p)
		} else if strings.ContainsAny(seg, "{}") && !wellFormedName(seg) {
			add(path, "malformed {name} segment %q", seg)
		}
	}
}

func wellFormedName(seg string) bool {
	return strings.HasPrefix(seg, "{") && strings.HasSuffix(seg, "}") &&
		strings.Count(seg, "{") == 1 && strings.Count(seg, "}") == 1
}

func validateRoute(rp string, r Route, add adder) {
	if r.Verify != nil {
		vp := rp + ".verify"
		if r.Verify.HMACSHA256 == nil {
			add(vp, "needs hmac_sha256")
		} else {
			h := r.Verify.HMACSHA256
			if h.Header == "" {
				add(vp+".hmac_sha256.header", "is required")
			}
			if h.SecretEnv == "" {
				add(vp+".hmac_sha256.secret_env", "is required")
			}
		}
	}
	if r.ParseMode != "" && !slices.Contains([]string{"json", "ndjson", "form", "none"}, r.ParseMode) {
		add(rp+".body_parse", "must be json, ndjson, form or none, got %q", r.ParseMode)
	}
	for i, e := range r.Replies {
		validateEntry(fmt.Sprintf("%s.respond[%d]", rp, i), e, add)
	}
}

func validateEntry(path string, e Entry, add adder) {
	if e.Status < 100 || e.Status > 599 {
		add(path+".status", "must be 100 to 599, got %d", e.Status)
	}
	if e.Repeat != nil && *e.Repeat < 1 {
		add(path+".times", "must be at least 1, got %d", *e.Repeat)
	}
	bodies := 0
	if len(e.JSONBody) > 0 {
		bodies++
		if !json.Valid(e.JSONBody) {
			add(path+".json", "is not valid JSON")
		}
	}
	if e.TextBody != nil {
		bodies++
	}
	if e.Base64 != nil {
		bodies++
	}
	if bodies > 1 {
		add(path, "at most one of json, text and body_b64")
	}
	if e.DelayMS < 0 || e.DelayMS > MaxDelayMS {
		add(path+".delay_ms", "must be 0 to %d, got %d", MaxDelayMS, e.DelayMS)
	}
	switch e.Behavior {
	case "", BehaviorNormal, BehaviorHang, BehaviorReset:
	case BehaviorSlowBody:
		if e.BytesPerS < 1 {
			add(path+".bytes_per_s", "slow_body needs bytes_per_s of at least 1")
		}
	default:
		add(path+".behavior", "must be normal, hang, reset or slow_body, got %q", e.Behavior)
	}
}
