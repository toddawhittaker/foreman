package web

import (
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/toddawhittaker/foreman/internal/i18n"
)

// inEnglishAll is a confirm page's list in English, for a two-step tool's
// preview (SPEC 21.8).
func inEnglishAll(ms []i18n.Msg) []string {
	out := make([]string, len(ms))
	for i, m := range ms {
		out[i] = inEnglish(m)
	}
	return out
}

// addAdminTools adds the admin scope's tools, one adder per SPEC 21.7 area.
// A tool that deletes or overwrites is two-step (SPEC 21.8): it sets the
// twoStep annotations and follows the example in mcpconfirm_test.go. Every
// other admin tool sets oneStep, or readOnly when it changes nothing.
func (s *server) addAdminTools(srv *mcp.Server) {
	s.addWorldTools(srv)
	s.addNewMapTools(srv)
	s.addSnapshotTools(srv)
	s.addLiveTools(srv)
	s.addModTools(srv)
	s.addSettingsTools(srv)
	s.addVersionTools(srv)
	s.addForemanTools(srv)
}
