//go:build game

package game

import (
	"testing"

	"github.com/toddawhittaker/foreman/internal/game/gametest"
	"github.com/toddawhittaker/foreman/internal/gameenv"
)

// A timeout panic skips every test's cleanup, so the run removes the test
// containers an earlier run or this one left behind, which would hold the
// game port for the next package.
func TestMain(m *testing.M) { gametest.Main(m, LabelInstall, gameenv.LabelPreview) }
