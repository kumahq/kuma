package types

import (
	"crypto/tls"
	"fmt"
	"sort"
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

// ValidateTLSVersionRange rejects a minimum above the maximum. crypto/tls
// accepts such a tls.Config and then fails every handshake, which on a server
// the API server dials is a failure with no signal at startup.
func ValidateTLSVersionRange(minVersion, maxVersion string) error {
	minID, minErr := TLSVersion(minVersion)
	maxID, maxErr := TLSVersion(maxVersion)
	if minErr != nil || maxErr != nil || minID == 0 || maxID == 0 {
		// each value on its own is reported by its own check
		return nil
	}
	if minID > maxID {
		return fmt.Errorf("minimum version %s is above maximum version %s", minVersion, maxVersion)
	}
	return nil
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
// crypto/tls names the Go servers expect; tls_test.go pins the four suites.
var FedRAMPCiphers = []string{
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256),
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256),
	tls.CipherSuiteName(tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384),
	tls.CipherSuiteName(tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384),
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
