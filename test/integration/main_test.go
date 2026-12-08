//go:build integration

package integration

import (
	"os"
	"testing"

	"github.com/arthursyberg/ollinone/test/integration/harness"
)

func TestMain(m *testing.M) {
	code := m.Run()
	harness.Cleanup()
	os.Exit(code)
}
