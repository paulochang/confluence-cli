package client

import "time"

// SetSleep replaces the retry wait and returns a func that restores it.
func SetSleep(f func(time.Duration)) func() {
	old := sleep
	sleep = f
	return func() { sleep = old }
}
