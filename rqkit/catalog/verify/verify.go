package verify

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/jedisct1/go-minisign"

	"github.com/RubensCordeiro/rq/rqkit/catalog"
	"github.com/RubensCordeiro/rq/rqkit/schemas"
)

type KeyID [8]byte

// minisign prints the key id as a little-endian number, so the bytes appear reversed.
func (id KeyID) String() string {
	var b strings.Builder
	for i := len(id) - 1; i >= 0; i-- {
		fmt.Fprintf(&b, "%02X", id[i])
	}
	return b.String()
}

type Keys struct {
	list []minisign.PublicKey
}

const maxKeys = 2

func ParseKeys(pubs ...[]byte) (Keys, error) {
	if len(pubs) == 0 || len(pubs) > maxKeys {
		return Keys{}, fmt.Errorf("want 1 to %d catalog keys, got %d", maxKeys, len(pubs))
	}
	var k Keys
	for _, p := range pubs {
		pk, err := minisign.DecodePublicKey(string(p))
		if err != nil {
			return Keys{}, err
		}
		if pk.SignatureAlgorithm != [2]byte{'E', 'd'} {
			return Keys{}, fmt.Errorf("catalog key %s is not an Ed25519 key", KeyID(pk.KeyId))
		}
		if _, dup := k.find(pk.KeyId); dup {
			return Keys{}, fmt.Errorf("catalog key %s is listed twice", KeyID(pk.KeyId))
		}
		k.list = append(k.list, pk)
	}
	return k, nil
}

func (k Keys) find(id [8]byte) (minisign.PublicKey, bool) {
	for _, pk := range k.list {
		if pk.KeyId == id {
			return pk, true
		}
	}
	return minisign.PublicKey{}, false
}

type Verified struct {
	KeyID    KeyID
	Sequence int
	Catalog  catalog.Catalog
}

var trustedComment = regexp.MustCompile(`^roadmap-quest catalog sequence=([1-9][0-9]{0,17})$`)

func Verify(catalogBytes, minisigBytes []byte, keys Keys) (*Verified, error) {
	sig, err := minisign.DecodeSignature(string(minisigBytes))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSignature, err)
	}
	pk, ok := keys.find(sig.KeyId)
	if !ok {
		return nil, fmt.Errorf("%w: key id %s", ErrUnknownKey, KeyID(sig.KeyId))
	}
	if valid, err := pk.Verify(catalogBytes, sig); !valid || err != nil {
		return nil, fmt.Errorf("%w: %v", ErrSignature, err)
	}
	comment := strings.TrimPrefix(sig.TrustedComment, "trusted comment: ")
	m := trustedComment.FindStringSubmatch(comment)
	if m == nil {
		return nil, fmt.Errorf("%w: %q", ErrTrustedComment, comment)
	}
	n, err := strconv.Atoi(m[1])
	if err != nil {
		return nil, fmt.Errorf("%w: %q", ErrTrustedComment, comment)
	}
	if err := schemas.Check(schemas.Catalog, catalogBytes); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCatalog, err)
	}
	var c catalog.Catalog
	if err := json.Unmarshal(catalogBytes, &c); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrCatalog, err)
	}
	if c.Sequence != n {
		return nil, fmt.Errorf("%w: comment says sequence %d, catalog says %d", ErrTrustedComment, n, c.Sequence)
	}
	return &Verified{KeyID: KeyID(sig.KeyId), Sequence: n, Catalog: c}, nil
}
