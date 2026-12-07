package web

import (
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/store"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

// Audit actions of the world file export and import (SPEC 12.9). The export
// handler records the first; the import's confirm handler the second.
const (
	AuditWorldExport = "world-export"
	AuditWorldImport = "world-import"
)

// auditPageSizes are the page sizes the viewer offers (SPEC 12.9).
var auditPageSizes = []int{25, 50, 100, 200}

// auditPageSize is how many entries a page of the log shows unless the viewer
// picks another (SPEC 12.9).
const auditPageSize = 50

// parseAuditSize reads the size query value. Anything but an offered size is
// the default.
func parseAuditSize(v string) int {
	n, err := strconv.Atoi(v)
	if err != nil || !slices.Contains(auditPageSizes, n) {
		return auditPageSize
	}
	return n
}

// auditActionWords is the action of each audit entry in words. An action
// not in this table is shown as it was recorded. The Server actions' words
// are in serverActions.
var auditActionWords = withServerActions(map[string]i18n.Msg{
	game.AuditStopCancel: i18n.M("audit.action.stop-cancel"),
	game.AuditConsole:    i18n.M("audit.action.console"),

	game.AuditStartRefused:    i18n.M("audit.action.start-refused"),
	game.AuditRestartRefused:  i18n.M("audit.action.restart-refused"),
	game.AuditSwitchRefused:   i18n.M("audit.action.switch-refused"),
	game.AuditUpdateRefused:   i18n.M("audit.action.game-update-refused"),
	game.AuditModsRefused:     i18n.M("audit.action.mods-refused"),
	game.AuditRestoreRefused:  i18n.M("audit.action.restore-refused"),
	game.AuditRollbackRefused: i18n.M("audit.action.rollback-refused"),

	game.AuditSettingsSave:    i18n.M("audit.action.settings-save"),
	game.AuditPlayer:          i18n.M("audit.action.player"),
	game.AuditAutosaveTidy:    i18n.M("audit.action.autosave-tidy"),
	game.AuditChat:            i18n.M("audit.action.chat"),
	AuditScheduleSet:          i18n.M("audit.action.restart-schedule-set"),
	AuditScheduleSkip:         i18n.M("audit.action.restart-schedule-skip"),
	AuditScheduleUndoSkip:     i18n.M("audit.action.restart-schedule-undo-skip"),
	AuditWebhookAdd:           i18n.M("audit.action.webhook-add"),
	AuditWebhookChange:        i18n.M("audit.action.webhook-change"),
	AuditWebhookDelete:        i18n.M("audit.action.webhook-delete"),
	AuditClone:                i18n.M("audit.action.clone"),
	AuditWhitelistSwitch:      i18n.M("audit.action.whitelist-switch"),
	AuditGenerate:             i18n.M("audit.action.generate"),
	AuditNewMap:               i18n.M("audit.action.new-map"),
	AuditTokenCreate:          i18n.M("audit.action.token-create"),
	AuditTokenRenew:           i18n.M("audit.action.token-renew"),
	AuditTokenRevoke:          i18n.M("audit.action.token-revoke"),
	AuditMCPSet:               i18n.M("audit.action.mcp-set"),
	AuditAPISet:               i18n.M("audit.action.api-set"),
	AuditAccountSet:           i18n.M("audit.action.factorio-account-set"),
	AuditAccountRemove:        i18n.M("audit.action.factorio-account-remove"),
	AuditPublicModsSet:        i18n.M("audit.action.public-mods-set"),
	AuditSnapshotDelete:       i18n.M("audit.action.snapshot-delete"),
	AuditSaveDelete:           i18n.M("audit.action.save-delete"),
	AuditWorldDelete:          i18n.M("audit.action.world-delete"),
	AuditWorldDeleteForGood:   i18n.M("audit.action.world-delete-for-good"),
	AuditWorldPurge:           i18n.M("audit.action.world-purge"),
	AuditWorldArchive:         i18n.M("audit.action.world-archive"),
	AuditWorldUnarchive:       i18n.M("audit.action.world-unarchive"),
	AuditUserCreate:           i18n.M("audit.action.user-create"),
	AuditUserDelete:           i18n.M("audit.action.user-delete"),
	AuditPasswordChange:       i18n.M("audit.action.password-change"),
	AuditUserRename:           i18n.M("audit.action.user-rename"),
	AuditPasswordReset:        i18n.M("audit.action.password-reset"),
	AuditUserBlock:            i18n.M("audit.action.user-block"),
	AuditUserUnblock:          i18n.M("audit.action.user-unblock"),
	AuditSnapshotRetentionSet: i18n.M("audit.action.snapshot-retention-set"),
	AuditStopCountdownSet:     i18n.M("audit.action.stop-countdown-set"),
	AuditAuditRetentionSet:    i18n.M("audit.action.audit-retention-set"),
	AuditSaveUploadLimitSet:   i18n.M("audit.action.save-upload-limit-set"),
	AuditModUploadLimitSet:    i18n.M("audit.action.mod-upload-limit-set"),
	AuditUpdateCheckSet:       i18n.M("audit.action.update-check-set"),
	AuditWikiIconsSet:         i18n.M("audit.action.wiki-icons-set"),
	AuditWorldExport:          i18n.M("audit.action.world-export"),
	AuditWorldImport:          i18n.M("audit.action.world-import"),
	AuditFavoriteMake:         i18n.M("audit.action.favorite-make"),
	AuditFavoriteImport:       i18n.M("audit.action.favorite-import"),
	AuditFavoriteDelete:       i18n.M("audit.action.favorite-delete"),
})

// AuditRow is one entry of the log as the page shows it.
type AuditRow struct {
	ID   int64
	Time time.Time
	User string
	// Token is the name of the API token the action came through, or "".
	Token string
	// Action is the action as recorded; Word is its words, zero when unknown.
	Action string
	Word   i18n.Msg
	// WorldID is "" when the entry is not about one world.
	WorldID    string
	WorldName  string
	WorldKnown bool
	Detail     string
}

// WorldPath is the page of the entry's world.
func (r AuditRow) WorldPath() string { return worldPath(r.WorldID) }

// AuditOption is one choice of a filter menu.
type AuditOption struct {
	Value string
	// Word is the label in words; Label is used when Word is zero.
	Word     i18n.Msg
	Label    string
	Selected bool
}

// AuditLogPage is the audit log, one page of it (SPEC 12.9).
type AuditLogPage struct {
	Rows    []AuditRow
	Users   []AuditOption
	Actions []AuditOption
	Worlds  []AuditOption
	// Sizes are the page sizes to pick from; Size is the one in force.
	Sizes []AuditSize
	Size  int
	// Filtered is true when any filter is set.
	Filtered bool
	// Newer and Older are the addresses of the neighbouring pages, "" when
	// there is none (the newest and the oldest page).
	Newer, Older string
	// ClearPath is the address with no filters, keeping the page size.
	ClearPath string
}

// AuditSize is one choice of the page-size menu.
type AuditSize struct {
	Value    int
	Selected bool
}

func (AuditLogPage) templateName() string { return "auditlog" }
func (AuditLogPage) navItem() string      { return generalPath() }

// Path is where the filter form sends its query.
func (AuditLogPage) Path() string { return auditLogPath() }

// CSVPath is where the form's Export CSV sends the same query.
func (AuditLogPage) CSVPath() string { return auditCSVPath() }

func (s *server) auditRoutes() {
	s.mux.HandleFunc("GET "+auditLogPath(), s.requireUser(s.handleAuditLog))
	s.mux.HandleFunc("GET "+auditCSVPath(), s.requireUser(s.handleAuditCSV))
}

// auditCursorText writes a cursor as "<unix seconds>.<id>".
func auditCursorText(e store.AuditEntry) string {
	return strconv.FormatInt(e.Time.Unix(), 10) + "." + strconv.FormatInt(e.ID, 10)
}

// parseAuditCursor reads auditCursorText. Anything else is no cursor, the
// first page.
func parseAuditCursor(v string) store.AuditCursor {
	at, id, ok := strings.Cut(v, ".")
	if !ok {
		return store.AuditCursor{}
	}
	sec, err1 := strconv.ParseInt(at, 10, 64)
	n, err2 := strconv.ParseInt(id, 10, 64)
	if err1 != nil || err2 != nil || n < 1 {
		return store.AuditCursor{}
	}
	return store.AuditCursor{Time: time.Unix(sec, 0).UTC(), ID: n}
}

// auditOptions makes the menu for a filter from the values the log holds.
// A selected value the log no longer holds is kept, so the menu shows the
// filter that is in force.
func auditOptions(values []string, selected string, label func(string) AuditOption) []AuditOption {
	if selected != "" && !slices.Contains(values, selected) {
		values = append(slices.Clone(values), selected)
	}
	out := make([]AuditOption, 0, len(values))
	for _, v := range values {
		o := label(v)
		o.Value, o.Selected = v, v == selected
		out = append(out, o)
	}
	return out
}

// auditQuery is the address's query for a page: the filters and a page size
// other than the default, plus one cursor when given.
func auditQuery(q url.Values, size int, cursorKey, cursor string) string {
	next := url.Values{}
	for _, k := range []string{"user", "action", "world"} {
		if v := q.Get(k); v != "" {
			next.Set(k, v)
		}
	}
	if size != auditPageSize {
		next.Set("size", strconv.Itoa(size))
	}
	if cursorKey != "" {
		next.Set(cursorKey, cursor)
	}
	if len(next) == 0 {
		return auditLogPath()
	}
	return auditLogPath() + "?" + next.Encode()
}

func (s *server) handleAuditLog(w http.ResponseWriter, r *http.Request, u store.User) {
	ctx := r.Context()
	q := r.URL.Query()
	size := parseAuditSize(q.Get("size"))
	f := store.AuditFilter{
		Username: q.Get("user"), Action: q.Get("action"), WorldID: q.Get("world"),
		Before: parseAuditCursor(q.Get("before")), After: parseAuditCursor(q.Get("after")), Limit: size + 1,
	}
	// After wins when both are given: the viewer came up from an older page.
	if !f.After.Time.IsZero() {
		f.Before = store.AuditCursor{}
	}
	entries, err := s.store.ListAudit(ctx, f)
	if err != nil {
		s.fail(w, r, "list the audit log", err)
		return
	}
	hasCursor := !f.Before.Time.IsZero() || !f.After.Time.IsZero()
	if hasCursor && len(entries) == 0 {
		// A cursor past either end of the log: show the first page.
		http.Redirect(w, r, auditQuery(q, size, "", ""), http.StatusSeeOther)
		return
	}
	// The extra entry fetched says whether the page has a neighbour in the
	// direction of travel; one probe says whether the other side has one.
	more := len(entries) > size
	if more {
		if f.After.Time.IsZero() {
			entries = entries[:size]
		} else {
			entries = entries[len(entries)-size:]
		}
	}
	var back bool
	if hasCursor {
		probe := store.AuditFilter{Username: f.Username, Action: f.Action, WorldID: f.WorldID, Limit: 1}
		if f.After.Time.IsZero() {
			probe.After = auditCursorOf(entries[0])
		} else {
			probe.Before = auditCursorOf(entries[len(entries)-1])
		}
		got, err := s.store.ListAudit(ctx, probe)
		if err != nil {
			s.fail(w, r, "list the audit log", err)
			return
		}
		back = len(got) > 0
	}
	values, err := s.store.AuditFilterValues(ctx)
	if err != nil {
		s.fail(w, r, "list the audit log's filter values", err)
		return
	}
	worlds, err := s.worlds.List(ctx)
	if err != nil {
		s.fail(w, r, "list the worlds for the audit log", err)
		return
	}
	names := make(map[string]string, len(worlds))
	for _, sum := range worlds {
		names[sum.ID] = sum.Name
	}

	p := AuditLogPage{
		Filtered:  f.Username != "" || f.Action != "" || f.WorldID != "",
		Size:      size,
		ClearPath: auditQuery(url.Values{}, size, "", ""),
	}
	for _, n := range auditPageSizes {
		p.Sizes = append(p.Sizes, AuditSize{Value: n, Selected: n == size})
	}
	olderExists, newerExists := back, more
	if f.After.Time.IsZero() {
		olderExists, newerExists = more, back
	}
	if olderExists && len(entries) > 0 {
		p.Older = auditQuery(q, size, "before", auditCursorText(entries[len(entries)-1]))
	}
	if newerExists && len(entries) > 0 {
		p.Newer = auditQuery(q, size, "after", auditCursorText(entries[0]))
	}
	for _, e := range entries {
		row := AuditRow{
			ID: e.ID, Time: e.Time, User: e.Username, Token: e.TokenName, Action: e.Action,
			WorldID: e.WorldID, Detail: e.Detail,
		}
		row.Word = auditActionWords[e.Action]
		row.WorldName, row.WorldKnown = names[e.WorldID]
		p.Rows = append(p.Rows, row)
	}
	p.Users = auditOptions(values.Users, f.Username, func(v string) AuditOption { return AuditOption{Label: v} })
	p.Actions = auditOptions(values.Actions, f.Action, func(v string) AuditOption {
		return AuditOption{Word: auditActionWords[v], Label: v}
	})
	sortAuditActions(localeOf(r), p.Actions)
	p.Worlds = auditOptions(values.Worlds, f.WorldID, func(v string) AuditOption {
		if name, ok := names[v]; ok {
			return AuditOption{Label: name}
		}
		return AuditOption{Word: i18n.M("audit.world.deleted", "world", v)}
	})
	s.page(w, r, http.StatusOK, u.Username, p)
}

// sortAuditActions orders the action menu by the words it shows, in the
// page's language, so it reads as sorted in every language (SPEC 12.9, 22).
func sortAuditActions(loc i18n.Locale, opts []AuditOption) {
	c := collate.New(language.Make(loc.String()), collate.IgnoreCase)
	shown := func(o AuditOption) string {
		if o.Word.IsZero() {
			return o.Label
		}
		return loc.Format(o.Word)
	}
	slices.SortStableFunc(opts, func(a, b AuditOption) int {
		return c.CompareString(shown(a), shown(b))
	})
}

func auditCursorOf(e store.AuditEntry) store.AuditCursor {
	return store.AuditCursor{Time: e.Time, ID: e.ID}
}
