//go:build game

package web

import (
	"testing"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/game/gametest"
	"github.com/toddawhittaker/foreman/internal/gameenv"
)

// A timeout panic skips every test's cleanup, so the run removes the test
// containers an earlier run or this one left behind, which would hold the
// game port.
func TestMain(m *testing.M) { gametest.Main(m, game.LabelInstall, gameenv.LabelPreview) }
