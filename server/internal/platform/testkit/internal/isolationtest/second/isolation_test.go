package second

import (
	"testing"

	"github.com/mateusrlopez/URL-Shortener/server/internal/platform/testkit/internal/isolationtest"
)

func TestIsolation(t *testing.T) {
	t.Parallel()
	isolationtest.Run(t, "second")
}
