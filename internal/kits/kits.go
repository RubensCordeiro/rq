package kits

import (
	"archive/tar"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/RubensCordeiro/rq/rqkit/catalog"
	"github.com/klauspost/compress/zstd"
)

type Kind int

const (
	Player Kind = iota
	Integrity
	Offline
	Fault
)

type Error struct {
	Kind Kind
	Msg  string
	Err  error
}

func (e *Error) Error() string { return e.Msg }

func (e *Error) Unwrap() error { return e.Err }

func newError(kind Kind, format string, args ...any) error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}

type Options struct {
	Client      *http.Client
	CatalogURL  string
	KitsBaseURL string
	Entry       catalog.Entry
	Lang        string
	CacheDir    string
	RepoDir     string
}

type File struct {
	Path   string
	Owner  string
	SHA256 string
}

type Result struct {
	Folder           string
	KitSHA256        string
	ChallengeVersion string
	Files            []File
}

const (
	ownerManaged = "managed"
	ownerYours   = "yours"
	slack        = 1024
	maxEntries   = 20000
)

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*/[a-z0-9]+(-[a-z0-9]+)*$`)
	hexPattern  = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

func FolderName(slug string) string { return strings.ReplaceAll(slug, "/", "-") }

func NewClient() *http.Client {
	return &http.Client{
		Timeout: 10 * time.Minute,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

func Install(ctx context.Context, o Options) (Result, error) {
	if !slugPattern.MatchString(o.Entry.Slug) {
		return Result{}, newError(Integrity, "the catalog has a bad Quest id %q", o.Entry.Slug)
	}
	folder := FolderName(o.Entry.Slug)
	target := filepath.Join(o.RepoDir, "quests", folder)
	if _, err := os.Lstat(target); err == nil {
		return Result{}, newError(Player, "%s is already started, use rq update", filepath.ToSlash(filepath.Join("quests", folder)))
	}
	kit, ok := o.Entry.Kits[o.Lang]
	if !ok {
		return Result{}, newError(Player, "%s has no kit for the play language %q", o.Entry.Slug, o.Lang)
	}
	if !hexPattern.MatchString(kit.SHA256) {
		return Result{}, newError(Integrity, "the catalog has a bad sha256 for %s", o.Entry.Slug)
	}
	kitURL, err := resolveURL(o.CatalogURL, o.KitsBaseURL, kit.SHA256)
	if err != nil {
		return Result{}, err
	}
	client := o.Client
	if client == nil {
		client = NewClient()
	}
	archive, err := fetch(ctx, client, kitURL, kit, o.CacheDir)
	if err != nil {
		return Result{}, err
	}

	stagingRoot := filepath.Join(o.RepoDir, ".rq", "staging")
	staging := filepath.Join(stagingRoot, kit.SHA256)
	if err := os.RemoveAll(staging); err != nil {
		return Result{}, newError(Fault, "cannot clear %s: %v", staging, err)
	}
	defer os.RemoveAll(stagingRoot)
	if err := os.MkdirAll(staging, 0o755); err != nil {
		return Result{}, newError(Fault, "cannot make %s: %v", staging, err)
	}
	if err := unpack(archive, staging, kit.UnpackedBytes); err != nil {
		return Result{}, err
	}
	if info, err := os.Lstat(filepath.Join(staging, "versions.yml")); err != nil || !info.Mode().IsRegular() {
		return Result{}, newError(Integrity, "the kit has no versions.yml")
	}
	return apply(o, kit, folder, staging, target)
}

func resolveURL(catalogURL, base, sha string) (string, error) {
	cat, err := url.Parse(catalogURL)
	if err != nil || cat.Host == "" {
		return "", newError(Integrity, "bad catalog URL %q", catalogURL)
	}
	if err := checkScheme(cat); err != nil {
		return "", err
	}
	ref, err := url.Parse(base)
	if err != nil {
		return "", newError(Integrity, "bad kits_base_url %q", base)
	}
	if !strings.HasSuffix(ref.Path, "/") {
		ref.Path += "/"
	}
	u := cat.ResolveReference(ref)
	if u.Host != cat.Host {
		return "", newError(Integrity, "refusing kits on another host (%s, the catalog is on %s)", u.Host, cat.Host)
	}
	if err := checkScheme(u); err != nil {
		return "", err
	}
	u.User = nil
	u.RawQuery, u.Fragment = "", ""
	u.Path += sha + ".tar.zst"
	return u.String(), nil
}

func checkScheme(u *url.URL) error {
	switch u.Scheme {
	case "https":
		return nil
	case "http":
		switch strings.ToLower(u.Hostname()) {
		case "localhost", "127.0.0.1", "::1":
			return nil
		}
		return newError(Integrity, "plain http is only allowed for localhost, 127.0.0.1 and ::1, not %s", u.Hostname())
	}
	return newError(Integrity, "unsupported URL scheme %q", u.Scheme)
}

func fetch(ctx context.Context, client *http.Client, kitURL string, kit catalog.Kit, cacheDir string) (string, error) {
	dir := filepath.Join(cacheDir, "kits")
	final := filepath.Join(dir, kit.SHA256+".tar.zst")
	if _, err := os.Stat(final); err == nil {
		if matches(final, kit) == nil {
			return final, nil
		}
		os.Remove(final)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", newError(Fault, "cannot make %s: %v", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", newError(Fault, "cannot write in %s: %v", dir, err)
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, kitURL, nil)
	if err != nil {
		return "", newError(Fault, "bad kit URL: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", &Error{Kind: Offline, Msg: fmt.Sprintf("cannot download %s: %v", kitURL, errors.Unwrap(err)), Err: err}
	}
	defer resp.Body.Close()
	switch {
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return "", newError(Integrity, "refusing a redirect from %s", kitURL)
	case resp.StatusCode != http.StatusOK:
		return "", newError(Offline, "%s answered %d", kitURL, resp.StatusCode)
	}

	limit := kit.Size + slack
	n, sum, err := hashCopy(tmp, io.LimitReader(resp.Body, limit+1))
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", &Error{Kind: Offline, Msg: fmt.Sprintf("download of %s broke off: %v", kitURL, err), Err: err}
	}
	if n > limit {
		return "", newError(Integrity, "the kit is bigger than the catalog size (%d bytes) plus 1 KB, download stopped", kit.Size)
	}
	if n != kit.Size {
		return "", newError(Integrity, "kit size mismatch: got %d bytes, the catalog says %d", n, kit.Size)
	}
	if sum != kit.SHA256 {
		return "", newError(Integrity, "kit sha256 mismatch: got %s, the catalog says %s", sum, kit.SHA256)
	}
	if err := tmp.Close(); err != nil {
		return "", newError(Fault, "cannot write %s: %v", tmp.Name(), err)
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return "", newError(Fault, "cannot write %s: %v", tmp.Name(), err)
	}
	if err := os.Rename(tmp.Name(), final); err != nil {
		return "", newError(Fault, "cannot save %s: %v", final, err)
	}
	return final, nil
}

func hashCopy(dst io.Writer, src io.Reader) (int64, string, error) {
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(dst, h), src)
	return n, hex.EncodeToString(h.Sum(nil)), err
}

func matches(file string, kit catalog.Kit) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	n, sum, err := hashCopy(io.Discard, f)
	if err != nil {
		return err
	}
	if n != kit.Size || sum != kit.SHA256 {
		return errors.New("cached kit does not match the catalog")
	}
	return nil
}

func unpack(archive, dest string, maxBytes int64) error {
	f, err := os.Open(archive)
	if err != nil {
		return newError(Fault, "cannot open %s: %v", archive, err)
	}
	defer f.Close()
	zr, err := zstd.NewReader(f, zstd.WithDecoderConcurrency(1))
	if err != nil {
		return newError(Integrity, "the kit is not a zstd file: %v", err)
	}
	defer zr.Close()

	tr := tar.NewReader(zr)
	seen := map[string]bool{}
	var total int64
	for count := 0; ; count++ {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return newError(Integrity, "the kit archive is damaged: %v", err)
		}
		if count >= maxEntries {
			return newError(Integrity, "the kit has too many entries")
		}
		rel, err := safeName(hdr.Name)
		if err != nil {
			return err
		}
		key := strings.ToLower(rel)
		if seen[key] {
			return newError(Integrity, "the kit lists %s twice (paths are compared ignoring case)", rel)
		}
		seen[key] = true
		full := filepath.Join(dest, filepath.FromSlash(rel))
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(full, 0o755); err != nil {
				return newError(Integrity, "the kit has a path that clashes with another: %s", hdr.Name)
			}
		case tar.TypeReg:
			if hdr.Size < 0 || hdr.Size > maxBytes-total {
				return newError(Integrity, "the kit unpacked size passes the %d bytes the catalog allows", maxBytes)
			}
			total += hdr.Size
			if err := writeFile(full, tr, hdr); err != nil {
				return err
			}
		default:
			return newError(Integrity, "the kit has %s, which is not a plain file or folder (%s); refused", rel, typeName(hdr.Typeflag))
		}
	}
}

func typeName(flag byte) string {
	switch flag {
	case tar.TypeSymlink:
		return "a symlink"
	case tar.TypeLink:
		return "a hard link"
	case tar.TypeChar:
		return "a character device"
	case tar.TypeBlock:
		return "a block device"
	case tar.TypeFifo:
		return "a FIFO"
	}
	return fmt.Sprintf("entry type %d", flag)
}

func safeName(name string) (string, error) {
	bad := name == "" || strings.HasPrefix(name, "/") || strings.ContainsAny(name, "\\\x00") ||
		(len(name) > 1 && name[1] == ':')
	if !bad {
		for _, part := range strings.Split(strings.TrimSuffix(name, "/"), "/") {
			if part == ".." || part == "" || part == "." {
				bad = true
				break
			}
		}
	}
	if bad {
		return "", newError(Integrity, "the kit has an unsafe path %q; refused", name)
	}
	return path.Clean(name), nil
}

func writeFile(full string, r io.Reader, hdr *tar.Header) error {
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return newError(Integrity, "the kit has a path that clashes with another: %s", hdr.Name)
	}
	mode := os.FileMode(0o644)
	if hdr.Mode&0o111 != 0 {
		mode = 0o755
	}
	out, err := os.OpenFile(full, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return newError(Integrity, "the kit has a path that clashes with another: %s", hdr.Name)
	}
	if _, err := io.CopyN(out, r, hdr.Size); err != nil {
		out.Close()
		return newError(Integrity, "the kit archive is damaged: %v", err)
	}
	if err := out.Close(); err != nil {
		return newError(Fault, "cannot write %s: %v", full, err)
	}
	return os.Chmod(full, mode)
}

func ownerOf(rel string) string {
	switch {
	case path.Base(rel) == "NOTES.md",
		strings.HasPrefix(rel, "challenge/starter/"),
		strings.HasPrefix(rel, "challenge/briefs/"),
		strings.HasPrefix(rel, "challenge/migrations/") && rel != "challenge/migrations/001_schema.sql":
		return ownerYours
	}
	return ownerManaged
}

type manifestFile struct {
	Path   string `json:"path"`
	Sha256 string `json:"sha256"`
	Owner  string `json:"owner"`
}

func apply(o Options, kit catalog.Kit, folder, staging, target string) (Result, error) {
	res := Result{Folder: folder, KitSHA256: kit.SHA256, ChallengeVersion: o.Entry.ChallengeVersion}
	prefix := path.Join("quests", folder)
	var managed []manifestFile
	err := filepath.WalkDir(staging, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(staging, p)
		rel = filepath.ToSlash(rel)
		f := File{Path: path.Join(prefix, rel), Owner: ownerOf(rel)}
		if f.Owner == ownerManaged {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(data)
			f.SHA256 = hex.EncodeToString(sum[:])
			managed = append(managed, manifestFile{Path: f.Path, Sha256: f.SHA256, Owner: ownerManaged})
		}
		res.Files = append(res.Files, f)
		return nil
	})
	if err != nil {
		return Result{}, newError(Fault, "cannot read the unpacked kit: %v", err)
	}
	sort.Slice(res.Files, func(i, j int) bool { return res.Files[i].Path < res.Files[j].Path })

	manifest, err := mergedManifest(o.RepoDir, managed)
	if err != nil {
		return Result{}, err
	}
	state, err := mergedState(o.RepoDir, o.Entry.Slug, kit.SHA256, o.Entry.ChallengeVersion)
	if err != nil {
		return Result{}, err
	}

	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return Result{}, newError(Fault, "cannot make %s: %v", filepath.Dir(target), err)
	}
	if err := os.Rename(staging, target); err != nil {
		return Result{}, newError(Fault, "cannot move the kit into %s: %v", target, err)
	}
	manifestPath := filepath.Join(o.RepoDir, ".rq", "manifest.json")
	oldManifest, manifestErr := os.ReadFile(manifestPath)
	rollback := func(err error) (Result, error) {
		os.RemoveAll(target)
		if manifestErr == nil {
			writeAtomic(manifestPath, oldManifest)
		} else {
			os.Remove(manifestPath)
		}
		return Result{}, err
	}
	if err := writeAtomic(manifestPath, manifest); err != nil {
		return rollback(newError(Fault, "cannot write .rq/manifest.json: %v", err))
	}
	if err := writeAtomic(filepath.Join(o.RepoDir, ".rq", "state.json"), state); err != nil {
		return rollback(newError(Fault, "cannot write .rq/state.json: %v", err))
	}
	return res, nil
}

func readJSON(file string, v any) error {
	data, err := os.ReadFile(file)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, v); err != nil {
			return newError(Player, "%s is not valid JSON: %v", file, err)
		}
	case !os.IsNotExist(err):
		return newError(Fault, "cannot read %s: %v", file, err)
	}
	return nil
}

func mergedManifest(repo string, add []manifestFile) ([]byte, error) {
	file := filepath.Join(repo, ".rq", "manifest.json")
	m := struct {
		Schema int            `json:"schema"`
		Files  []manifestFile `json:"files"`
	}{Schema: 1}
	if err := readJSON(file, &m); err != nil {
		return nil, err
	}
	replaced := map[string]bool{}
	for _, f := range add {
		replaced[f.Path] = true
	}
	files := make([]manifestFile, 0, len(m.Files)+len(add))
	for _, f := range m.Files {
		if !replaced[f.Path] {
			files = append(files, f)
		}
	}
	files = append(files, add...)
	sort.Slice(files, func(i, j int) bool { return files[i].Path < files[j].Path })
	m.Files = files
	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return nil, newError(Fault, "%v", err)
	}
	return append(out, '\n'), nil
}

func mergedState(repo, slug, sha, version string) ([]byte, error) {
	file := filepath.Join(repo, ".rq", "state.json")
	state := map[string]any{}
	if err := readJSON(file, &state); err != nil {
		return nil, err
	}
	quests, _ := state["quests"].(map[string]any)
	if quests == nil {
		quests = map[string]any{}
	}
	entry, _ := quests[slug].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
	}
	entry["kit_sha256"] = sha
	entry["challenge_version"] = version
	quests[slug] = entry
	state["quests"] = quests
	state["active_quest"] = slug
	out, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		return nil, newError(Fault, "%v", err)
	}
	return append(out, '\n'), nil
}

func writeAtomic(file string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(file), ".write-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}
