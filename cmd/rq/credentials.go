package main

import (
	"encoding/json"
	"errors"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

const credentialsFile = "credentials.json"

type credential struct {
	Token   string `json:"token"`
	Label   string `json:"label"`
	SavedAt string `json:"saved_at"`
}

func originOf(server *url.URL) string {
	return strings.ToLower(server.Scheme) + "://" + strings.ToLower(server.Host)
}

func readCredentials(dir string) (map[string]credential, error) {
	path := filepath.Join(dir, credentialsFile)
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]credential{}, nil
	}
	if err != nil {
		return nil, playerError("cannot read %s: %v", path, err)
	}
	creds := map[string]credential{}
	if err := json.Unmarshal(data, &creds); err != nil {
		return nil, playerError("%s is not valid JSON: %v", path, err)
	}
	return creds, nil
}

func writeCredentials(dir string, creds map[string]credential) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(creds, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, credentialsFile+".tmp*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, credentialsFile))
}
