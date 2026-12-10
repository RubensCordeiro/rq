package rqfacts

import (
	"encoding/json"

	"github.com/RubensCordeiro/rq/rqkit/results"
)

const (
	schema  = 1
	maxSize = 5 << 20
)

type Status string

const (
	OK           Status = "ok"
	PlayerFailed Status = "player_failed"
	Error        Status = "error"
	Skipped      Status = "skipped"
)

type File struct {
	Schema     int              `json:"schema"`
	Run        RunInfo          `json:"run"`
	Collectors map[string]Entry `json:"collectors"`
	Probes     map[string]Entry `json:"probes"`
}

type RunInfo struct {
	Challenge         string                  `json:"challenge"`
	ChallengeVersion  string                  `json:"challenge_version"`
	Stage             string                  `json:"stage"`
	Nonce             string                  `json:"nonce"`
	Seed              string                  `json:"seed"`
	RQVersion         string                  `json:"rq_version"`
	WrittenAt         string                  `json:"written_at"`
	WallMs            int64                   `json:"wall_ms"`
	Engine            Engine                  `json:"engine"`
	Images            map[string]string       `json:"images"`
	Tools             map[string]results.Tool `json:"tools,omitempty"`
	GeneratorLagP99Ms int64                   `json:"generator_lag_p99_ms"`
}

type Engine struct {
	Name       string `json:"name"`
	Version    string `json:"version"`
	Cgroup     string `json:"cgroup"`
	Arch       string `json:"arch"`
	MemTotalMB int64  `json:"mem_total_mb"`
}

type Entry struct {
	Status     Status          `json:"status"`
	Code       string          `json:"code,omitempty"`
	Message    string          `json:"message,omitempty"`
	StartedMs  int64           `json:"started_ms"`
	DurationMs int64           `json:"duration_ms"`
	Data       json.RawMessage `json:"data"`
}
