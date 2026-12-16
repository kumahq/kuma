package types_test

import (
	"crypto/tls"
	"testing"

	config_types "github.com/kumahq/kuma/v3/pkg/config/types"
)

func TestFedRAMPCiphersResolve(t *testing.T) {
	ids, err := config_types.TLSCiphers(config_types.FedRAMPCiphers)
	if err != nil {
		t.Fatalf("FedRAMPCiphers must be accepted by TLSCiphers: %v", err)
	}
	if len(ids) != 4 {
		t.Fatalf("expected 4 FedRAMP cipher suites, got %d", len(ids))
	}
	want := map[uint16]bool{
		tls.TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256: true,
		tls.TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256:   true,
		tls.TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384: true,
		tls.TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384:   true,
	}
	for _, id := range ids {
		if !want[id] {
			t.Errorf("unexpected cipher %s", tls.CipherSuiteName(id))
		}
	}
}
