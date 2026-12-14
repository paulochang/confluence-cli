package client_test

import (
	"os"
	"testing"

	"github.com/paulochang/confluence-cli/internal/config"
)

// TestMain keeps every test away from the real macOS keychain.
func TestMain(m *testing.M) {
	config.Keychain = nil
	os.Exit(m.Run())
}
