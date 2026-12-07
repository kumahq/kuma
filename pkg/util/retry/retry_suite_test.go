package retry_test

import (
	"testing"

	"github.com/kumahq/kuma/v3/pkg/test"
)

func TestRetry(t *testing.T) {
	test.RunSpecs(t, "Retry Suite")
}
