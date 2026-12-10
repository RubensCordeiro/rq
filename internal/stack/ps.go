package stack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

func parsePs(out []byte) ([]Container, error) {
	list, err := parseList[Container](out)
	if err != nil {
		return nil, fmt.Errorf("cannot read docker compose ps output: %w", err)
	}
	return list, nil
}

// Compose prints one array or one object per line, depending on its version.
func parseList[T any](out []byte) ([]T, error) {
	out = bytes.TrimSpace(out)
	if len(out) == 0 {
		return nil, nil
	}
	if out[0] == '[' {
		var list []T
		err := json.Unmarshal(out, &list)
		return list, err
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var list []T
	for {
		var item T
		if err := dec.Decode(&item); err == io.EOF {
			return list, nil
		} else if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
}
