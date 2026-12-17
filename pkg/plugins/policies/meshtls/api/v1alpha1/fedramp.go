package v1alpha1

import (
	"github.com/pkg/errors"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
	"github.com/kumahq/kuma/v3/pkg/util/pointer"
)

// ValidateFedRAMPCiphers rejects a policy that names a TLS 1.2 cipher suite
// outside the FedRAMP list. A control plane in the strict FedRAMP mode calls
// it on create and update, so no policy in that environment can select a suite
// the baseline excludes.
func (t *MeshTLS) ValidateFedRAMPCiphers() error {
	allowed := make(map[common_tls.TlsCipher]struct{}, len(common_tls.FedRAMPCiphers))
	for _, cipher := range common_tls.FedRAMPCiphers {
		allowed[cipher] = struct{}{}
	}
	for _, rule := range pointer.Deref(t.Rules) {
		for _, cipher := range pointer.Deref(rule.Default.TlsCiphers) {
			if _, ok := allowed[cipher]; !ok {
				return errors.Errorf("tlsCiphers: %q is not a FedRAMP cipher suite, allowed suites are %v",
					cipher, common_tls.FedRAMPCiphers)
			}
		}
	}
	return nil
}
