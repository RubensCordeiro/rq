package rqfacts

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
)

func Write(path string, f File) (string, error) {
	f.Schema = schema
	if f.Collectors == nil {
		f.Collectors = map[string]Entry{}
	}
	if f.Probes == nil {
		f.Probes = map[string]Entry{}
	}
	raw, err := json.Marshal(f)
	if err != nil {
		return "", err
	}
	if len(raw) > maxSize {
		return "", fmt.Errorf("facts.json would be %d bytes, the limit is %d", len(raw), maxSize)
	}
	if err := os.WriteFile(path, raw, 0o644); err != nil {
		return "", err
	}
	return hash(raw), nil
}

func hash(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
