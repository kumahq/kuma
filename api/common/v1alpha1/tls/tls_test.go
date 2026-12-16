package tls_test

import (
	"testing"

	common_tls "github.com/kumahq/kuma/v3/api/common/v1alpha1/tls"
)

func TestFedRAMPCiphersAreSelectable(t *testing.T) {
	if len(common_tls.FedRAMPCiphers) != 4 {
		t.Fatalf("expected 4 FedRAMP cipher suites, got %d", len(common_tls.FedRAMPCiphers))
	}
	names := common_tls.FedRAMPCipherNames()
	if len(names) != len(common_tls.FedRAMPCiphers) {
		t.Fatalf("expected %d names, got %d", len(common_tls.FedRAMPCiphers), len(names))
	}
	all := map[string]bool{}
	for _, cipher := range common_tls.AllCiphers {
		all[cipher] = true
	}
	for _, name := range names {
		if !all[name] {
			t.Errorf("cipher %q is not part of AllCiphers, a MeshTLS policy could not select it", name)
		}
	}
}
