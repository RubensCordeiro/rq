package routerbackend

import (
	"errors"
	"fmt"
)

type EngineResult struct {
	Engine string
	Nft    bool
	Legacy bool
}

func Pick(results []EngineResult) (string, error) {
	if len(results) == 0 {
		return "", errors.New("no engine results to pick from")
	}
	nftEverywhere := true
	for _, r := range results {
		if !r.Nft && !r.Legacy {
			return "", fmt.Errorf("neither iptables backend passes on %s", r.Engine)
		}
		nftEverywhere = nftEverywhere && r.Nft
	}
	if nftEverywhere {
		return "nft", nil
	}
	return "legacy", nil
}
