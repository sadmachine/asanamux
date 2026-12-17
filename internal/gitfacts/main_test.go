package gitfacts

import (
	"os"
	"testing"

	"github.com/sadmachine/asanamux/internal/gittest"
)

func TestMain(m *testing.M) {
	gittest.Isolate()
	os.Exit(m.Run())
}
