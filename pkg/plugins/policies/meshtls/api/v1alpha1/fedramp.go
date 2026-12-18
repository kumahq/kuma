package v1alpha1

import (
	"fmt"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
	"github.com/kumahq/kuma/v3/pkg/core/validators"
	"github.com/kumahq/kuma/v3/pkg/util/pointer"
)

// ValidateFedRAMPCiphers rejects a policy that names a TLS 1.2 cipher suite
// outside the approved list, or a version range below TLS 1.2 where those
// suites do not exist. A control plane in the strict FedRAMP mode calls it on
// create and update, so no policy in that environment can select a suite or a
// version the environment's list excludes.
func (t *MeshTLS) ValidateFedRAMPCiphers(approved []common_tls.TlsCipher) validators.ValidationError {
	verr := validators.ValidationError{}
	allowed := make(map[common_tls.TlsCipher]struct{}, len(approved))
	for _, cipher := range approved {
		allowed[cipher] = struct{}{}
	}
	for _, rule := range pointer.Deref(t.Rules) {
		if version := belowBaselineVersion(pointer.Deref(rule.Default.TlsVersion)); version != nil {
			verr.AddViolation("tlsVersion", fmt.Sprintf(
				"%q is below TLS 1.2, the FedRAMP cipher suites start at TLS 1.2", *version))
		}
		for _, cipher := range pointer.Deref(rule.Default.TlsCiphers) {
			if _, ok := allowed[cipher]; !ok {
				verr.AddViolation("tlsCiphers", fmt.Sprintf(
					"%q is not in general.fedrampCipherSuites, approved suites are %v", cipher, approved))
			}
		}
	}
	return verr
}

// belowBaselineVersion returns the version a rule's floor ends up at when it is
// below TLS 1.2, including a max-only rule, whose floor follows its maximum.
func belowBaselineVersion(version common_tls.Version) *common_tls.TlsVersion {
	belowBaseline := func(v *common_tls.TlsVersion) bool {
		return v != nil && *v != common_tls.TLSVersionAuto &&
			common_tls.TlsVersionOrder[*v] < common_tls.TlsVersionOrder[common_tls.TLSVersion12]
	}
	if belowBaseline(version.Min) {
		return version.Min
	}
	if belowBaseline(version.Max) {
		return version.Max
	}
	return nil
}
