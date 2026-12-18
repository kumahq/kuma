package k8s_test

import (
	"testing"

	"github.com/kumahq/kuma/v3/pkg/test"
)

func TestK8sBootstrap(t *testing.T) {
	test.RunSpecs(t, "K8s Bootstrap Suite")
}
