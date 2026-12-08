//go:build integration

package integration

import (
	"os"
	"testing"

	"github.com/arthursyberg/OllinOne/test/integration/harness"
)

// cleanups run once all tests are done.
var cleanups []func()

func TestMain(m *testing.M) {
	code := m.Run()
	harness.Cleanup()
	for _, f := range cleanups {
		f()
	}
	os.Exit(code)
}
