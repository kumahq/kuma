package types

import (
	"crypto/tls"
	"fmt"
	"sort"

	"github.com/pkg/errors"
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

// FedRAMPCiphers are the TLS 1.2 cipher suites the FedRAMP cryptography
// baseline allows: ECDHE key exchange with AES-GCM, no ChaCha20-Poly1305 and
// no TLS_RSA_* suites. The list mirrors common_tls.FedRAMPCiphers under the
// crypto/tls names the Go servers expect.
var FedRAMPCiphers = []string{
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256),
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256),
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384),
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384),
}

// tls13Ciphers are the TLS 1.3 suites. crypto/tls ignores them in
// tls.Config.CipherSuites, so they select nothing; they are accepted only
// because a config that names them is valid without the FedRAMP mode.
var tls13Ciphers = []string{
	tls.CipherSuiteName(tls.TLS_AES_128_GCM_SHA256),
	tls.CipherSuiteName(tls.TLS_AES_256_GCM_SHA384),
	tls.CipherSuiteName(tls.TLS_CHACHA20_POLY1305_SHA256),
}

// ValidateFedRAMPCiphers rejects a list that names a TLS 1.2 suite outside the
// FedRAMP one, so a strict control plane cannot be configured to serve a suite
// the FedRAMP baseline excludes.
func ValidateFedRAMPCiphers(ciphers []string) error {
	allowed := make(map[string]struct{}, len(FedRAMPCiphers)+len(tls13Ciphers))
	for _, cipher := range FedRAMPCiphers {
		allowed[cipher] = struct{}{}
	}
	for _, cipher := range tls13Ciphers {
		allowed[cipher] = struct{}{}
	}
	for _, cipher := range ciphers {
		if _, ok := allowed[cipher]; !ok {
			return errors.Errorf("%q is not a FedRAMP cipher suite, allowed suites are %v", cipher, FedRAMPCiphers)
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
