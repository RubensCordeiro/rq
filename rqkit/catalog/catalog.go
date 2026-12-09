package catalog

type Catalog struct {
	Schema       int     `json:"schema"`
	Sequence     int     `json:"sequence"`
	GeneratedAt  string  `json:"generated_at"`
	RQMinVersion string  `json:"rq_min_version"`
	KitsBaseURL  string  `json:"kits_base_url"`
	Entries      []Entry `json:"entries"`
}

type Entry struct {
	Slug             string         `json:"slug"`
	Kind             string         `json:"kind"`
	ChallengeVersion string         `json:"challenge_version"`
	Requires         []string       `json:"requires,omitempty"`
	Kits             map[string]Kit `json:"kits"`
	Images           []Image        `json:"images"`
	Tools            []Tool         `json:"tools,omitempty"`
}

type Kit struct {
	SHA256        string `json:"sha256"`
	Size          int64  `json:"size"`
	UnpackedBytes int64  `json:"unpacked_bytes"`
}

type Image struct {
	Role string `json:"role"`
	Ref  string `json:"ref"`
}

type Tool struct {
	Name           string                  `json:"name"`
	Version        string                  `json:"version"`
	Platforms      map[string]ToolPlatform `json:"platforms"`
	ProviderMirror *ProviderMirror         `json:"provider_mirror,omitempty"`
}

type ToolPlatform struct {
	ArchiveSHA256 string `json:"archive_sha256"`
	ArchiveSize   int64  `json:"archive_size"`
	BinarySHA256  string `json:"binary_sha256"`
}

type ProviderMirror struct {
	SHA256 string `json:"sha256"`
}
