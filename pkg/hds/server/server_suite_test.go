package server_test

import (
	"testing"

	"github.com/kumahq/kuma/v3/pkg/test"
)

func TestHDSServer(t *testing.T) {
	test.RunSpecs(t, "HDS Server Suite")
}
