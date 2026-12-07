package retry

import (
	"time"

	"github.com/sethvargo/go-retry"
)

// WithMaxDuration replaces the helper removed in go-retry v0.7. Unlike
// context.WithTimeout, it does not cancel an attempt in progress, and retry.Do
// returns the last error without a context error joined to it. The clock
// starts here, so build a new backoff for each retry.Do call.
func WithMaxDuration(timeout time.Duration, next retry.Backoff) retry.Backoff {
	deadline := time.Now().Add(timeout)
	return func(attempt uint64) (time.Duration, bool) {
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return 0, true
		}
		val, stop := next(attempt)
		if stop {
			return 0, true
		}
		return min(val, remaining), false
	}
}
