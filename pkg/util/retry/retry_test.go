package retry_test

import (
	"context"
	"errors"
	"time"

	. "github.com/onsi/ginkgo/v2"
	. "github.com/onsi/gomega"
	"github.com/sethvargo/go-retry"

	util_retry "github.com/kumahq/kuma/v3/pkg/util/retry"
)

var _ = Describe("WithMaxDuration", func() {
	It("should return next wait before timeout", func() {
		backoff := util_retry.WithMaxDuration(time.Minute, retry.NewConstant(time.Second))

		next, stop := backoff(0)

		Expect(stop).To(BeFalse())
		Expect(next).To(Equal(time.Second))
	})

	It("should cap wait to the time left", func() {
		backoff := util_retry.WithMaxDuration(time.Second, retry.NewConstant(time.Hour))

		next, stop := backoff(0)

		Expect(stop).To(BeFalse())
		Expect(next).To(BeNumerically("<=", time.Second))
	})

	It("should stop once timeout passed", func() {
		backoff := util_retry.WithMaxDuration(time.Millisecond, retry.NewConstant(time.Second))
		time.Sleep(2 * time.Millisecond)

		_, stop := backoff(0)

		Expect(stop).To(BeTrue())
	})

	It("should stop when next stops", func() {
		backoff := util_retry.WithMaxDuration(time.Minute, retry.WithMaxRetries(0, retry.NewConstant(time.Second)))

		_, stop := backoff(0)

		Expect(stop).To(BeTrue())
	})

	It("should return last error without context error once timeout passed", func() {
		lastErr := errors.New("still failing")
		backoff := util_retry.WithMaxDuration(50*time.Millisecond, retry.NewConstant(10*time.Millisecond))

		err := retry.Do(context.Background(), backoff, func(ctx context.Context) error {
			return retry.RetryableError(lastErr)
		})

		Expect(err).To(MatchError(lastErr.Error()))
	})
})
