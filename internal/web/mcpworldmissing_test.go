package web

import (
	"io/fs"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// SPEC 21: a missing world is told to an MCP caller in these sentences;
// restore_snapshot's own is pinned in testdata/mcp_golden.json.
func TestMCPWorldMissingSentences(t *testing.T) {
	s := &server{}
	for _, err := range []error{fs.ErrNotExist, world.ErrNoSnapshot, world.ErrNotDeleted} {
		if got := s.mcpWorldFail("read the world", err).Error(); got != "there is no such world; list_worlds lists them" {
			t.Errorf("mcpWorldFail(%v) = %q", err, got)
		}
	}
	if _, err := s.mcpWorld(t.Context(), "../x"); err == nil || err.Error() != `no world has the id "../x"; list_worlds lists them` {
		t.Errorf("mcpWorld of a bad id: %v", err)
	}
}
