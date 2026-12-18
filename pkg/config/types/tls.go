package types

import (
	"crypto/tls"
	"fmt"
	"sort"

	"github.com/pkg/errors"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
)

func TLSVersion(minVersion string) (uint16, error) {
	if minVersion == "" {
		return 0, nil
	}
	v, ok := versions[minVersion]
	if !ok {
		return 0, fmt.Errorf("unsupported tls version: %s supported versions:%v", minVersion, versionNames)
	}
	return v, nil
}

func TLSCiphers(ciphers []string) ([]uint16, error) {
	if len(ciphers) == 0 {
		return nil, nil
	}
	var res []uint16
	for _, cipher := range ciphers {
		v, ok := secureCiphers[cipher]
		if !ok {
			v, ok = insecureCiphers[cipher]
			if !ok {
				return nil, fmt.Errorf("unsupported tls cipher: %s supported ciphers insecure:%v, secure:%v", cipher, insecureCiphersNames, secureCiphersNames)
			}
		}
		res = append(res, v)
	}
	return res, nil
}

var versions = map[string]uint16{
	"TLSv1_2": tls.VersionTLS12,
	"TLSv1_3": tls.VersionTLS13,
}

// DefaultApprovedCiphers are the four TLS 1.2 suites the FedRAMP cryptography
// baseline approves: ECDHE key exchange with AES-GCM, no ChaCha20-Poly1305 and
// no TLS_RSA_* suites. They are the default of general.tlsApprovedCipherSuites, and
// an operator adds a suite there rather than editing this list.
var DefaultApprovedCiphers = []string{
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256),
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256),
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384),
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384),
}

// envoyCipherNames maps the crypto/tls name of a suite to the OpenSSL name
// Envoy selects it by. Every TLS 1.2 suite crypto/tls offers a secure entry
// for is here; the TLS 1.3 suites are not, because neither Envoy nor Go can
// select them.
var envoyCipherNames = map[string]common_tls.TlsCipher{
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256):       common_tls.EcdheEcdsaAes128GcmSha256,
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256):         common_tls.EcdheRsaAes128GcmSha256,
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384):       common_tls.EcdheEcdsaAes256GcmSha384,
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384):         common_tls.EcdheRsaAes256GcmSha384,
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256):   common_tls.EcdheRsaChacha20Poly1305,
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256): common_tls.EcdheEcdsaChacha20Poly1305,
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA):          common_tls.TlsCipher("ECDHE-ECDSA-AES128-SHA"),
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA):          common_tls.TlsCipher("ECDHE-ECDSA-AES256-SHA"),
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA):            common_tls.TlsCipher("ECDHE-RSA-AES128-SHA"),
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA):            common_tls.TlsCipher("ECDHE-RSA-AES256-SHA"),
}

// ToEnvoyCiphers resolves the crypto/tls names of the approved suites to the
// names Envoy selects them by, so a suite an operator adds to
// general.tlsApprovedCipherSuites reaches the data plane without a code change.
func ToEnvoyCiphers(ciphers []string) ([]common_tls.TlsCipher, error) {
	envoyCiphers := make([]common_tls.TlsCipher, 0, len(ciphers))
	for _, cipher := range ciphers {
		envoyCipher, ok := envoyCipherNames[cipher]
		if !ok {
			return nil, errors.Errorf("%q is not a TLS 1.2 cipher suite Envoy can select, supported suites are %v",
				cipher, EnvoyCipherNames())
		}
		envoyCiphers = append(envoyCiphers, envoyCipher)
	}
	return envoyCiphers, nil
}

// tls13CipherNames are the TLS 1.3 suites. crypto/tls ignores them in
// tls.Config.CipherSuites, so they select nothing.
var tls13CipherNames = map[string]struct{}{
	tls.CipherSuiteName(tls.TLS_AES_128_GCM_SHA256):       {},
	tls.CipherSuiteName(tls.TLS_AES_256_GCM_SHA384):       {},
	tls.CipherSuiteName(tls.TLS_CHACHA20_POLY1305_SHA256): {},
}

// ValidateCiphers rejects a list that names a suite Envoy cannot select.
func ValidateCiphers(ciphers []string) error {
	_, err := ToEnvoyCiphers(ciphers)
	return err
}

// EnvoyCipherNames returns the crypto/tls names that resolve to an Envoy suite,
// sorted.
func EnvoyCipherNames() []string {
	names := make([]string, 0, len(envoyCipherNames))
	for name := range envoyCipherNames {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

// ValidateAgainstApproved rejects a list that names a TLS 1.2 suite outside the
// approved one. A TLS 1.3 name selects nothing, in Envoy and in Go, so it is
// left alone rather than rejected.
func ValidateAgainstApproved(ciphers, approved []string) error {
	allowed := make(map[string]struct{}, len(approved))
	for _, cipher := range approved {
		allowed[cipher] = struct{}{}
	}
	for _, cipher := range ciphers {
		if _, isTLS13 := tls13CipherNames[cipher]; isTLS13 {
			continue
		}
		if _, ok := allowed[cipher]; !ok {
			return errors.Errorf("%q is not in general.tlsApprovedCipherSuites, approved suites are %v", cipher, approved)
		}
	}
	return nil
}

var (
	versionNames         []string
	secureCiphers        map[string]uint16
	secureCiphersNames   []string
	insecureCiphers      map[string]uint16
	insecureCiphersNames []string
)

func init() {
	secureCiphers = map[string]uint16{}
	for _, v := range tls.CipherSuites() {
		secureCiphers[v.Name] = v.ID
		secureCiphersNames = append(secureCiphersNames, v.Name)
	}
	insecureCiphers = map[string]uint16{}
	for _, v := range tls.InsecureCipherSuites() {
		insecureCiphers[v.Name] = v.ID
		insecureCiphersNames = append(insecureCiphersNames, v.Name)
	}
	for k := range versions {
		versionNames = append(versionNames, k)
	}
	sort.Strings(versionNames)
}
