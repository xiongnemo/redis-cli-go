package cli

import (
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/xiongnemo/redis-cli-go/internal/hiredis"
)

func setKeepAlive(ctx *hiredis.Context, interval int) {
	if tc, ok := ctx.Conn().(*net.TCPConn); ok {
		intvl := interval / 3
		if intvl == 0 {
			intvl = 1
		}
		tc.SetKeepAliveConfig(net.KeepAliveConfig{
			Enable:   true,
			Idle:     time.Duration(interval) * time.Second,
			Interval: time.Duration(intvl) * time.Second,
			Count:    3,
		})
	}
}

// openSSL cipher names Go knows, for --tls-ciphers.
var opensslCiphers = map[string]uint16{
	"ECDHE-ECDSA-AES128-GCM-SHA256": tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256,
	"ECDHE-RSA-AES128-GCM-SHA256":   tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256,
	"ECDHE-ECDSA-AES256-GCM-SHA384": tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384,
	"ECDHE-RSA-AES256-GCM-SHA384":   tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384,
	"ECDHE-ECDSA-CHACHA20-POLY1305": tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256,
	"ECDHE-RSA-CHACHA20-POLY1305":   tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256,
	"ECDHE-ECDSA-AES128-SHA":        tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA,
	"ECDHE-RSA-AES128-SHA":          tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA,
	"ECDHE-ECDSA-AES256-SHA":        tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA,
	"ECDHE-RSA-AES256-SHA":          tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA,
	"AES128-GCM-SHA256":             tls.TLS_RSA_WITH_AES_128_GCM_SHA256,
	"AES256-GCM-SHA384":             tls.TLS_RSA_WITH_AES_256_GCM_SHA384,
	"AES128-SHA":                    tls.TLS_RSA_WITH_AES_128_CBC_SHA,
	"AES256-SHA":                    tls.TLS_RSA_WITH_AES_256_CBC_SHA,
}

var hashName = regexp.MustCompile(`^[0-9a-f]{8}\.[0-9]+$`)

var tls13Suites = map[string]bool{
	"TLS_AES_128_GCM_SHA256":       true,
	"TLS_AES_256_GCM_SHA384":       true,
	"TLS_CHACHA20_POLY1305_SHA256": true,
}

var tlsGroups = map[string]tls.CurveID{
	"X25519":         tls.X25519,
	"x25519":         tls.X25519,
	"P-256":          tls.CurveP256,
	"prime256v1":     tls.CurveP256,
	"secp256r1":      tls.CurveP256,
	"P-384":          tls.CurveP384,
	"secp384r1":      tls.CurveP384,
	"P-521":          tls.CurveP521,
	"secp521r1":      tls.CurveP521,
	"X25519MLKEM768": tls.X25519MLKEM768,
}

// tlsConfig is the SSL_CTX cliSecureConnection builds; the error is the
// message it would print.
func (c *CLI) tlsConfig() (*tls.Config, string) {
	s := c.cfg.ssl
	cfg := &tls.Config{MinVersion: tls.VersionTLS10}
	if s.cacert != "" || s.cacertdir != "" {
		pool := x509.NewCertPool()
		ok := false
		if s.cacert != "" {
			if pem, err := os.ReadFile(s.cacert); err == nil && pool.AppendCertsFromPEM(pem) {
				ok = true
			}
		}
		if s.cacertdir != "" {
			if entries, err := os.ReadDir(s.cacertdir); err == nil {
				ok = ok || s.cacert == ""
				for _, e := range entries {
					// OpenSSL's CApath finds a CA by the hash of its name, in
					// files c_rehash names <hash>.<n>; others it never reads.
					if !hashName.MatchString(e.Name()) {
						continue
					}
					if pem, err := os.ReadFile(filepath.Join(s.cacertdir, e.Name())); err == nil {
						pool.AppendCertsFromPEM(pem)
					}
				}
			}
		}
		if !ok {
			return nil, "Invalid CA Certificate File/Directory"
		}
		cfg.RootCAs = pool
	} else {
		pool, err := x509.SystemCertPool()
		if err != nil {
			return nil, "Failed to use default CA paths"
		}
		cfg.RootCAs = pool
	}
	if s.cert != "" {
		certPEM, err := os.ReadFile(s.cert)
		if err != nil {
			return nil, "Invalid client certificate"
		}
		keyFile := s.key
		if keyFile == "" {
			keyFile = s.cert
		}
		keyPEM, err := os.ReadFile(keyFile)
		if err != nil {
			return nil, "Invalid private key"
		}
		pair, err := tls.X509KeyPair(certPEM, keyPEM)
		if err != nil {
			if _, cerr := tls.X509KeyPair(certPEM, certPEM); cerr != nil && !strings.Contains(string(certPEM), "CERTIFICATE") {
				return nil, "Invalid client certificate"
			}
			return nil, "Invalid private key"
		}
		cfg.Certificates = []tls.Certificate{pair}
	} else if s.key != "" {
		if _, err := os.ReadFile(s.key); err != nil {
			return nil, "Invalid private key"
		}
	}
	if s.ciphers != "" {
		var ids []uint16
		for _, name := range strings.FieldsFunc(s.ciphers, func(r rune) bool { return r == ':' || r == ',' || r == ' ' }) {
			if id, ok := opensslCiphers[name]; ok {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			return nil, "Error while configuring ciphers"
		}
		cfg.CipherSuites = ids
	}
	if s.ciphersuites != "" {
		for _, name := range strings.Split(s.ciphersuites, ":") {
			if !tls13Suites[name] {
				return nil, "Error while setting cypher suites"
			}
		}
	}
	if s.groups != "" {
		var curves []tls.CurveID
		for _, name := range strings.Split(s.groups, ":") {
			id, ok := tlsGroups[name]
			if !ok {
				return nil, "Error while configuring TLS groups"
			}
			curves = append(curves, id)
		}
		cfg.CurvePreferences = curves
	}
	return cfg, ""
}

// cliSecureConnection is the TLS handshake on a new connection. It is
// false on failure, with the message to print when the TLS setup itself
// failed (an empty one when the handshake did, which leaves the error in
// the context).
func (c *CLI) cliSecureConnection(ctx *hiredis.Context) (string, bool) {
	host := c.cfg.connInfo.hostip
	if !c.useTCP() {
		host = ""
	}
	return c.cliSecureConnectionTo(ctx, host)
}

// cliSecureConnectionTo is cliSecureConnection for a connection to host.
func (c *CLI) cliSecureConnectionTo(ctx *hiredis.Context, host string) (string, bool) {
	cfg, errText := c.tlsConfig()
	if errText != "" {
		return errText, false
	}
	s := c.cfg.ssl
	cfg.ServerName = s.sni
	identities, expected := []string{}, ""
	switch {
	case s.expectedPeerName != "":
		identities, expected = strings.Fields(s.expectedPeerName), s.expectedPeerName
	case s.sni != "":
		identities, expected = []string{s.sni}, s.sni
	case host != "":
		identities, expected = []string{host}, host
	}
	mismatch := false
	if cfg.ServerName == "" && net.ParseIP(host) == nil {
		cfg.ServerName = host
	}
	roots := cfg.RootCAs
	cfg.InsecureSkipVerify = true
	if !s.skipCertVerify {
		cfg.VerifyConnection = func(cs tls.ConnectionState) error {
			if len(cs.PeerCertificates) == 0 {
				return x509.UnknownAuthorityError{}
			}
			opts := x509.VerifyOptions{Roots: roots, Intermediates: x509.NewCertPool()}
			for _, ic := range cs.PeerCertificates[1:] {
				opts.Intermediates.AddCert(ic)
			}
			leaf := cs.PeerCertificates[0]
			if _, err := leaf.Verify(opts); err != nil {
				return err
			}
			if s.noVerifyHostname || len(identities) == 0 {
				return nil
			}
			// 8.12 checks the name itself once the chain is good, and
			// words its own error (below).
			for _, id := range identities {
				if leaf.VerifyHostname(id) == nil {
					return nil
				}
			}
			mismatch = true
			return nil
		}
	}
	if !ctx.StartTLS(cfg) {
		return "", false
	}
	if mismatch {
		return "hostname mismatch: the server certificate does not carry the expected identity '" + expected +
			"'. Reissue it with that name in its Subject Alternative Name, verify a different name with " +
			"--tls-expected-peer-name, or verify only the CA chain with --no-verify-hostname", false
	}
	return "", true
}
