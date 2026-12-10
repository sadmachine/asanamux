package gitfacts

import (
	"os"
	"testing"
)

// TestMain isolates git from the user's config, whose maintenance or
// fsmonitor settings start background processes that race temp-dir cleanup.
func TestMain(m *testing.M) {
	os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	os.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	os.Exit(m.Run())
}
