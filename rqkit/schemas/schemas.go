package schemas

import (
	"bytes"
	_ "embed"
	"fmt"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

var messagePrinter = message.NewPrinter(language.English)

type Name string

const (
	Results       Name = "results.schema.json"
	Catalog       Name = "catalog.schema.json"
	QualityReport Name = "quality-report.schema.json"
)

//go:embed results.schema.json
var resultsSchema []byte

//go:embed catalog.schema.json
var catalogSchema []byte

//go:embed quality-report.schema.json
var qualityReportSchema []byte

func Bytes(n Name) []byte {
	switch n {
	case Results:
		return resultsSchema
	case Catalog:
		return catalogSchema
	case QualityReport:
		return qualityReportSchema
	}
	return nil
}

func Check(n Name, doc []byte) error {
	raw := Bytes(n)
	if raw == nil {
		return fmt.Errorf("unknown schema %q", n)
	}
	schemaDoc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	if err := c.AddResource(string(n), schemaDoc); err != nil {
		return err
	}
	s, err := c.Compile(string(n))
	if err != nil {
		return err
	}
	inst, err := jsonschema.UnmarshalJSON(bytes.NewReader(doc))
	if err != nil {
		return fmt.Errorf("not valid JSON: %w", err)
	}
	verr := s.Validate(inst)
	if verr == nil {
		return nil
	}
	ve, ok := verr.(*jsonschema.ValidationError)
	if !ok {
		return verr
	}
	var lines []string
	seen := map[string]bool{}
	collect(ve, &lines, seen)
	return fmt.Errorf("%s", strings.Join(lines, "; "))
}

func collect(ve *jsonschema.ValidationError, lines *[]string, seen map[string]bool) {
	if len(ve.Causes) == 0 {
		path := "/" + strings.Join(ve.InstanceLocation, "/")
		line := path + " " + ve.ErrorKind.LocalizedString(messagePrinter)
		if !seen[line] {
			seen[line] = true
			*lines = append(*lines, line)
		}
		return
	}
	for _, c := range ve.Causes {
		collect(c, lines, seen)
	}
}
