package ghapi

import (
	"errors"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"strconv"
	"time"
)

// RateLimit is what the response headers say about our remaining budget and
// when we may come back.
type RateLimit struct {
	Limit      int           // X-RateLimit-Limit
	Remaining  int           // X-RateLimit-Remaining
	Reset      time.Time     // X-RateLimit-Reset (unix seconds)
	RetryAfter time.Duration // Retry-After (seconds), zero when absent
}

// rateLimitFrom reads the rate-limit headers of a response.
func rateLimitFrom(h http.Header) RateLimit {
	rl := RateLimit{}
	rl.Limit = headerInt(h, "X-RateLimit-Limit")
	rl.Remaining = headerInt(h, "X-RateLimit-Remaining")
	if reset := headerInt(h, "X-RateLimit-Reset"); reset > 0 {
		rl.Reset = time.Unix(int64(reset), 0)
	}
	if ra := headerInt(h, "Retry-After"); ra > 0 {
		rl.RetryAfter = time.Duration(ra) * time.Second
	}
	return rl
}

// headerInt parses an integer header, returning 0 when it is missing or junk.
func headerInt(h http.Header, key string) int {
	v := h.Get(key)
	if v == "" {
		return 0
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return 0
	}
	return n
}

// RateLimitError means GitHub told us to stop: 403 with a depleted budget or
// 429. It carries when we may retry so the poller can sleep instead of
// hammering (section 3).
type RateLimitError struct {
	StatusCode int
	Message    string
	RetryAt    time.Time
	RateLimit  RateLimit
}

func (e *RateLimitError) Error() string {
	until := ""
	if !e.RetryAt.IsZero() {
		until = fmt.Sprintf(", retry at %s", e.RetryAt.Format(time.RFC3339))
	}
	return fmt.Sprintf("GitHub rate limited (HTTP %d): %s%s", e.StatusCode, e.Message, until)
}

// rateLimitError builds a RateLimitError from a go-gh HTTP error response.
func rateLimitError(status int, message string, h http.Header) *RateLimitError {
	rl := rateLimitFrom(h)
	retryAt := time.Time{}
	switch {
	case rl.RetryAfter > 0:
		retryAt = time.Now().Add(rl.RetryAfter)
	case !rl.Reset.IsZero():
		retryAt = rl.Reset
	}
	return &RateLimitError{
		StatusCode: status,
		Message:    message,
		RetryAt:    retryAt,
		RateLimit:  rl,
	}
}

// Backoff returns how long to wait before attempt number `attempt` (0-based)
// is retried, honouring the server's Retry-After and rate-limit reset, and
// otherwise using exponential backoff with jitter capped at about five
// minutes (section 3). It never returns a negative duration.
func Backoff(attempt int, rl RateLimit, now time.Time) time.Duration {
	if attempt < 0 {
		attempt = 0
	}

	// The server knows best.
	if rl.RetryAfter > 0 {
		return rl.RetryAfter
	}
	if !rl.Reset.IsZero() {
		if d := rl.Reset.Sub(now); d > 0 {
			// Cap the wait: a clock skew or a far reset must not park the
			// daemon for hours.
			return minDuration(d, maxBackoff)
		}
	}

	// Exponential with full jitter: 2^attempt seconds, capped, then a random
	// fraction of it so a fleet of clients does not synchronise.
	base := math.Pow(2, float64(minInt(attempt, 20))) * float64(time.Second)
	if base > float64(maxBackoff) {
		base = float64(maxBackoff)
	}
	jittered := time.Duration(rand.Float64() * base) //nolint:gosec // jitter, not crypto
	if jittered < time.Second {
		jittered = time.Second
	}
	return jittered
}

// maxBackoff caps every wait the poller takes (about five minutes).
const maxBackoff = 5 * time.Minute

// pollIntervalFrom reads X-Poll-Interval, falling back to fallback when the
// header is missing or absurd (section 3: never poll faster than GitHub says).
func pollIntervalFrom(h http.Header, fallback time.Duration) time.Duration {
	seconds := headerInt(h, "X-Poll-Interval")
	if seconds <= 0 {
		return fallback
	}
	return time.Duration(seconds) * time.Second
}

// minDuration returns the smaller of two durations.
func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}

// minInt returns the smaller of two ints.
func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// isRateLimited reports whether an error is GitHub telling us to back off.
func isRateLimited(err error) bool {
	var rl *RateLimitError
	return errors.As(err, &rl)
}
