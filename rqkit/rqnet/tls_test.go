package rqnet_test

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"testing"
	"testing/fstest"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/results"
	"github.com/RubensCordeiro/rq/rqkit/rqnet"
)

type authority struct {
	cert *x509.Certificate
	key  *ecdsa.PrivateKey
	pem  []byte
}

func newAuthority(t *testing.T) authority {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "test authority"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return authority{cert, key, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})}
}

type leaf struct {
	names    []string
	notAfter time.Duration
}

func (a authority) issue(t *testing.T, l leaf) tls.Certificate {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if l.notAfter == 0 {
		l.notAfter = time.Hour
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: "leaf"},
		NotBefore:    time.Now().Add(-2 * time.Hour),
		NotAfter:     time.Now().Add(l.notAfter),
		DNSNames:     l.names,
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, a.cert, &key.PublicKey, a.key)
	if err != nil {
		t.Fatal(err)
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}

func repoWith(t *testing.T, name string, content []byte) map[string]string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, name), content, 0o644); err != nil {
		t.Fatal(err)
	}
	return map[string]string{"RQ_REPO": dir}
}

func serveTLS(t *testing.T, cfg *tls.Config, handle func(c net.Conn)) string {
	t.Helper()
	l, err := tls.Listen("tcp", "127.0.0.1:0", cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = l.Close() })
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer func() { _ = c.Close() }()
				if tc, ok := c.(*tls.Conn); ok && tc.Handshake() != nil {
					return
				}
				handle(c)
			}()
		}
	}()
	return l.Addr().String()
}

func echoLine(c net.Conn) {
	line, _ := bufio.NewReader(c).ReadString('\n')
	_, _ = c.Write([]byte(line))
}

func TestATLSServerTrustedByTheTrustFileCompletesTheHandshakeAndEchoesALine(t *testing.T) {
	ca := newAuthority(t)
	addr := serveTLS(t, &tls.Config{Certificates: []tls.Certificate{ca.issue(t, leaf{names: []string{"app.test"}})}}, echoLine)
	var got []byte
	code, req := runCheckEnv(t, repoWith(t, "ca.pem", ca.pem), "net", 2*time.Second, func(t *rqkit.T) {
		c := rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"})
		c.Write([]byte("hello\n"))
		got = c.ReadUntil([]byte("\n"), time.Second)
	})
	if code != 0 || req.Status != results.Pass || string(got) != "hello\n" {
		t.Fatalf("exit %d requirement %+v got %q", code, req, got)
	}
}

func trustedServer(t *testing.T, ca authority, l leaf, mod func(*tls.Config)) (addr string, env map[string]string) {
	t.Helper()
	cfg := &tls.Config{Certificates: []tls.Certificate{ca.issue(t, l)}}
	if mod != nil {
		mod(cfg)
	}
	return serveTLS(t, cfg, echoLine), repoWith(t, "ca.pem", ca.pem)
}

func dialFails(t *testing.T, env map[string]string, addr string, cfg *rqnet.TLS) results.PartRequirement {
	t.Helper()
	code, req := runCheckEnv(t, env, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, cfg)
	})
	if code != 1 {
		t.Fatalf("exit %d requirement %+v", code, req)
	}
	return req
}

func TestAServerSignedByAnotherAuthorityFailsWithTLSUntrusted(t *testing.T) {
	addr, _ := trustedServer(t, newAuthority(t), leaf{names: []string{"app.test"}}, nil)
	env := repoWith(t, "ca.pem", newAuthority(t).pem)
	req := dialFails(t, env, addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"})
	if req.Code != "rq.net.tls_untrusted" {
		t.Fatalf("requirement %+v", req)
	}
}

func TestWithoutATrustFileEveryServerFailsWithTLSUntrusted(t *testing.T) {
	addr, _ := trustedServer(t, newAuthority(t), leaf{names: []string{"app.test"}}, nil)
	req := dialFails(t, nil, addr, &rqnet.TLS{ServerName: "app.test"})
	if req.Code != "rq.net.tls_untrusted" {
		t.Fatalf("requirement %+v", req)
	}
}

func TestACertificateForAnotherNameFailsWithTLSNameAndTheWantedName(t *testing.T) {
	addr, env := trustedServer(t, newAuthority(t), leaf{names: []string{"app.test"}}, nil)
	req := dialFails(t, env, addr, &rqnet.TLS{ServerName: "other.test", TrustFile: "ca.pem"})
	if req.Code != "rq.net.tls_name" || req.Params["want"] != "other.test" {
		t.Fatalf("requirement %+v", req)
	}
	if req.Message != "the server's certificate is not valid for other.test" {
		t.Fatalf("message %q", req.Message)
	}
}

func TestTheServerNameDefaultsToTheHostOfTheAddress(t *testing.T) {
	addr, env := trustedServer(t, newAuthority(t), leaf{names: []string{"app.test"}}, nil)
	code, req := runCheckEnv(t, env, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, &rqnet.TLS{TrustFile: "ca.pem"})
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, req)
	}
}

func TestAnExpiredCertificateFailsWithTLSExpired(t *testing.T) {
	ca := newAuthority(t)
	addr := serveTLS(t, &tls.Config{Certificates: []tls.Certificate{ca.issue(t, leaf{names: []string{"app.test"}, notAfter: -time.Hour})}}, echoLine)
	req := dialFails(t, repoWith(t, "ca.pem", ca.pem), addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"})
	if req.Code != "rq.net.tls_expired" {
		t.Fatalf("requirement %+v", req)
	}
}

func TestAServerThatOnlySpeaksTLS12FailsAMinVersionOf13WithTLSVersion(t *testing.T) {
	ca := newAuthority(t)
	addr, env := trustedServer(t, ca, leaf{names: []string{"app.test"}}, func(c *tls.Config) { c.MaxVersion = tls.VersionTLS12 })
	req := dialFails(t, env, addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem", MinVersion: "1.3"})
	if req.Code != "rq.net.tls_version" || req.Params["got"] != "older than 1.3" || req.Params["want"] != "1.3 or newer" {
		t.Fatalf("requirement %+v", req)
	}
}

func TestAServerThatOnlySpeaksTLS13FailsAMaxVersionOf12WithTLSVersion(t *testing.T) {
	ca := newAuthority(t)
	addr, env := trustedServer(t, ca, leaf{names: []string{"app.test"}}, func(c *tls.Config) { c.MinVersion = tls.VersionTLS13 })
	req := dialFails(t, env, addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem", MaxVersion: "1.2"})
	if req.Code != "rq.net.tls_version" || req.Params["got"] != "newer than 1.2" || req.Params["want"] != "1.2 or older" {
		t.Fatalf("requirement %+v", req)
	}
}

func TestAnUnknownVersionWordEndsTheRunWithATesterPanic(t *testing.T) {
	addr, env := trustedServer(t, newAuthority(t), leaf{names: []string{"app.test"}}, nil)
	for _, cfg := range []*rqnet.TLS{
		{TrustFile: "ca.pem", MinVersion: "2.0"},
		{TrustFile: "ca.pem", MaxVersion: "TLS1.2"},
		{TrustFile: "ca.pem", MinVersion: "1.3", MaxVersion: "1.2"},
	} {
		code, got := runCheckEnv(t, env, "net", 2*time.Second, func(t *rqkit.T) {
			rqnet.Dial(t, "tcp", addr, cfg)
		})
		if code != 2 || got.Code != "rq.error.tester_panic" {
			t.Fatalf("%+v: exit %d requirement %+v", cfg, code, got)
		}
	}
}

func TestATrustFileThatCannotBeUsedEndsTheRunWithATesterPanic(t *testing.T) {
	addr, env := trustedServer(t, newAuthority(t), leaf{names: []string{"app.test"}}, nil)
	bad := repoWith(t, "ca.pem", []byte("not pem"))
	for name, c := range map[string]struct {
		env  map[string]string
		file string
	}{
		"missing":      {env, "nope.pem"},
		"not pem":      {bad, "ca.pem"},
		"outside repo": {env, "../ca.pem"},
		"absolute":     {env, "/etc/hosts"},
		"no repo":      {nil, "ca.pem"},
	} {
		code, got := runCheckEnv(t, c.env, "net", 2*time.Second, func(t *rqkit.T) {
			rqnet.Dial(t, "tcp", addr, &rqnet.TLS{TrustFile: c.file})
		})
		if code != 2 || got.Code != "rq.error.tester_panic" {
			t.Fatalf("%s: exit %d requirement %+v", name, code, got)
		}
	}
}

func TestTLSVersionReports13ForA13ServerAndPeerNamesListTheLeafNames(t *testing.T) {
	ca := newAuthority(t)
	addr, env := trustedServer(t, ca, leaf{names: []string{"app.test", "www.app.test"}}, func(c *tls.Config) { c.MinVersion = tls.VersionTLS13 })
	var version string
	var names []string
	code, req := runCheckEnv(t, env, "net", 2*time.Second, func(t *rqkit.T) {
		c := rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"})
		version, names = c.TLSVersion(), c.PeerNames()
	})
	if code != 0 || version != "1.3" {
		t.Fatalf("exit %d requirement %+v version %q", code, req, version)
	}
	want := []string{"app.test", "www.app.test", "127.0.0.1"}
	if len(names) != len(want) || names[0] != want[0] || names[1] != want[1] || names[2] != want[2] {
		t.Fatalf("names %v", names)
	}
}

func TestTLSVersionReports12ForA12Server(t *testing.T) {
	ca := newAuthority(t)
	addr, env := trustedServer(t, ca, leaf{names: []string{"app.test"}}, func(c *tls.Config) { c.MaxVersion = tls.VersionTLS12 })
	var version string
	code, req := runCheckEnv(t, env, "net", 2*time.Second, func(t *rqkit.T) {
		version = rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"}).TLSVersion()
	})
	if code != 0 || version != "1.2" {
		t.Fatalf("exit %d requirement %+v version %q", code, req, version)
	}
}

func TestAPlainConnHasNoTLSVersionAndNoPeerNames(t *testing.T) {
	addr := serve(t, func(c net.Conn) {})
	var version string
	var names []string
	code, req := runCheck(t, "net", time.Second, func(t *rqkit.T) {
		c := rqnet.Dial(t, "tcp", addr, nil)
		version, names = c.TLSVersion(), c.PeerNames()
	})
	if code != 0 || version != "" || len(names) != 0 {
		t.Fatalf("exit %d requirement %+v version %q names %v", code, req, version, names)
	}
}

func TestAHandshakeThatNeverFinishesFailsWithTimeout(t *testing.T) {
	wait := holdOpen(t)
	addr := serve(t, func(c net.Conn) { wait() })
	env := repoWith(t, "ca.pem", newAuthority(t).pem)
	code, got := runCheckEnv(t, env, "net", 300*time.Millisecond, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"})
	})
	if code != 1 || got.Code != "rq.timeout" || got.Params["limit"] != float64(300) {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestAServerThatClosesDuringTheHandshakeFailsWithReset(t *testing.T) {
	addr := serve(t, func(c net.Conn) {})
	env := repoWith(t, "ca.pem", newAuthority(t).pem)
	req := dialFails(t, env, addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"})
	if req.Code != "rq.net.reset" {
		t.Fatalf("requirement %+v", req)
	}
}

func TestTLSOverUDPEndsTheRunWithATesterPanic(t *testing.T) {
	code, got := runCheck(t, "net", time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "udp", "127.0.0.1:9", &rqnet.TLS{})
	})
	if code != 2 || got.Code != "rq.error.tester_panic" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestWithoutAMinVersionATLS11ServerFailsAndWithOneItPasses(t *testing.T) {
	ca := newAuthority(t)
	addr, env := trustedServer(t, ca, leaf{names: []string{"app.test"}}, func(c *tls.Config) {
		c.MinVersion, c.MaxVersion = tls.VersionTLS10, tls.VersionTLS11
	})
	req := dialFails(t, env, addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"})
	if req.Code != "rq.net.tls_version" {
		t.Fatalf("requirement %+v", req)
	}
	var version string
	code, req := runCheckEnv(t, env, "net", 2*time.Second, func(t *rqkit.T) {
		version = rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem", MinVersion: "1.0"}).TLSVersion()
	})
	if code != 0 || version != "1.1" {
		t.Fatalf("exit %d requirement %+v version %q", code, req, version)
	}
}

func TestATrustFileThatIsASymlinkOutOfTheRepoEndsTheRunWithATesterPanic(t *testing.T) {
	ca := newAuthority(t)
	addr, _ := trustedServer(t, ca, leaf{names: []string{"app.test"}}, nil)
	outside := repoWith(t, "ca.pem", ca.pem)["RQ_REPO"]
	repo := t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "ca.pem"), filepath.Join(repo, "link.pem")); err != nil {
		t.Fatal(err)
	}
	code, got := runCheckEnv(t, map[string]string{"RQ_REPO": repo}, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "link.pem"})
	})
	if code != 2 || got.Code != "rq.error.tester_panic" {
		t.Fatalf("exit %d requirement %+v", code, got)
	}
}

func TestTheTestersOwnFilesAloneSupplyTheTrustFile(t *testing.T) {
	ca := newAuthority(t)
	addr, _ := trustedServer(t, ca, leaf{names: []string{"app.test"}}, nil)
	files := fstest.MapFS{"ca.pem": {Data: ca.pem}}
	code, req := runCheckFiles(t, files, nil, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"})
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, req)
	}
}

func TestTheTestersFileWinsOverTheSameNameInTheRepo(t *testing.T) {
	ca := newAuthority(t)
	addr, _ := trustedServer(t, ca, leaf{names: []string{"app.test"}}, nil)
	planted := repoWith(t, "ca.pem", newAuthority(t).pem)
	files := fstest.MapFS{"ca.pem": {Data: ca.pem}}
	code, req := runCheckFiles(t, files, planted, "net", 2*time.Second, func(t *rqkit.T) {
		rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: "app.test", TrustFile: "ca.pem"})
	})
	if code != 0 {
		t.Fatalf("exit %d requirement %+v", code, req)
	}
}

func TestATrustFileInNeitherPlaceEndsTheRunWithATesterPanic(t *testing.T) {
	files := fstest.MapFS{"other.pem": {Data: newAuthority(t).pem}}
	addr := serve(t, func(c net.Conn) {})
	for _, name := range []string{"ca.pem", "../ca.pem", "/ca.pem"} {
		code, got := runCheckFiles(t, files, repoWith(t, "x", nil), "net", 2*time.Second, func(t *rqkit.T) {
			rqnet.Dial(t, "tcp", addr, &rqnet.TLS{TrustFile: name})
		})
		if code != 2 || got.Code != "rq.error.tester_panic" {
			t.Fatalf("%s: exit %d requirement %+v", name, code, got)
		}
	}
}
