package client

import "time"

// SetSleep replaces the retry wait and returns a func that restores it.
func SetSleep(f func(time.Duration)) func() {
	old := sleep
	sleep = f
	return func() { sleep = old }
}

// ParseErrorForTest exposes parseError.
func ParseErrorForTest(status int, data []byte) *Error { return parseError(status, data) }

// TLSHintForTest exposes tlsHint.
func TLSHintForTest(err error) error { return tlsHint(err) }
