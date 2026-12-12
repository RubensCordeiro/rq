package rqfacts

type CacheHit struct {
	FirstBuild CacheBuild   `json:"first_build"`
	Rebuild    CacheRebuild `json:"rebuild"`
}

type CacheBuild struct {
	Steps int `json:"steps"`
}

type CacheRebuild struct {
	Steps         []CacheStep `json:"steps"`
	Total         int         `json:"total"`
	Cached        int         `json:"cached"`
	FirstUncached int         `json:"first_uncached"`
}

type CacheStep struct {
	N           int    `json:"n"`
	Instruction string `json:"instruction"`
	Cached      bool   `json:"cached"`
}

type Scan struct {
	Scanner  Scanner       `json:"scanner"`
	DB       ScanDB        `json:"db"`
	Summary  ScanSummary   `json:"summary"`
	Findings []ScanFinding `json:"findings"`
}

type Scanner struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type ScanDB struct {
	Digest  string `json:"digest"`
	BuiltAt string `json:"built_at"`
}

type ScanSummary struct {
	Critical        int `json:"critical"`
	High            int `json:"high"`
	FixableCritical int `json:"fixable_critical"`
	FixableHigh     int `json:"fixable_high"`
}

type ScanFinding struct {
	ID        string `json:"id"`
	Severity  string `json:"severity"`
	Package   string `json:"package"`
	Installed string `json:"installed"`
	Fixed     string `json:"fixed"`
}

type SecretLeakScan struct {
	Found   []SecretLeak `json:"found"`
	Scanned []string     `json:"scanned"`
}

type SecretLeak struct {
	Needle int    `json:"needle"`
	Where  string `json:"where"`
}
