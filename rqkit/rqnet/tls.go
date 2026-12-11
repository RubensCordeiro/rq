package rqnet

import (
	"bufio"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/RubensCordeiro/rq/rqkit"
	"github.com/RubensCordeiro/rq/rqkit/internal/core"
)

const maxTrustFile = 1 << 20

var versions = map[string]uint16{
	"1.0": tls.VersionTLS10,
	"1.1": tls.VersionTLS11,
	"1.2": tls.VersionTLS12,
	"1.3": tls.VersionTLS13,
}

func versionName(v uint16) string {
	for name, n := range versions {
		if n == v {
			return name
		}
	}
	return "unknown"
}

func (c *Conn) handshake(cfg *TLS) {
	conf := tlsConfig(c.t, c.addr, cfg)
	tc := tls.Client(c.c, conf)
	if err := tc.HandshakeContext(c.t.Context()); err != nil {
		c.failHandshake(err, conf.ServerName, cfg)
	}
	c.c = tc
	c.r = bufio.NewReader(tc)
	c.tlsConn = tc
}

func tlsConfig(t *rqkit.T, addr string, cfg *TLS) *tls.Config {
	name := cfg.ServerName
	if name == "" {
		name, _, _ = net.SplitHostPort(addr)
	}
	conf := &tls.Config{ServerName: name, RootCAs: x509.NewCertPool()}
	if cfg.MinVersion != "" {
		conf.MinVersion = parseVersion(t, "MinVersion", cfg.MinVersion)
	}
	conf.MaxVersion = tls.VersionTLS13
	if cfg.MaxVersion != "" {
		conf.MaxVersion = parseVersion(t, "MaxVersion", cfg.MaxVersion)
	}
	if conf.MinVersion == 0 && conf.MaxVersion < tls.VersionTLS12 {
		misuse(t, "MaxVersion %q is older than 1.2, the default minimum: set MinVersion too", cfg.MaxVersion)
	}
	if conf.MinVersion > conf.MaxVersion {
		misuse(t, "MinVersion %q is newer than MaxVersion %q", cfg.MinVersion, cfg.MaxVersion)
	}
	if cfg.TrustFile != "" {
		if !conf.RootCAs.AppendCertsFromPEM(readTrustFile(t, cfg.TrustFile)) {
			misuse(t, "TrustFile %q holds no PEM certificate", cfg.TrustFile)
		}
	}
	return conf
}

func parseVersion(t *rqkit.T, field, word string) uint16 {
	v, ok := versions[word]
	if !ok {
		misuse(t, "%s %q is not one of \"1.0\", \"1.1\", \"1.2\", \"1.3\"", field, word)
	}
	return v
}

func readTrustFile(t *rqkit.T, path string) []byte {
	if files := core.Files(t); files != nil && fs.ValidPath(path) {
		if f, err := files.Open(path); err == nil {
			defer func() { _ = f.Close() }()
			b, err := io.ReadAll(io.LimitReader(f, maxTrustFile))
			if err != nil {
				misuse(t, "cannot read TrustFile %q: %v", path, err)
			}
			return b
		}
	}
	dir := core.Env(t, "RQ_REPO")
	if dir == "" {
		misuse(t, "RQ_REPO is not set, so TrustFile %q cannot be found", path)
	}
	if !filepath.IsLocal(path) {
		misuse(t, "TrustFile %q must stay inside the repo", path)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		misuse(t, "cannot open the repo: %v", err)
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open(path)
	if err != nil {
		misuse(t, "cannot read TrustFile %q: %v", path, err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxTrustFile))
	if err != nil {
		misuse(t, "cannot read TrustFile %q: %v", path, err)
	}
	return b
}

func (c *Conn) failHandshake(err error, name string, cfg *TLS) {
	if c.t.Context().Err() != nil || errors.Is(err, context.DeadlineExceeded) {
		core.FailTimeout(c.t)
	}
	var invalid x509.CertificateInvalidError
	var host x509.HostnameError
	var unknown x509.UnknownAuthorityError
	switch {
	case errors.As(err, &host):
		c.t.Fail(rqkit.MsgNetTLSName, rqkit.P{"want": name})
	case errors.As(err, &invalid) && invalid.Reason == x509.Expired:
		c.t.Fail(rqkit.MsgNetTLSExpired, nil)
	case errors.As(err, &invalid), errors.As(err, &unknown):
		c.t.Fail(rqkit.MsgNetTLSUntrusted, nil)
	case isVersionError(err):
		c.t.Fail(rqkit.MsgNetTLSVersion, rqkit.P{"got": gotVersion(err, cfg), "want": wantRange(cfg)})
	}
	c.t.Fail(rqkit.MsgNetReset, rqkit.P{"addr": c.addr})
}

func isVersionError(err error) bool {
	var alert tls.AlertError
	if errors.As(err, &alert) && alert == 70 {
		return true
	}
	return strings.Contains(err.Error(), "protocol version")
}

var selectedVersion = regexp.MustCompile(`server selected unsupported protocol version ([0-9a-f]+)`)

// Go names the server's version only when the server picks one below MinVersion. A protocol_version alert, the usual case, says nothing about it.
func gotVersion(err error, cfg *TLS) string {
	if m := selectedVersion.FindStringSubmatch(err.Error()); m != nil {
		if v, perr := strconv.ParseUint(m[1], 16, 16); perr == nil {
			return versionName(uint16(v))
		}
	}
	switch {
	case cfg.MinVersion != "" && cfg.MaxVersion == "":
		return "older than " + cfg.MinVersion
	case cfg.MaxVersion != "" && cfg.MinVersion == "":
		return "newer than " + cfg.MaxVersion
	}
	return "outside that range"
}

func wantRange(cfg *TLS) string {
	switch {
	case cfg.MinVersion != "" && cfg.MaxVersion != "":
		return cfg.MinVersion + " to " + cfg.MaxVersion
	case cfg.MinVersion != "":
		return cfg.MinVersion + " or newer"
	default:
		return cfg.MaxVersion + " or older"
	}
}

func (c *Conn) TLSVersion() string {
	if c.tlsConn == nil {
		return ""
	}
	return versionName(c.tlsConn.ConnectionState().Version)
}

func (c *Conn) PeerNames() []string {
	if c.tlsConn == nil {
		return []string{}
	}
	certs := c.tlsConn.ConnectionState().PeerCertificates
	if len(certs) == 0 {
		return []string{}
	}
	names := append([]string{}, certs[0].DNSNames...)
	for _, ip := range certs[0].IPAddresses {
		names = append(names, ip.String())
	}
	return names
}
