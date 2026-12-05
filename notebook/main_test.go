package notebook

import (
	"os"
	"testing"
	"time"
)

// pluginCache is the compiled-module cache every test's plugin host
// shares, so the echo plugin is compiled once for the package rather
// than once a test: under -race on a busy runner one compile can take
// most of a minute.
var pluginCache string

// drawLimit is how long a test waits for a plugin to draw: past the
// host's own limits on a render's process (a minute to compile and
// start, the render's own time, a minute to exit), so the host reports
// a slow plugin before the test gives up on it.
const drawLimit = 3 * time.Minute

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "mdsh-notebook-wazero-")
	if err == nil {
		pluginCache = dir
	}
	code := m.Run()
	if dir != "" {
		os.RemoveAll(dir)
	}
	os.Exit(code)
}
