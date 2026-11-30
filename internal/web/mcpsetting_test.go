package web

import (
	"context"
	"testing"

	"github.com/toddawhittaker/foreman/internal/config"
)

// SPEC 21.2: MCP is off unless an admin turned it on, and FOREMAN_MCP=off
// forces it off.
func TestMCPSettingDefaultsToOff(t *testing.T) {
	hn := newHarness(t, nil)
	cfg := &config.Config{}
	s := &server{cfg: cfg, store: hn.store, log: hn.slog, now: hn.clock.Now}
	ctx := context.Background()
	if s.accessOn(ctx, mcpAccess) {
		t.Error("a fresh database has MCP on")
	}
	if err := s.setAccess(ctx, mcpAccess, settingOn, "alice"); err != nil || !s.accessOn(ctx, mcpAccess) {
		t.Errorf("after turning on: on=%v, err=%v", s.accessOn(ctx, mcpAccess), err)
	}
	cfg.MCPForcedOff = true
	if s.accessOn(ctx, mcpAccess) {
		t.Error("FOREMAN_MCP=off did not win over the setting")
	}
	cfg.MCPForcedOff = false
	if err := s.setAccess(ctx, mcpAccess, settingOff, "alice"); err != nil || s.accessOn(ctx, mcpAccess) {
		t.Errorf("after turning off: on=%v, err=%v", s.accessOn(ctx, mcpAccess), err)
	}
	if err := hn.store.SetAppSetting(ctx, SettingMCP, "yes", "alice", hn.clock.Now()); err != nil || s.accessOn(ctx, mcpAccess) {
		t.Errorf("a value other than on turned MCP on: err=%v", err)
	}
	_ = s.setAccess(ctx, mcpAccess, settingOn, "alice")
	_ = hn.store.Close()
	if s.accessOn(ctx, mcpAccess) {
		t.Error("a setting that cannot be read counted as on")
	}
}
