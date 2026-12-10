package results

type Status string

const (
	Pass    Status = "pass"
	Fail    Status = "fail"
	Partial Status = "partial"
	NotRun  Status = "not_run"
	Error   Status = "error"
)

const (
	IntegrityOK       = "ok"
	IntegrityModified = "modified"
)

const IntegrityStageID = "I"

type Requirement struct {
	ID         string         `json:"id"`
	Status     Status         `json:"status"`
	Code       string         `json:"code,omitempty"`
	Params     map[string]any `json:"params,omitempty"`
	Message    string         `json:"message,omitempty"`
	DurationMs int64          `json:"duration_ms"`
}

type Stage struct {
	ID           string        `json:"id"`
	Status       Status        `json:"status"`
	Requirements []Requirement `json:"requirements"`
}

type Tool struct {
	Version      string `json:"version"`
	BinarySHA256 string `json:"binary_sha256"`
}

type Fake struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type DesignReview struct {
	Finished bool              `json:"finished"`
	Ratings  map[string]string `json:"ratings"`
}

type PartMeta struct {
	Seed               string            `json:"seed"`
	Nonce              string            `json:"nonce"`
	TesterImageDigest  string            `json:"tester_image_digest"`
	Images             map[string]string `json:"images"`
	Tools              map[string]Tool   `json:"tools"`
	FactsSHA256        string            `json:"facts_sha256"`
	Fakes              []Fake            `json:"fakes"`
	MachineSpeedFactor float64           `json:"machine_speed_factor"`
	DurationMs         int64             `json:"duration_ms"`
}

type Meta struct {
	PartMeta
	PostgresImageDigest string `json:"postgres_image_digest"`
	ConfigHash          string `json:"config_hash"`
	RepoTreeHash        string `json:"repo_tree_hash"`
	StartedAt           string `json:"started_at"`
}

type File struct {
	Version          int               `json:"version"`
	Challenge        string            `json:"challenge"`
	ChallengeVersion string            `json:"challenge_version"`
	PlayLanguage     string            `json:"play_language"`
	Status           Status            `json:"status"`
	Integrity        string            `json:"integrity"`
	IntegrityChecks  []Stage           `json:"integrity_checks"`
	Stages           []Stage           `json:"stages"`
	AntiCheat        []Stage           `json:"anti_cheat"`
	Extensions       []Stage           `json:"extensions"`
	Quality          map[string]string `json:"quality"`
	DesignReview     *DesignReview     `json:"design_review,omitempty"`
	Meta             Meta              `json:"meta"`
}

type PartRequirement struct {
	Requirement
	Title  string   `json:"title"`
	Tip    string   `json:"tip,omitempty"`
	Detail []string `json:"detail,omitempty"`
}

type PartStage struct {
	ID           string            `json:"id"`
	Title        string            `json:"title"`
	Status       Status            `json:"status"`
	Requirements []PartRequirement `json:"requirements"`
}

type Part struct {
	Version          int         `json:"version"`
	Challenge        string      `json:"challenge"`
	ChallengeVersion string      `json:"challenge_version"`
	Status           Status      `json:"status"`
	Integrity        string      `json:"integrity"`
	IntegrityChecks  []PartStage `json:"integrity_checks,omitempty"`
	Stages           []PartStage `json:"stages"`
	AntiCheat        []PartStage `json:"anti_cheat,omitempty"`
	Extensions       []PartStage `json:"extensions,omitempty"`
	Meta             PartMeta    `json:"meta"`
}
