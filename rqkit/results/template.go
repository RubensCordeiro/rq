package results

import (
	"fmt"
	"regexp"
	"strings"
)

var paramName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

type Segment struct {
	Text  string
	Name  string
	Kind  string
	Param bool
}

func ParseTemplate(tpl string) ([]Segment, error) {
	var segs []Segment
	seen := map[string]bool{}
	var text strings.Builder
	flush := func() {
		if text.Len() > 0 {
			segs = append(segs, Segment{Text: text.String()})
			text.Reset()
		}
	}
	for i := 0; i < len(tpl); i++ {
		switch c := tpl[i]; c {
		case '}':
			return nil, fmt.Errorf("unbalanced brace: stray } at position %d", i)
		case '{':
			end := strings.IndexAny(tpl[i+1:], "{}")
			if end < 0 || tpl[i+1+end] == '{' {
				return nil, fmt.Errorf("unbalanced brace: { at position %d is not closed", i)
			}
			body := tpl[i+1 : i+1+end]
			name, kind, _ := strings.Cut(body, ":")
			if !paramName.MatchString(name) {
				return nil, fmt.Errorf("bad parameter name %q", name)
			}
			if kind != "" && !validKind(kind) {
				return nil, fmt.Errorf("unknown kind %q for parameter %q", kind, name)
			}
			if seen[name] {
				return nil, fmt.Errorf("parameter %q is used twice", name)
			}
			seen[name] = true
			flush()
			segs = append(segs, Segment{Name: name, Kind: kind, Param: true})
			i += end + 1
		default:
			text.WriteByte(c)
		}
	}
	flush()
	return segs, nil
}

func EntryFromTemplate(tpl string) (CatalogEntry, error) {
	segs, err := ParseTemplate(tpl)
	if err != nil {
		return CatalogEntry{}, err
	}
	e := CatalogEntry{Params: map[string]string{}}
	var en strings.Builder
	for _, s := range segs {
		if !s.Param {
			en.WriteString(s.Text)
			continue
		}
		if s.Kind == "" {
			return CatalogEntry{}, fmt.Errorf("parameter %q has no kind", s.Name)
		}
		e.Params[s.Name] = s.Kind
		en.WriteString("{" + s.Name + "}")
	}
	e.EN = en.String()
	return e, nil
}
