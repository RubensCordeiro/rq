package practice

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	rqmanifest "github.com/RubensCordeiro/rq/rqkit/manifest"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"go.yaml.in/yaml/v3"
)

func FolderName(questID string) string { return strings.ReplaceAll(questID, "/", "-") }

type Quest struct {
	Folder string
	Dir    string
}

func (r Repo) questsDir() string { return filepath.Join(r.Dir, "quests") }

func (r Repo) QuestFolder(questID string) Quest {
	folder := FolderName(questID)
	return Quest{Folder: folder, Dir: filepath.Join(r.questsDir(), folder)}
}

func (r Repo) IsStarted(questID string) bool {
	_, err := os.Lstat(r.QuestFolder(questID).Dir)
	return err == nil
}

func (r Repo) Started() []string {
	entries, _ := os.ReadDir(r.questsDir())
	var out []string
	for _, e := range entries {
		if e.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

func (r Repo) ResolveQuest(explicit, cwd string) (Quest, error) {
	started := r.Started()
	pick := func(name string) (Quest, error) {
		q := r.QuestFolder(name)
		if !slices.Contains(started, q.Folder) {
			return Quest{}, playerError("quest %q is not started. %s", name, startedList(started))
		}
		return q, nil
	}
	if explicit != "" {
		return pick(explicit)
	}
	if rel, err := filepath.Rel(r.questsDir(), cwd); err == nil && rel != "." && !strings.HasPrefix(rel, "..") {
		return pick(strings.SplitN(filepath.ToSlash(rel), "/", 2)[0])
	}
	st, err := r.State()
	if err != nil {
		return Quest{}, err
	}
	if st.ActiveQuest != "" {
		return pick(st.ActiveQuest)
	}
	return Quest{}, playerError("no Quest chosen, use --quest <id>. %s", startedList(started))
}

func startedList(started []string) string {
	if len(started) == 0 {
		return "No Quest is started, run rq quest start <quest>."
	}
	return "Started Quests:\n  " + strings.Join(started, "\n  ")
}

func (q Quest) ComposeFile() string { return filepath.Join(q.Dir, "compose.yml") }

func (q Quest) NetworkName(project, network string) (string, error) {
	data, err := os.ReadFile(q.ComposeFile())
	if err != nil {
		return "", fmt.Errorf("cannot read quests/%s/compose.yml: %v", q.Folder, err)
	}
	var compose struct {
		Networks map[string]*struct {
			Name string `yaml:"name"`
		} `yaml:"networks"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		return "", fmt.Errorf("quests/%s/compose.yml is not valid: %v", q.Folder, err)
	}
	n, ok := compose.Networks[network]
	if !ok {
		return "", fmt.Errorf("quests/%s/compose.yml has no %s network", q.Folder, network)
	}
	if n != nil && n.Name != "" {
		return n.Name, nil
	}
	return project + "_" + network, nil
}

func (q Quest) Images() (map[string]string, error) {
	data, err := os.ReadFile(q.ComposeFile())
	if err != nil {
		return nil, fmt.Errorf("cannot read quests/%s/compose.yml: %v", q.Folder, err)
	}
	var compose struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &compose); err != nil {
		return nil, fmt.Errorf("quests/%s/compose.yml is not valid: %v", q.Folder, err)
	}
	images := map[string]string{}
	for name, s := range compose.Services {
		images[name] = s.Image
	}
	return images, nil
}

func (q Quest) HasChallenge() bool {
	info, err := os.Stat(filepath.Join(q.Dir, "challenge"))
	return err == nil && info.IsDir()
}

func (q Quest) Services() ([]string, error) {
	data, err := os.ReadFile(filepath.Join(q.Dir, "quest.yml"))
	if err != nil {
		return nil, fmt.Errorf("cannot read quests/%s/quest.yml: %v", q.Folder, err)
	}
	var qy struct {
		Services []string `yaml:"services"`
	}
	if err := yaml.Unmarshal(data, &qy); err != nil {
		return nil, fmt.Errorf("quests/%s/quest.yml is not valid: %v", q.Folder, err)
	}
	return qy.Services, nil
}

const PrimaryNetwork = "lab"

type Machine struct {
	Name, IP, Mem string
	Also          map[string]string
	Testable      bool
}

type Address struct{ Network, IP string }

func (m Machine) Addresses() []Address {
	var out []Address
	if m.IP != "" {
		out = append(out, Address{PrimaryNetwork, m.IP})
	}
	for _, name := range slices.Sorted(maps.Keys(m.Also)) {
		out = append(out, Address{name, m.Also[name]})
	}
	return out
}

type LabNetwork struct{ Name, Subnet string }

type lab struct {
	Subnet   string            `yaml:"subnet"`
	Networks map[string]string `yaml:"networks"`
	Machines map[string]struct {
		IP       string            `yaml:"ip"`
		Mem      string            `yaml:"mem"`
		Also     map[string]string `yaml:"also"`
		Testable bool              `yaml:"testable"`
	} `yaml:"machines"`
}

func (q Quest) lab() (lab, error) {
	data, err := os.ReadFile(filepath.Join(q.Dir, "quest.yml"))
	if err != nil {
		return lab{}, fmt.Errorf("cannot read quests/%s/quest.yml: %v", q.Folder, err)
	}
	var qy struct {
		Sandbox struct {
			Kind string `yaml:"kind"`
		} `yaml:"sandbox"`
		Lab lab `yaml:"lab"`
	}
	if err := yaml.Unmarshal(data, &qy); err != nil {
		return lab{}, fmt.Errorf("quests/%s/quest.yml is not valid: %v", q.Folder, err)
	}
	if qy.Sandbox.Kind != "lab" {
		return lab{}, nil
	}
	return qy.Lab, nil
}

func (q Quest) Machines() ([]Machine, error) {
	l, err := q.lab()
	if err != nil {
		return nil, err
	}
	var machines []Machine
	for _, name := range slices.Sorted(maps.Keys(l.Machines)) {
		m := l.Machines[name]
		machines = append(machines, Machine{Name: name, IP: m.IP, Mem: m.Mem, Also: m.Also, Testable: m.Testable})
	}
	return machines, nil
}

func (q Quest) LabNetworks() ([]LabNetwork, error) {
	l, err := q.lab()
	if err != nil || l.Subnet == "" {
		return nil, err
	}
	out := []LabNetwork{{PrimaryNetwork, l.Subnet}}
	for _, name := range slices.Sorted(maps.Keys(l.Networks)) {
		out = append(out, LabNetwork{name, l.Networks[name]})
	}
	return out, nil
}

func (q Quest) IsEngine() (bool, error) {
	data, err := os.ReadFile(filepath.Join(q.Dir, "quest.yml"))
	if err != nil {
		return false, fmt.Errorf("cannot read quests/%s/quest.yml: %v", q.Folder, err)
	}
	var qy struct {
		Sandbox struct {
			Kind string `yaml:"kind"`
		} `yaml:"sandbox"`
	}
	if err := yaml.Unmarshal(data, &qy); err != nil {
		return false, fmt.Errorf("quests/%s/quest.yml is not valid: %v", q.Folder, err)
	}
	return qy.Sandbox.Kind == "engine", nil
}

type Requires struct {
	DockerMemoryGB float64 `yaml:"docker_memory_gb"`
	DiskGB         float64 `yaml:"disk_gb"`
	Cgroup         string  `yaml:"cgroup"`
}

func DefaultRequires() Requires { return Requires{DockerMemoryGB: 4, DiskGB: 15} }

func (q Quest) Requires() (Requires, error) {
	data, err := os.ReadFile(filepath.Join(q.Dir, "quest.yml"))
	if err != nil {
		return Requires{}, fmt.Errorf("cannot read quests/%s/quest.yml: %v", q.Folder, err)
	}
	qy := struct {
		Requires Requires `yaml:"requires"`
	}{DefaultRequires()}
	if err := yaml.Unmarshal(data, &qy); err != nil {
		return Requires{}, fmt.Errorf("quests/%s/quest.yml is not valid: %v", q.Folder, err)
	}
	return qy.Requires, nil
}

func (q Quest) Challenge() (rqmanifest.Manifest, error) {
	data, err := os.ReadFile(filepath.Join(q.Dir, "challenge", "challenge.yml"))
	if err != nil {
		return rqmanifest.Manifest{}, fmt.Errorf("cannot read quests/%s/challenge/challenge.yml: %w", q.Folder, err)
	}
	m, err := rqmanifest.Read(data)
	if err != nil {
		return rqmanifest.Manifest{}, fmt.Errorf("quests/%s/challenge/challenge.yml is not valid: %w", q.Folder, err)
	}
	return m, nil
}

func (q Quest) Messages() (results.Catalog, error) {
	path := filepath.Join(q.Dir, "challenge", "tester", "messages.en.json")
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return results.Catalog{}, nil
	}
	c, err := results.ReadCatalog(path)
	if err != nil {
		return results.Catalog{}, fmt.Errorf("cannot read %s: %w", path, err)
	}
	return c, nil
}

type Hashes struct{ Config, Tree string }

func (q Quest) Hashes() (Hashes, error) {
	var cfg bytes.Buffer
	for _, name := range []string{"compose.yml", "versions.yml"} {
		data, err := os.ReadFile(filepath.Join(q.Dir, name))
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return Hashes{}, fmt.Errorf("cannot read %s: %w", name, err)
		}
		fmt.Fprintf(&cfg, "%s\x00%d\x00", name, len(data))
		cfg.Write(data)
	}
	starter, err := filepath.EvalSymlinks(filepath.Join(q.Dir, "challenge", "starter"))
	if err != nil {
		return Hashes{}, fmt.Errorf("cannot find challenge/starter: %w", err)
	}
	var paths []string
	err = filepath.WalkDir(starter, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			paths = append(paths, p)
		}
		return err
	})
	if err != nil {
		return Hashes{}, fmt.Errorf("cannot read challenge/starter: %w", err)
	}
	slices.Sort(paths)
	var tree bytes.Buffer
	for _, p := range paths {
		data, err := os.ReadFile(p)
		if err != nil {
			return Hashes{}, fmt.Errorf("cannot read %s: %w", p, err)
		}
		rel, err := filepath.Rel(starter, p)
		if err != nil {
			return Hashes{}, err
		}
		fmt.Fprintf(&tree, "%s\x00%x\n", filepath.ToSlash(rel), sha256.Sum256(data))
	}
	cs, ts := sha256.Sum256(cfg.Bytes()), sha256.Sum256(tree.Bytes())
	return Hashes{Config: hex.EncodeToString(cs[:]), Tree: hex.EncodeToString(ts[:])}, nil
}
