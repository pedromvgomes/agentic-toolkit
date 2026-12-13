package usageingest

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// class is what the sender does with a response status, as the contract's
// table assigns it.
type class int

const (
	// classAnswer is a 2xx: the body is the answer, when it parses.
	classAnswer class = iota + 1
	// classRefused is a 400 or 422: every row of the request is rejected
	// with the status as the reason.
	classRefused
	// classAuth is a 401 or 403: the run stops and the batch is kept.
	classAuth
	// classMisconfigured is a 404 or 405: the endpoint is wrong, the run
	// stops and the batch is kept.
	classMisconfigured
	// classTooLarge is a 413: the request is halved and each half retried.
	classTooLarge
	// classRateLimited is a 429: retried after Retry-After.
	classRateLimited
	// classRetry is a 5xx, a transport error, and every status the table
	// does not name: the batch is kept and the request retried with backoff.
	classRetry
)

// classify returns the class of an HTTP status.
func classify(status int) class {
	switch {
	case status >= 200 && status <= 299:
		return classAnswer
	case status == http.StatusBadRequest, status == http.StatusUnprocessableEntity:
		return classRefused
	case status == http.StatusUnauthorized, status == http.StatusForbidden:
		return classAuth
	case status == http.StatusNotFound, status == http.StatusMethodNotAllowed:
		return classMisconfigured
	case status == http.StatusRequestEntityTooLarge:
		return classTooLarge
	case status == http.StatusTooManyRequests:
		return classRateLimited
	}
	return classRetry
}

// statusReason is the rejection reason for a row the endpoint refused by
// status rather than by name.
func statusReason(status int) string {
	if text := http.StatusText(status); text != "" {
		return fmt.Sprintf("HTTP %d %s", status, text)
	}
	return fmt.Sprintf("HTTP %d", status)
}

// MaxRetryAfter caps the wait a Retry-After header can ask for.
const MaxRetryAfter = 30 * time.Second

// retryAfter reads a Retry-After value, delay-seconds or an HTTP-date, as a
// wait from now, capped at MaxRetryAfter. It reports false for an absent or
// unreadable value and for a date already past, which leave the wait to the
// backoff.
func retryAfter(value string, now time.Time) (time.Duration, bool) {
	return retryAfterWithin(value, now, MaxRetryAfter)
}

// retryAfterWithin reads a Retry-After value as retryAfter does, capped at
// limit instead of MaxRetryAfter. Delay-seconds are clamped to limit before
// they are converted, so no value overflows a time.Duration.
func retryAfterWithin(value string, now time.Time, limit time.Duration) (time.Duration, bool) {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0, false
	}
	var d time.Duration
	if secs, err := strconv.ParseInt(value, 10, 64); err == nil {
		if secs < 0 {
			return 0, false
		}
		d = time.Duration(min(secs, int64(limit/time.Second))) * time.Second
	} else if at, err := http.ParseTime(value); err == nil {
		d = at.Sub(now)
		if d <= 0 {
			return 0, false
		}
	} else {
		return 0, false
	}
	return min(d, limit), true
}
