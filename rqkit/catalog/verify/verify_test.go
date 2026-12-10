package verify_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/RubensCordeiro/rq/rqkit/catalog/verify"
)

const signed = "../../testdata/catalog/signed"

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(signed, name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func keyIDFromPubComment(t *testing.T, name string) string {
	t.Helper()
	first, _, _ := strings.Cut(string(read(t, name)), "\n")
	id, ok := strings.CutPrefix(first, "untrusted comment: minisign public key ")
	if !ok {
		t.Fatalf("%s: unexpected first line %q", name, first)
	}
	return id
}

func keys(t *testing.T, names ...string) verify.Keys {
	t.Helper()
	var pubs [][]byte
	for _, n := range names {
		pubs = append(pubs, read(t, n))
	}
	k, err := verify.ParseKeys(pubs...)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestSignedSampleIsAcceptedAndReportsKeyIDAndSequence(t *testing.T) {
	got, err := verify.Verify(read(t, "catalog.json"), read(t, "catalog.json.minisig"), keys(t, "test.pub"))
	if err != nil {
		t.Fatal(err)
	}
	if want := keyIDFromPubComment(t, "test.pub"); got.KeyID.String() != want {
		t.Errorf("key id %s, want %s as minisign prints it", got.KeyID, want)
	}
	if got.Sequence != 7 || got.Catalog.Sequence != 7 {
		t.Errorf("sequence %d, catalog sequence %d, want 7", got.Sequence, got.Catalog.Sequence)
	}
	if len(got.Catalog.Entries) != 1 || got.Catalog.Entries[0].Slug != "fixture/hello-counter" {
		t.Errorf("unexpected catalog %+v", got.Catalog)
	}
}

func TestSamples(t *testing.T) {
	want := map[string]error{
		"flipped-byte.json":       verify.ErrSignature,
		"old-signature.json":      verify.ErrSignature,
		"other-key.json":          verify.ErrUnknownKey,
		"wrong-comment.json":      verify.ErrTrustedComment,
		"comment-not-number.json": verify.ErrTrustedComment,
		"sequence-mismatch.json":  verify.ErrTrustedComment,
		"schema-invalid.json":     verify.ErrCatalog,
	}
	files, err := filepath.Glob(filepath.Join(signed, "bad", "*.json"))
	if err != nil || len(files) != len(want) {
		t.Fatalf("want %d files in bad/, got %d (%v)", len(want), len(files), err)
	}
	k := keys(t, "test.pub")
	for _, f := range files {
		name := filepath.Base(f)
		got, err := verify.Verify(read(t, "bad/"+name), read(t, "bad/"+name+".minisig"), k)
		if got != nil {
			t.Errorf("%s: returned a catalog with error %v", name, err)
		}
		var verr *verify.Error
		if !errors.Is(err, want[name]) || !errors.As(err, &verr) {
			t.Errorf("%s: got %v, want %v", name, err, want[name])
			continue
		}
		t.Logf("%s: refused: %s", name, verr.Name())
	}
}

func TestOneOrTwoKeysAreAcceptedNoneOrThreeAreRefused(t *testing.T) {
	test, other := read(t, "test.pub"), read(t, "other.pub")
	for _, ok := range [][][]byte{{test}, {test, other}} {
		if _, err := verify.ParseKeys(ok...); err != nil {
			t.Errorf("%d keys: %v", len(ok), err)
		}
	}
	for _, bad := range [][][]byte{nil, {test, other, test}} {
		if _, err := verify.ParseKeys(bad...); err == nil {
			t.Errorf("%d keys: want an error", len(bad))
		}
	}
}

func TestTheSameKeyTwiceIsRefused(t *testing.T) {
	test := read(t, "test.pub")
	if _, err := verify.ParseKeys(test, test); err == nil {
		t.Fatal("want an error")
	}
}

func TestAKeyThatIsNotMinisignIsRefused(t *testing.T) {
	if _, err := verify.ParseKeys([]byte("untrusted comment: x\nnot base64\n")); err == nil {
		t.Fatal("want an error")
	}
}

func TestWithTwoKeysTheSignatureIsCheckedWithTheKeyItNames(t *testing.T) {
	got, err := verify.Verify(read(t, "bad/other-key.json"), read(t, "bad/other-key.json.minisig"), keys(t, "test.pub", "other.pub"))
	if err != nil {
		t.Fatal(err)
	}
	if want := keyIDFromPubComment(t, "other.pub"); got.KeyID.String() != want {
		t.Errorf("key id %s, want %s", got.KeyID, want)
	}
}

func TestAGarbledSignatureFileIsRefusedWithTheSignatureError(t *testing.T) {
	got, err := verify.Verify(read(t, "catalog.json"), []byte("not a minisig"), keys(t, "test.pub"))
	if got != nil || !errors.Is(err, verify.ErrSignature) {
		t.Fatalf("got %v, %v; want the signature error", got, err)
	}
}

func TestAnEditedTrustedCommentIsRefusedWithTheSignatureError(t *testing.T) {
	body := strings.Replace(string(read(t, "catalog.json")), `"sequence": 7`, `"sequence": 8`, 1)
	sig := strings.Replace(string(read(t, "catalog.json.minisig")), "sequence=7", "sequence=8", 1)
	got, err := verify.Verify([]byte(body), []byte(sig), keys(t, "test.pub"))
	if got != nil || !errors.Is(err, verify.ErrSignature) {
		t.Fatalf("got %v, %v; want the signature error", got, err)
	}
	got, err = verify.Verify(read(t, "catalog.json"), []byte(sig), keys(t, "test.pub"))
	if got != nil || !errors.Is(err, verify.ErrSignature) {
		t.Fatalf("same body: got %v, %v; want the signature error", got, err)
	}
}

func TestAnSLHDSAKeyIsRefused(t *testing.T) {
	if _, err := verify.ParseKeys(read(t, "slh-dsa.pub")); err == nil {
		t.Fatal("want an error: only Ed25519 keys are allowed")
	}
	if _, err := verify.ParseKeys(read(t, "test.pub"), read(t, "slh-dsa.pub")); err == nil {
		t.Fatal("want an error when one of two keys is SLH-DSA")
	}
}
