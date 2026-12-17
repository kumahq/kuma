package v1alpha1

import (
	"github.com/pkg/errors"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
	"github.com/kumahq/kuma/v3/pkg/util/pointer"
)

// ValidateFedRAMPCiphers rejects a policy that names a TLS 1.2 cipher suite
// outside the FedRAMP list, or a version range below TLS 1.2 where the baseline
// suites do not exist. A control plane in the strict FedRAMP mode calls it on
// create and update, so no policy in that environment can select a suite or a
// version the baseline excludes.
func (t *MeshTLS) ValidateFedRAMPCiphers() error {
	allowed := make(map[common_tls.TlsCipher]struct{}, len(common_tls.FedRAMPCiphers))
	for _, cipher := range common_tls.FedRAMPCiphers {
		allowed[cipher] = struct{}{}
	}
	for _, rule := range pointer.Deref(t.Rules) {
		if err := validateFedRAMPVersion(pointer.Deref(rule.Default.TlsVersion)); err != nil {
			return err
		}
		for _, cipher := range pointer.Deref(rule.Default.TlsCiphers) {
			if _, ok := allowed[cipher]; !ok {
				return errors.Errorf("tlsCiphers: %q is not a FedRAMP cipher suite, allowed suites are %v",
					cipher, common_tls.FedRAMPCiphers)
			}
		}
	}
	return nil
}

// validateFedRAMPVersion rejects a range whose floor ends up below TLS 1.2,
// including a max-only policy, whose floor follows its maximum.
func validateFedRAMPVersion(version common_tls.Version) error {
	belowBaseline := func(v *common_tls.TlsVersion) bool {
		return v != nil && *v != common_tls.TLSVersionAuto &&
			common_tls.TlsVersionOrder[*v] < common_tls.TlsVersionOrder[common_tls.TLSVersion12]
	}
	minVersion := version.Min
	if !belowBaseline(minVersion) {
		minVersion = nil
	}
	if minVersion == nil && belowBaseline(version.Max) {
		minVersion = version.Max
	}
	if minVersion != nil {
		return errors.Errorf("tlsVersion: %q is below TLS 1.2, the FedRAMP cipher suites start at TLS 1.2", *minVersion)
	}
	return nil
}
