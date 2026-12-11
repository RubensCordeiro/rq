package main

import (
	"bufio"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	_ "embed"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/rqnet"
)

//go:embed challenge.yml
var manifest []byte

const (
	serverName = "echo.test"
	defaultOut = "/tmp/rq-n3"
	trustFile  = "ca.pem"
)

var (
	addr = os.Getenv("RQ_NET_ADDR")
	sni  = envOr("RQ_NET_SNI", serverName)
)

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

var (
	msgWrongName = rqkit.Msg("wrong_name", "the certificate does not list the name echo.test")
	msgWrongLine = rqkit.Msg("wrong_line", "the server did not echo the line back")
	msgOldTLS    = rqkit.Msg("old_tls", "the server did not negotiate TLS 1.3")
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "-serve" {
		fmt.Fprintln(os.Stderr, serve())
		os.Exit(1)
	}
	if os.Getenv("RQ_REPO") == "" {
		_ = os.Setenv("RQ_REPO", os.Getenv("RQ_OUT"))
	}
	rqkit.Main(rqkit.Tester{
		Manifest: manifest,
		Messages: []rqkit.Message{msgWrongName, msgWrongLine, msgOldTLS},
		Stages: []rqkit.Stage{{
			ID:    "S1",
			Title: "TLS",
			Requirements: []rqkit.Requirement{
				{ID: "S1.R1", Title: "the certificate is valid for echo.test", Check: func(t *rqkit.T) {
					c := rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: serverName, TrustFile: trustFile})
					t.Check(slices.Contains(c.PeerNames(), serverName), msgWrongName, nil)
				}},
				{ID: "S1.R2", Title: "the server speaks TLS 1.3 under the chosen name", Check: func(t *rqkit.T) {
					c := rqnet.Dial(t, "tcp", addr, &rqnet.TLS{ServerName: sni, MinVersion: "1.2", TrustFile: trustFile})
					t.Check(c.TLSVersion() == "1.3", msgOldTLS, nil)
					c.Write([]byte("hello\n"))
					t.Check(string(c.ReadUntil([]byte("\n"), time.Second)) == "hello\n", msgWrongLine, nil)
				}},
			},
		}},
	})
}

func serve() error {
	out := os.Getenv("RQ_OUT")
	if out == "" {
		out = defaultOut
	}
	caKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	caTpl := &x509.Certificate{
		SerialNumber:          big.NewInt(1),
		Subject:               pkix.Name{CommonName: "tlsecho authority"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(24 * time.Hour),
		IsCA:                  true,
		BasicConstraintsValid: true,
		KeyUsage:              x509.KeyUsageCertSign,
	}
	caDER, err := x509.CreateCertificate(rand.Reader, caTpl, caTpl, &caKey.PublicKey, caKey)
	if err != nil {
		return err
	}
	caCert, err := x509.ParseCertificate(caDER)
	if err != nil {
		return err
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	tpl := &x509.Certificate{
		SerialNumber: big.NewInt(2),
		Subject:      pkix.Name{CommonName: serverName},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(24 * time.Hour),
		DNSNames:     []string{serverName},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, caCert, &key.PublicKey, caKey)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		return err
	}
	caPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER})
	if err := os.WriteFile(filepath.Join(out, trustFile), caPEM, 0o644); err != nil {
		return err
	}
	l, err := tls.Listen("tcp", "127.0.0.1:0", &tls.Config{Certificates: []tls.Certificate{{Certificate: [][]byte{der}, PrivateKey: key}}})
	if err != nil {
		return err
	}
	fmt.Println(l.Addr().(*net.TCPAddr).Port)
	for {
		c, err := l.Accept()
		if err != nil {
			return err
		}
		go func() {
			defer func() { _ = c.Close() }()
			line, _ := bufio.NewReader(c).ReadString('\n')
			_, _ = c.Write([]byte(line))
		}()
	}
}
