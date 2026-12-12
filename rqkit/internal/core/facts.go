package core

import (
	"strings"

	"github.com/RubensCordeiro/rq/rqkit/manifest"
	"github.com/RubensCordeiro/rq/rqkit/results"
)

func RunningStage(t *T) manifest.Stage {
	id, _, _ := strings.Cut(t.id, ".")
	for _, s := range t.manifest.Stages {
		if s.ID == id {
			return s
		}
	}
	return manifest.Stage{}
}

type factsMeta struct {
	sha256 string
	images map[string]string
}

func SetFactsMeta(t *T, sha256 string, images map[string]string) {
	t.scope.facts.Store(&factsMeta{sha256, images})
}

func (s *scope) fillMeta(m *results.PartMeta) {
	m.Fakes = append(m.Fakes, s.fakes...)
	f := s.facts.Load()
	if f == nil {
		return
	}
	m.FactsSHA256 = f.sha256
	if f.images != nil {
		m.Images = f.images
	}
}
