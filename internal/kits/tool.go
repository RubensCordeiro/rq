package kits

import (
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"

	"github.com/RubensCordeiro/rq/internal/practice"
	"go.yaml.in/yaml/v3"
)

type Source struct {
	URL     string
	Hosts   []string
	Archive string
	Member  string
}

var sources = map[string]Source{
	"tofu": {
		URL:     "https://github.com/opentofu/opentofu/releases/download/v{version}/tofu_{version}_{os}_{arch}.tar.gz",
		Hosts:   []string{"github.com", "release-assets.githubusercontent.com"},
		Archive: "tar.gz",
		Member:  "tofu",
	},
}

var goos, goarch = runtime.GOOS, runtime.GOARCH

const (
	toolUnpackLimit = 400 << 20
	maxRedirects    = 10
)

type Build struct {
	ArchiveSHA256 string `yaml:"archive_sha256"`
	ArchiveSize   int64  `yaml:"archive_size"`
	BinarySHA256  string `yaml:"binary_sha256"`
}

type Pin struct {
	Name      string
	Version   string           `yaml:"version"`
	Platforms map[string]Build `yaml:"platforms"`
}

func Platform() string { return goos + "_" + goarch }

func (p Pin) Build() (Build, error) {
	b, ok := p.Platforms[Platform()]
	if !ok {
		return Build{}, newError(Integrity, "no pinned build for %s", Platform())
	}
	if !hexPattern.MatchString(b.ArchiveSHA256) || !hexPattern.MatchString(b.BinarySHA256) || b.ArchiveSize <= 0 {
		return Build{}, newError(Integrity, "versions.yml has a bad pin for %s on %s", p.Name, Platform())
	}
	return b, nil
}

func Pins(q practice.Quest) ([]Pin, error) {
	data, err := os.ReadFile(filepath.Join(q.Dir, "versions.yml"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, newError(Fault, "cannot read quests/%s/versions.yml: %v", q.Folder, err)
	}
	var v struct {
		Tools map[string]Pin `yaml:"tools"`
	}
	if err := yaml.Unmarshal(data, &v); err != nil {
		return nil, newError(Integrity, "quests/%s/versions.yml is not valid: %v", q.Folder, err)
	}
	pins := make([]Pin, 0, len(v.Tools))
	for name, p := range v.Tools {
		p.Name = name
		pins = append(pins, p)
	}
	sort.Slice(pins, func(i, j int) bool { return pins[i].Name < pins[j].Name })
	return pins, nil
}

func FindPin(q practice.Quest, name string) (Pin, error) {
	pins, err := Pins(q)
	if err != nil {
		return Pin{}, err
	}
	var names []string
	for _, p := range pins {
		if p.Name == name {
			return p, nil
		}
		names = append(names, p.Name)
	}
	list := "It pins none."
	if len(names) > 0 {
		list = "It pins: " + strings.Join(names, ", ") + "."
	}
	return Pin{}, newError(Player, "this Quest does not pin a host tool called %q. %s", name, list)
}

type CacheState string

const (
	StateCached     CacheState = "cached"
	StateNotFetched CacheState = "not fetched"
	StateMismatch   CacheState = "hash mismatch"
)

func CachePath(cacheDir, name string, b Build) string {
	return filepath.Join(cacheDir, "tools", b.BinarySHA256, name)
}

func Cached(cacheDir string, p Pin) (CacheState, error) {
	b, err := p.Build()
	if err != nil {
		return "", err
	}
	return cacheState(CachePath(cacheDir, p.Name, b), b), nil
}

func cacheState(path string, b Build) CacheState {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return StateNotFetched
	}
	if err != nil {
		return StateMismatch
	}
	defer func() { _ = f.Close() }()
	_, sum, err := hashCopy(io.Discard, f)
	if err != nil || sum != b.BinarySHA256 {
		return StateMismatch
	}
	return StateCached
}

type ToolOptions struct {
	Client   *http.Client
	CacheDir string
	Quest    practice.Quest
	Name     string
	Log      io.Writer
}

type Binary struct {
	Name    string
	Version string
	Path    string
	SHA256  string
	Result  string
	Message string
}

const (
	ResultFetched  = "fetched"
	ResultCached   = "already fetched"
	ResultReplaced = "fetched again"
)

func Tool(ctx context.Context, o ToolOptions) (Binary, error) {
	pin, err := FindPin(o.Quest, o.Name)
	if err != nil {
		return Binary{}, err
	}
	src, ok := sources[o.Name]
	if !ok {
		return Binary{}, newError(Integrity, "this rq does not know the host tool %q. Update rq.", o.Name)
	}
	b, err := pin.Build()
	if err != nil {
		return Binary{}, err
	}
	log := o.Log
	if log == nil {
		log = io.Discard
	}
	bin := Binary{Name: o.Name, Version: pin.Version, Path: CachePath(o.CacheDir, o.Name, b), SHA256: b.BinarySHA256}
	state := cacheState(bin.Path, b)
	fmt.Fprintf(log, "cache %s: %s\n", bin.Path, state)
	if state == StateCached {
		bin.Result = ResultCached
		bin.Message = fmt.Sprintf("%s %s already fetched", o.Name, pin.Version)
		return bin, nil
	}

	raw := strings.NewReplacer("{version}", pin.Version, "{os}", goos, "{arch}", goarch).Replace(src.URL)
	u, err := url.Parse(raw)
	if err != nil {
		return Binary{}, newError(Fault, "bad URL for %s: %v", o.Name, err)
	}
	if err := allowed(u, src); err != nil {
		return Binary{}, err
	}
	dir := filepath.Join(o.CacheDir, "tools")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return Binary{}, newError(Fault, "cannot make %s: %v", dir, err)
	}
	archive, err := download(ctx, toolClient(o.Client, src, log), u.String(), dir, b, o.Name, log)
	if err != nil {
		return Binary{}, err
	}
	defer func() { _ = os.Remove(archive) }()
	if err := extract(archive, dir, src, b, bin.Path, log); err != nil {
		return Binary{}, err
	}
	bin.Result = ResultFetched
	bin.Message = fmt.Sprintf("%s %s fetched and verified (sha256 %s...)", o.Name, pin.Version, b.ArchiveSHA256[:8])
	if state == StateMismatch {
		bin.Result = ResultReplaced
		bin.Message = fmt.Sprintf("%s %s: the cached file did not match the pin, fetched again and verified (sha256 %s...)", o.Name, pin.Version, b.ArchiveSHA256[:8])
	}
	return bin, nil
}

func allowed(u *url.URL, src Source) error {
	if u.Scheme != "https" {
		return newError(Integrity, "refusing %s: only https is allowed", u.Redacted())
	}
	if !slices.Contains(src.Hosts, strings.ToLower(u.Hostname())) {
		return newError(Integrity, "refusing %s: %s is not a host this tool may come from", u.Redacted(), u.Hostname())
	}
	return nil
}

func toolClient(base *http.Client, src Source, log io.Writer) *http.Client {
	c := &http.Client{Timeout: NewClient().Timeout}
	if base != nil {
		copied := *base
		c = &copied
	}
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return newError(Integrity, "too many redirects")
		}
		if err := allowed(req.URL, src); err != nil {
			return err
		}
		fmt.Fprintf(log, "redirect to %s: allowed host\n", req.URL.Redacted())
		return nil
	}
	return c
}

func download(ctx context.Context, client *http.Client, rawURL, dir string, b Build, name string, log io.Writer) (string, error) {
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", newError(Fault, "cannot write in %s: %v", dir, err)
	}
	keep := false
	defer func() {
		_ = tmp.Close()
		if !keep {
			_ = os.Remove(tmp.Name())
		}
	}()
	fmt.Fprintf(log, "GET %s\n", rawURL)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", newError(Fault, "bad URL for %s: %v", name, err)
	}
	resp, err := client.Do(req)
	if err != nil {
		var refused *Error
		switch {
		case errors.As(err, &refused):
			return "", refused
		case ctx.Err() != nil:
			return "", ctx.Err()
		}
		return "", &Error{Kind: Offline, Msg: fmt.Sprintf("cannot download %s: %v; run rq tool fetch while online", name, errors.Unwrap(err)), Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", newError(Offline, "%s answered %d; run rq tool fetch while online", rawURL, resp.StatusCode)
	}
	limit := b.ArchiveSize + slack
	n, sum, err := hashCopy(tmp, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", &Error{Kind: Offline, Msg: fmt.Sprintf("download of %s broke off: %v; run rq tool fetch while online", name, err), Err: err}
	}
	if n > limit {
		return "", newError(Integrity, "the %s archive is bigger than the pinned size (%d bytes) plus 1 KB, download stopped", name, b.ArchiveSize)
	}
	if n != b.ArchiveSize {
		return "", newError(Integrity, "%s archive size mismatch: got %d bytes, the pin says %d", name, n, b.ArchiveSize)
	}
	fmt.Fprintf(log, "archive size %d bytes: matches the pin\n", n)
	if sum != b.ArchiveSHA256 {
		return "", newError(Integrity, "%s archive sha256 mismatch: got %s, the pin says %s", name, sum, b.ArchiveSHA256)
	}
	fmt.Fprintf(log, "archive sha256 %s: matches the pin\n", sum)
	if err := tmp.Close(); err != nil {
		return "", newError(Fault, "cannot write %s: %v", tmp.Name(), err)
	}
	keep = true
	return tmp.Name(), nil
}

func extract(archive, dir string, src Source, b Build, dest string, log io.Writer) error {
	what := "the " + src.Member + " archive"
	f, err := os.Open(archive)
	if err != nil {
		return newError(Fault, "cannot open %s: %v", archive, err)
	}
	defer func() { _ = f.Close() }()
	if src.Archive != "tar.gz" {
		return newError(Fault, "unsupported archive kind %q", src.Archive)
	}
	gz, err := gzip.NewReader(f)
	if err != nil {
		return newError(Integrity, "%s is not a gzip file: %v", what, err)
	}
	defer func() { _ = gz.Close() }()
	scratch, err := os.MkdirTemp(dir, ".unpack-*")
	if err != nil {
		return newError(Fault, "cannot write in %s: %v", dir, err)
	}
	defer func() { _ = os.RemoveAll(scratch) }()
	if err := unpackTar(gz, scratch, toolUnpackLimit, what); err != nil {
		return err
	}
	member := filepath.Join(scratch, src.Member)
	if info, err := os.Lstat(member); err != nil || !info.Mode().IsRegular() {
		return newError(Integrity, "%s has no file %s", what, src.Member)
	}
	m, err := os.Open(member)
	if err != nil {
		return newError(Fault, "cannot open %s: %v", member, err)
	}
	_, sum, err := hashCopy(io.Discard, m)
	_ = m.Close()
	if err != nil {
		return newError(Fault, "cannot read %s: %v", member, err)
	}
	if sum != b.BinarySHA256 {
		return newError(Integrity, "%s binary sha256 mismatch: got %s, the pin says %s", src.Member, sum, b.BinarySHA256)
	}
	fmt.Fprintf(log, "binary sha256 %s: matches the pin\n", sum)
	if err := os.Chmod(member, 0o755); err != nil {
		return newError(Fault, "cannot write %s: %v", member, err)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return newError(Fault, "cannot make %s: %v", filepath.Dir(dest), err)
	}
	if err := os.Rename(member, dest); err != nil {
		return newError(Fault, "cannot save %s: %v", dest, err)
	}
	return nil
}
