package types_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	config_types "github.com/kumahq/kuma/v3/pkg/config/types"
)

func TestFedRAMPCiphers(t *testing.T) {
	require.Len(t, config_types.FedRAMPCiphers, 4)
	for _, cipher := range config_types.FedRAMPCiphers {
		_, err := config_types.TLSCiphers([]string{cipher})
		require.NoError(t, err, cipher)
	}
	assert.NoError(t, config_types.ValidateFedRAMPCiphers(config_types.FedRAMPCiphers))
	assert.NoError(t, config_types.ValidateFedRAMPCiphers([]string{"TLS_AES_256_GCM_SHA384"}))
	assert.Error(t, config_types.ValidateFedRAMPCiphers([]string{"TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256"}))
	assert.Error(t, config_types.ValidateFedRAMPCiphers([]string{"TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA"}))
}
