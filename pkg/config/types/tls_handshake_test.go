package types_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"net"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"

	config_types "github.com/kumahq/kuma/v3/pkg/config/types"
)

var _ = Describe("FedRAMP servers against the upgrade paths", func() {
	// The rows mirror the upgrade table in the pull request, for the Go
	// servers: the profile ships a TLS 1.2 floor with the FedRAMP suites, so
	// what decides a handshake is the suite intersection at TLS 1.2, and the
	// list is not consulted at TLS 1.3.

	client := func(configure func(*tls.Config)) *tls.Config {
		cfg := &tls.Config{InsecureSkipVerify: true}
		if configure != nil {
			configure(cfg)
		}
		return cfg
	}
	server := func(configure func(*tls.Config)) *tls.Config {
		cfg := &tls.Config{Certificates: []tls.Certificate{selfSigned()}}
		if configure != nil {
			configure(cfg)
		}
		return cfg
	}
	fedramp := func(cfg *tls.Config) {
		ciphers, err := config_types.TLSCiphers(config_types.FedRAMPCiphers)
		Expect(err).ToNot(HaveOccurred())
		cfg.CipherSuites = ciphers
	}
	defaultServer := func(cfg *tls.Config) {
		cfg.MinVersion = tls.VersionTLS12
		fedramp(cfg)
	}

	DescribeTable("a FedRAMP server",
		func(serverConf, clientConf *tls.Config, wantVersion uint16, wantErr bool) {
			state, err := handshake(serverConf, clientConf)
			if wantErr {
				Expect(err).To(HaveOccurred())
				return
			}
			Expect(err).ToNot(HaveOccurred())
			Expect(state.Version).To(Equal(wantVersion))
			if wantVersion == tls.VersionTLS12 {
				Expect(config_types.FedRAMPCiphers).To(ContainElement(tls.CipherSuiteName(state.CipherSuite)),
					"TLS 1.2 has to land on one of the FedRAMP suites")
			}
		},
		Entry("a client on Go defaults negotiates TLS 1.3",
			server(defaultServer), client(nil), uint16(tls.VersionTLS13), false),
		Entry("a client that offers the FedRAMP suites negotiates TLS 1.3",
			server(defaultServer), client(fedramp), uint16(tls.VersionTLS13), false),
		Entry("a client capped at TLS 1.2 with Go defaults lands on a FedRAMP suite",
			server(defaultServer), client(func(c *tls.Config) { c.MaxVersion = tls.VersionTLS12 }), uint16(tls.VersionTLS12), false),
		Entry("a ChaCha20-Poly1305 only client is refused",
			server(defaultServer), client(func(c *tls.Config) {
				c.MaxVersion = tls.VersionTLS12
				c.CipherSuites = []uint16{tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256, tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256}
			}), uint16(0), true),
		Entry("a TLS 1.3 client connects and negotiates TLS 1.3",
			server(defaultServer), client(func(c *tls.Config) { c.MinVersion = tls.VersionTLS13 }), uint16(tls.VersionTLS13), false),
		Entry("a TLS 1.2-capped client against a TLS 1.3-only server is refused",
			server(func(c *tls.Config) {
				c.MinVersion = tls.VersionTLS13
				fedramp(c)
			}), client(func(c *tls.Config) { c.MaxVersion = tls.VersionTLS12 }), uint16(0), true),
		Entry("a client offering only the ECDSA CBC suite is refused",
			server(defaultServer), client(func(c *tls.Config) {
				c.MaxVersion = tls.VersionTLS12
				c.CipherSuites = []uint16{tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA}
			}), uint16(0), true),
	)
})

func handshake(serverConf, clientConf *tls.Config) (tls.ConnectionState, error) {
	serverConn, clientConn := net.Pipe()
	defer func() { _ = serverConn.Close() }()
	defer func() { _ = clientConn.Close() }()

	serverErr := make(chan error, 1)
	go func() {
		serverErr <- tls.Server(serverConn, serverConf).HandshakeContext(context.Background())
	}()
	client := tls.Client(clientConn, clientConf)
	err := client.HandshakeContext(context.Background())
	if err != nil {
		return tls.ConnectionState{}, errors.Join(err, <-serverErr)
	}
	if sErr := <-serverErr; sErr != nil {
		return tls.ConnectionState{}, sErr
	}
	return client.ConnectionState(), nil
}

func selfSigned() tls.Certificate {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	Expect(err).ToNot(HaveOccurred())
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "kuma-cp"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     []string{"kuma-cp"},
		IsCA:         true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	Expect(err).ToNot(HaveOccurred())
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key}
}
