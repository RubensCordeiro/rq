package rqfacts

import (
	"encoding/json"
	"maps"
)

type History struct {
	Images []ImageHistory `json:"images"`
}

type ImageHistory struct {
	Name       string  `json:"name"`
	TotalBytes int64   `json:"total_bytes"`
	Layers     []Layer `json:"layers"`
}

type Layer struct {
	CreatedBy string `json:"created_by"`
	SizeBytes int64  `json:"size_bytes"`
	Empty     bool   `json:"empty"`
}

type ComposeConfig struct {
	Services map[string]ComposeService  `json:"services,omitempty"`
	Rest     map[string]json.RawMessage `json:"-"`
}

type ComposeService struct {
	Image       string                     `json:"image,omitempty"`
	Environment map[string]*string         `json:"environment,omitempty"`
	Ports       []ComposePort              `json:"ports,omitempty"`
	Volumes     []ComposeVolume            `json:"volumes,omitempty"`
	Networks    map[string]json.RawMessage `json:"networks,omitempty"`
	Rest        map[string]json.RawMessage `json:"-"`
}

type ComposePort struct {
	Mode      string `json:"mode,omitempty"`
	HostIP    string `json:"host_ip,omitempty"`
	Target    int    `json:"target"`
	Published string `json:"published,omitempty"`
	Protocol  string `json:"protocol,omitempty"`
}

type ComposeVolume struct {
	Type     string `json:"type"`
	Source   string `json:"source,omitempty"`
	Target   string `json:"target"`
	ReadOnly bool   `json:"read_only,omitempty"`
}

type plainComposeConfig ComposeConfig

type plainComposeService ComposeService

func (c *ComposeConfig) UnmarshalJSON(b []byte) error {
	rest, err := splitRest(b, (*plainComposeConfig)(c), "services")
	c.Rest = rest
	return err
}

func (c ComposeConfig) MarshalJSON() ([]byte, error) {
	return joinRest(plainComposeConfig(c), c.Rest)
}

func (s *ComposeService) UnmarshalJSON(b []byte) error {
	rest, err := splitRest(b, (*plainComposeService)(s), "image", "environment", "ports", "volumes", "networks")
	s.Rest = rest
	return err
}

func (s ComposeService) MarshalJSON() ([]byte, error) {
	return joinRest(plainComposeService(s), s.Rest)
}

func splitRest(b []byte, typed any, known ...string) (map[string]json.RawMessage, error) {
	if err := json.Unmarshal(b, typed); err != nil {
		return nil, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(b, &all); err != nil {
		return nil, err
	}
	for _, k := range known {
		delete(all, k)
	}
	if len(all) == 0 {
		return nil, nil
	}
	return all, nil
}

func joinRest(typed any, rest map[string]json.RawMessage) ([]byte, error) {
	raw, err := json.Marshal(typed)
	if err != nil {
		return nil, err
	}
	var all map[string]json.RawMessage
	if err := json.Unmarshal(raw, &all); err != nil {
		return nil, err
	}
	maps.Copy(all, rest)
	return json.Marshal(all)
}
