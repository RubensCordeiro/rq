package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/RubensCordeiro/rq/internal/kits"
	"github.com/RubensCordeiro/rq/rqkit/catalog"
	"go.yaml.in/yaml/v3"
)

var questCommand = command{
	name:      "quest",
	summary:   "get a Quest (rq quest start <quest>)",
	needsRepo: true,
	needsLock: true,
	flags: func(fs *flag.FlagSet, a *Args) {
		fs.StringVar(&a.Lang, "lang", "", "")
	},
	run: runQuest,
}

func runQuest(ctx context.Context, env Env, args Args) (Report, error) {
	if len(args.Pos) == 0 || args.Pos[0] != "start" {
		return Report{}, playerError("usage: rq quest start <quest>")
	}
	if len(args.Pos) != 2 {
		return Report{}, playerError("usage: rq quest start <quest> [--lang <play-language>]")
	}
	return questStart(ctx, env, args.Pos[1], args.Lang)
}

func questStart(ctx context.Context, env Env, name, lang string) (Report, error) {
	if _, err := os.Lstat(filepath.Join(env.RepoDir, "quests", kits.FolderName(name))); err == nil {
		return Report{}, playerError("quests/%s is already started, use rq update", kits.FolderName(name))
	}
	if lang == "" {
		var err error
		if lang, err = playLanguage(env.RepoDir); err != nil {
			return Report{}, err
		}
	}
	cfg, err := readConfig(env.ConfigDir)
	if err != nil {
		return Report{}, err
	}
	catalogURL := displayServer(env.Server) + "/kits/catalog.json"
	if cfg.CatalogURL != "" {
		u, err := parseServer(cfg.CatalogURL)
		if err != nil {
			return Report{}, playerError("catalog_url in %s is not usable: %v", filepath.Join(env.ConfigDir, "config.json"), err)
		}
		catalogURL = displayServer(u)
	}

	reply, err := env.api().FetchCatalog(ctx, catalogURL)
	if err != nil {
		return Report{}, err
	}
	cat := reply.Catalog
	if cat.Schema != 1 {
		return Report{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("the catalog has schema %d, this rq reads schema 1. Update rq.", cat.Schema)}
	}
	if versionBelow(env.Build.Version, cat.RQMinVersion) {
		return Report{}, &ExitError{Code: exitFault, Msg: fmt.Sprintf("the catalog needs rq %s or newer, this is %s. Update rq.", cat.RQMinVersion, env.Build.Version)}
	}
	entry, err := findQuest(cat, name)
	if err != nil {
		return Report{}, err
	}

	res, err := kits.Install(ctx, kits.Options{
		CatalogURL:  catalogURL,
		KitsBaseURL: cat.KitsBaseURL,
		Entry:       entry,
		Lang:        lang,
		CacheDir:    env.CacheDir,
		RepoDir:     env.RepoDir,
	})
	if err != nil {
		return Report{}, kitsError(err)
	}

	var text strings.Builder
	fmt.Fprintf(&text, "Started %s in quests/%s/\n", entry.Slug, res.Folder)
	written := make([]string, 0, len(res.Files))
	for _, f := range res.Files {
		written = append(written, f.Path)
		fmt.Fprintf(&text, "  wrote %s\n", f.Path)
	}
	text.WriteString("\nNext: read quests/" + res.Folder + "/challenge/SPEC.md, then run rq start and rq test.\n")
	return Report{Text: text.String(), Fields: map[string]any{
		"quest":             entry.Slug,
		"kit_sha256":        res.KitSHA256,
		"challenge_version": res.ChallengeVersion,
		"written":           written,
		"replaced":          []string{},
		"kept":              []string{},
	}}, nil
}

func kitsError(err error) error {
	var ke *kits.Error
	if !errors.As(err, &ke) {
		return err
	}
	code := exitFault
	switch ke.Kind {
	case kits.Player:
		code = exitPlayer
	case kits.Offline:
		code = exitOffline
	}
	return &ExitError{Code: code, Msg: ke.Msg, Err: err}
}

func playLanguage(repo string) (string, error) {
	data, err := os.ReadFile(filepath.Join(repo, "rq.yml"))
	if err != nil {
		return "", playerError("cannot read rq.yml: %v", err)
	}
	var cfg practiceConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil || cfg.PlayLanguage == "" {
		return "", playerError("rq.yml has no play_language")
	}
	return cfg.PlayLanguage, nil
}

func findQuest(cat catalog.Catalog, name string) (catalog.Entry, error) {
	var ids []string
	for _, e := range cat.Entries {
		if e.Kind != "quest" {
			continue
		}
		ids = append(ids, e.Slug)
		if e.Slug == name || kits.FolderName(e.Slug) == name {
			return e, nil
		}
	}
	slices.Sort(ids)
	list := "the catalog has no Quests"
	if len(ids) > 0 {
		list = "Quests in the catalog:\n  " + strings.Join(ids, "\n  ")
	}
	return catalog.Entry{}, playerError("no Quest called %q. %s", name, list)
}

func versionBelow(have, need string) bool {
	h, ok := parseVersion(have)
	if !ok {
		return false
	}
	n, ok := parseVersion(need)
	if !ok {
		return false
	}
	return slices.Compare(h, n) < 0
}

func parseVersion(v string) ([]int, bool) {
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	parts := strings.Split(v, ".")
	out := make([]int, 3)
	if v == "" || len(parts) > 3 {
		return nil, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return nil, false
		}
		out[i] = n
	}
	return out, true
}
