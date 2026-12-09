package stack

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
)

func parsePs(out []byte) ([]Container, error) {
	out = bytes.TrimSpace(out)
	if len(out) == 0 {
		return nil, nil
	}
	if out[0] == '[' {
		var list []Container
		if err := json.Unmarshal(out, &list); err != nil {
			return nil, errPs(err)
		}
		return list, nil
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var list []Container
	for {
		var c Container
		if err := dec.Decode(&c); err == io.EOF {
			return list, nil
		} else if err != nil {
			return nil, errPs(err)
		}
		list = append(list, c)
	}
}

func errPs(err error) error {
	return fmt.Errorf("cannot read docker compose ps output: %w", err)
}
