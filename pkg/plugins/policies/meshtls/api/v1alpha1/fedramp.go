package v1alpha1

import (
	"fmt"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
	"github.com/kumahq/kuma/v3/pkg/core/validators"
	"github.com/kumahq/kuma/v3/pkg/util/pointer"
)

// ValidateFedRAMPCiphers rejects a policy that names a TLS 1.2 cipher suite
// outside the FedRAMP list, or a version range below TLS 1.2 where the baseline
// suites do not exist. A control plane in the strict FedRAMP mode calls it on
// create and update, so no policy in that environment can select a suite or a
// version the baseline excludes.
func (t *MeshTLS) ValidateFedRAMPCiphers() validators.ValidationError {
	verr := validators.ValidationError{}
	allowed := make(map[common_tls.TlsCipher]struct{}, len(common_tls.FedRAMPCiphers))
	for _, cipher := range common_tls.FedRAMPCiphers {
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
					"%q is not a FedRAMP cipher suite, allowed suites are %v", cipher, common_tls.FedRAMPCiphers))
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
