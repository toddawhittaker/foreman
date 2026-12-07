package web

import (
	"context"
	"net/http"

	"github.com/toddawhittaker/foreman/internal/config"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
)

// The app settings that turn MCP access (SPEC 21.2) and REST API access
// (SPEC 23.8) on. Each holds settingOn or settingOff, and a missing one
// means off.
const (
	SettingMCP = "mcp"
	SettingAPI = "api"
)

// settingOn and settingOff are what an on-or-off app setting holds, and
// what its form sends.
const (
	settingOn  = "on"
	settingOff = "off"
)

// accessSwitch is one way in with a token, MCP or the REST API, which an
// admin turns on and off apart from the other. Its FOREMAN_ variable set to
// off keeps it off whatever the setting says.
type accessSwitch struct {
	// setting is read only through readBool and written only through
	// setAccess, whose callers audit the change as action.
	setting boolSetting
	action  string
	// field is the API tokens page's form field and the done message's
	// prefix.
	field  string
	forced func(*config.Config) bool
	// forcedMsg refuses a change while forced off; off answers a request
	// while the switch is off; failed names the setting when it cannot be
	// saved.
	forcedMsg   i18n.Msg
	off, failed string
}

var (
	mcpAccess = accessSwitch{
		setting: boolSetting{Name: SettingMCP, Default: false}, action: AuditMCPSet, field: "mcp",
		forced:    func(c *config.Config) bool { return c.MCPForcedOff },
		forcedMsg: i18n.M("apitokens.mcp.forced"),
		off:       "MCP access is off. An admin can turn it on on Foreman's API tokens page.",
		failed:    "save the MCP setting",
	}
	apiAccess = accessSwitch{
		setting: boolSetting{Name: SettingAPI, Default: false}, action: AuditAPISet, field: "api",
		forced:    func(c *config.Config) bool { return c.APIForcedOff },
		forcedMsg: i18n.M("apitokens.api.forced"),
		off:       "REST API access is off. An admin can turn it on on Foreman's API tokens page.",
		failed:    "save the REST API setting",
	}
)

// accessOn reports whether a's access is on. The FOREMAN_ variable wins
// over the setting, and a setting that cannot be read counts as off, so a
// database fault never opens the endpoint.
func (s *server) accessOn(ctx context.Context, a accessSwitch) bool {
	if a.forced(s.cfg) {
		return false
	}
	return switchOn(ctx, s.store, a.setting, s.log)
}

// setAccess stores the admin's choice, which takes effect at once. v is
// settingOn or settingOff.
func (s *server) setAccess(ctx context.Context, a accessSwitch, v, by string) error {
	return s.store.SetAppSetting(ctx, a.setting.Name, v, by, s.now())
}

// accessGate refuses a request while a's access is off, before its token
// is read, then one with a foreign Origin (SPEC 14.19). It reports whether
// the request may go on.
func (s *server) accessGate(w http.ResponseWriter, r *http.Request, a accessSwitch) bool {
	if !s.accessOn(r.Context(), a) {
		http.Error(w, a.off, http.StatusForbidden)
		return false
	}
	if !s.mcpOrigin(r) {
		http.Error(w, "Requests from a web page are refused.", http.StatusForbidden)
		return false
	}
	return true
}

// handleAccessSet turns a's access on or off for an admin, audited; its
// FOREMAN_ variable set to off refuses it (SPEC 21.2, 23.8).
func (s *server) handleAccessSet(a accessSwitch) func(http.ResponseWriter, *http.Request, store.User) {
	return func(w http.ResponseWriter, r *http.Request, u store.User) {
		if !s.readForm(w, r) {
			return
		}
		if !isAdmin(u) {
			s.page(w, r, http.StatusForbidden, u.Username, ErrorPage{Status: http.StatusForbidden})
			return
		}
		if a.forced(s.cfg) {
			s.page(w, r, http.StatusConflict, u.Username, ErrorPage{Status: http.StatusConflict, Detail: a.forcedMsg})
			return
		}
		v := r.PostFormValue(a.field)
		if v != settingOn && v != settingOff {
			s.page(w, r, http.StatusBadRequest, u.Username, ErrorPage{Status: http.StatusBadRequest})
			return
		}
		if err := s.setAccess(r.Context(), a, v, u.Username); err != nil {
			s.fail(w, r, a.failed, err)
			return
		}
		s.audit(r.Context(), actor(u), a.action, "", v)
		http.Redirect(w, r, PathAPITokens+"?done="+a.field+"-"+v, http.StatusSeeOther)
	}
}
