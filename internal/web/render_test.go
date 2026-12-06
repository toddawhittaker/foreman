package web

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"html/template"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/auth"
	"github.com/toddawhittaker/foreman/internal/factorioaccount"
	"github.com/toddawhittaker/foreman/internal/factorymap"
	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/game/crashreasons"
	"github.com/toddawhittaker/foreman/internal/i18n"
	"github.com/toddawhittaker/foreman/internal/mapgen"
	"github.com/toddawhittaker/foreman/internal/notify"
	"github.com/toddawhittaker/foreman/internal/schedule"
	"github.com/toddawhittaker/foreman/internal/world"
)

func newTestRenderer(t *testing.T) *Renderer {
	t.Helper()
	r, err := sharedRenderer()
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	return r
}

// pageTemplate is the named page's template in loc's language.
func pageTemplate(t *testing.T, r *Renderer, loc i18n.Locale, name string) *template.Template {
	t.Helper()
	tpl, err := r.page(loc, name)
	if err != nil {
		t.Fatal(err)
	}
	return tpl
}

// A 60-character name with markup in it: it must be escaped and must wrap.
var longName = "<b>" + strings.Repeat("n", 53) + "</b>"

type pageCase struct {
	name   string
	user   string
	status int
	page   Page
}

func pageCases() []pageCase {
	return append([]pageCase{
		{"design", "todd", 200, testDesignPage()},
		{"worlds empty", "todd", 200, WorldsPage{}},
		{"favorites empty", "todd", 200, FavoritesPage{}},
		{"favorites listed", "todd", 200, FavoritesPage{Deleted: longName, Favorites: []FavoriteRow{{world.Favorite{
			ID: "0123456789abcdef", Name: longName, SourceWorld: longName, GameVersion: "2.0.72", SpaceAge: true,
			Mods: []world.FavoriteMod{{Name: "x", Version: "1.0.0"}}, CreatedAt: time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC)}}}}},
		{"favorite delete", "todd", 200, FavoriteDeletePage{Favorite: FavoriteRow{world.Favorite{ID: "0123456789abcdef", Name: longName}}}},
		{"worlds after delete", "todd", 200, WorldsPage{Deleted: longName}},
		{"worlds long user", longName, 200, WorldsPage{}},
		{"worlds listed", "todd", 200, WorldsPage{Worlds: []world.Summary{
			{ID: "base", Name: longName, GameVersion: "2.0.72", SpaceAge: true, Active: true, DiskBytes: 2_100_000_000,
				LastPlayed: time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC)},
			{ID: "future", Name: "Future", Newer: true},
			{ID: "broken", Name: "broken", Unreadable: true},
			{ID: "odd", Name: "Odd", SizeUnknown: true},
		}}},
		{"factory map drawn", "todd", 200, factoryMapCase(false)},
		{"factory map refused", "todd", 409, factoryMapCase(true)},
		{"snapshots empty", "todd", 200, SnapshotsPage{WorldID: "base", WorldName: longName}},
		{"all snapshots", "todd", 200, allSnapshotsCase()},
		{"all snapshots empty", "todd", 200, AllSnapshotsPage{}},
		{"snapshot delete", "todd", 200, SnapshotDeletePage{WorldID: "base", WorldName: longName, Snapshot: snapshotsCase().Snapshots[0], Frees: 1000, FromAll: true}},
		{"save delete", "todd", 200, SaveDeletePage{WorldID: "base", WorldName: longName, Save: SaveRow{Name: "_autosave3.zip", Size: 4096, Saved: time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC), WorldName: longName}, LoadsNext: true}},
		{"save delete refused", "todd", 409, SaveDeletePage{WorldID: "base", WorldName: "Base", Save: SaveRow{Name: "base.zip", Size: 10}, Error: i18n.M("worlds.saves.delete.nothing", "reason", i18n.M("worlds.saves.delete.in_use"))}},
		{"snapshot delete rollback", "todd", 409, SnapshotDeletePage{WorldID: "base", WorldName: "Base", Snapshot: snapshotsCase().Snapshots[1], Rollback: "2.0.72", Error: i18n.M("worlds.snapshots.delete.nothing", "reason", msgBusy())}},
		{"snapshots bulk delete", "todd", 200, bulkDeleteCase()},
		{"snapshots bulk delete partly done", "todd", 409, bulkDeletePartlyDone()},
		{"snapshots bulk delete none ticked", "todd", 400, SnapshotBulkDeletePage{Error: i18n.M("worlds.snapshots.bulk.nothing_ticked")}},
		{"snapshots listed", "todd", 200, snapshotsCase()},
		{"snapshots label error", "todd", 400, SnapshotsPage{WorldID: "base", WorldName: "Base",
			Label: longName, LabelError: i18n.M("worlds.snapshots.label.too_long", "count", 100), Error: msgBusy()}},
		{"restore", "todd", 200, RestorePage{WorldID: "base", WorldName: longName, Snapshot: snapshotsCase().Snapshots[0]}},
		{"restore error", "todd", 409, RestorePage{WorldID: "base", WorldName: "Base",
			Snapshot: snapshotsCase().Snapshots[0], Error: msgBusy()}},
		{"restore failed with undo", "todd", 500, RestorePage{WorldID: "base", WorldName: "Base",
			Snapshot: snapshotsCase().Snapshots[0], Error: i18n.M("worlds.restore.failed"), Undo: "20261103T142500Z"}},
		{"saves empty", "todd", 200, SavesPage{WorldName: longName, WorldHref: "/worlds/base", SavesHref: "/worlds/base/saves",
			LoadHref: "/worlds/base/saves"}},
		{"saves listed", "todd", 200, SavesPage{WorldName: longName, WorldHref: "/worlds/base", SavesHref: "/worlds/base/saves",
			LoadHref: "/worlds/base/load-save", LoadSave: "a.zip", OlderHref: "/worlds/base/saves?all=1",
			Uploaded: "a.zip", Chosen: true, Rows: []SaveRow{
				{Name: "a.zip", Href: "/worlds/base/saves/a.zip", Size: 2_100_000_000, Loads: true,
					Saved: time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC)},
				{Name: longName, Href: "/worlds/base/saves/x.zip", Size: 12, LoadValue: longName},
			}}},
		{"saves errors", "todd", 422, SavesPage{WorldName: "Base", WorldHref: "/worlds/base", SavesHref: "/worlds/base/saves",
			LoadHref: "/worlds/base/load-save", LoadSave: "gone.zip", LoadMissing: true,
			UploadError: i18n.M("worlds.upload.not_zip"), LoadError: i18n.M("worlds.saves.choose")}},
		{"saves newer", "todd", 200, SavesPage{WorldName: "Base", Newer: true, WorldHref: "/worlds/base", SavesHref: "/worlds/base/saves"}},
		{"world", "todd", 200, WorldPage{World: world.Summary{ID: "base", Name: longName, Active: true}, Name: longName}},
		{"world rename error", "todd", 400, WorldPage{World: world.Summary{ID: "base", Name: "Base"}, Name: "Other",
			NameError: i18n.M("worlds.error.name_taken")}},
		{"world newer", "todd", 200, WorldPage{World: world.Summary{ID: "future", Name: "Future", Newer: true}}},
		{"delete", "todd", 200, DeletePage{World: world.Summary{ID: "base", Name: longName, DiskBytes: 2_100_000_000}}},
		{"delete name error", "todd", 400, DeletePage{World: world.Summary{ID: "base", Name: "Base"}, ConfirmName: "base",
			NameError: i18n.M("worlds.delete.wrong_name", "name", "Base")}},
		{"delete refused", "todd", 409, DeletePage{World: world.Summary{ID: "base", Name: "Base", Active: true},
			Error: i18n.M("worlds.error.active")}},
		{"deleted empty", "todd", 200, DeletedPage{}},
		{"deleted listed", "todd", 200, DeletedPage{More: true, Worlds: []world.DeletedWorld{
			{ID: "base", Name: longName, Snapshots: snapshotsCase().Snapshots, DeletedAt: time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC)},
			{ID: "other", Name: "Other", Snapshots: snapshotsCase().Snapshots[1:]},
		}}},
		{"delete for good", "todd", 200, DeleteForGoodPage{World: world.DeletedWorld{ID: "base", Name: longName, Snapshots: snapshotsCase().Snapshots},
			Bytes: 2_100_000_000, Frees: 1_900_000_000}},
		{"delete for good name error", "todd", 400, DeleteForGoodPage{World: world.DeletedWorld{ID: "base", Name: "Base", Snapshots: snapshotsCase().Snapshots[:1]},
			ConfirmName: "base", NameError: i18n.M("worlds.delete.wrong_name", "name", "Base")}},
		{"deleted bulk restore", "todd", 200, DeletedBulkPage{Items: []DeletedBulkItem{
			{World: world.DeletedWorld{ID: "base", Name: longName, Snapshots: snapshotsCase().Snapshots}, Snapshot: snapshotsCase().Snapshots[0]},
			{World: world.DeletedWorld{ID: "other", Name: "Other", Snapshots: snapshotsCase().Snapshots[1:]}, Snapshot: snapshotsCase().Snapshots[1]}}}},
		{"deleted bulk delete for good", "todd", 200, DeletedBulkPage{ForGood: true, Frees: 1_900_000_000, Items: []DeletedBulkItem{
			{World: world.DeletedWorld{ID: "base", Name: longName, Snapshots: snapshotsCase().Snapshots}, Bytes: 2_100_000_000},
			{World: world.DeletedWorld{ID: "other", Name: "Other", Snapshots: snapshotsCase().Snapshots[1:]}, Bytes: 1_000}}}},
		{"deleted bulk name error", "todd", 400, DeletedBulkPage{ForGood: true, ConfirmName: "base", ConfirmError: i18n.M("worlds.delete.wrong_name", "name", "Base"),
			Items: []DeletedBulkItem{{World: world.DeletedWorld{ID: "base", Name: "Base", Snapshots: snapshotsCase().Snapshots[:1]}}}}},
		{"deleted bulk count error", "todd", 400, DeletedBulkPage{ForGood: true, ConfirmCount: "3", ConfirmError: i18n.M("worlds.deleted.bulk.forgood.wrong_count", "count", 2),
			Items: []DeletedBulkItem{{World: world.DeletedWorld{ID: "base", Name: "Base", Snapshots: snapshotsCase().Snapshots[:1]}},
				{World: world.DeletedWorld{ID: "other", Name: "Other", Snapshots: snapshotsCase().Snapshots[1:]}}}}},
		{"deleted bulk none ticked", "todd", 400, DeletedBulkPage{Error: i18n.M("worlds.deleted.bulk.nothing_ticked")}},
		{"restore deleted", "todd", 200, RestorePage{WorldID: "base", WorldName: longName, Snapshot: snapshotsCase().Snapshots[0], Deleted: true}},
		{"import empty", "todd", 200, ImportPage{InboxDir: "/data/import", Folder: ImportForm{IDPrefix: "folder"}, Upload: ImportForm{IDPrefix: "upload"}}},
		{"import errors", "todd", 400, ImportPage{InboxDir: "/data/import",
			Inbox:  []world.InboxFolder{{Name: longName, Saves: 1, Bytes: 10}, {Name: "b", Saves: 2, HasMods: true}},
			Folder: ImportForm{IDPrefix: "folder", Source: "b", SourceError: msgNoFolder(), NameError: msgNameEmpty(), VersionError: msgBadGameVersion()},
			Upload: ImportForm{IDPrefix: "upload"}}},
		{"import upload errors", "todd", 400, ImportPage{InboxDir: "/data/import", Folder: ImportForm{IDPrefix: "folder"},
			Upload: ImportForm{IDPrefix: "upload", SourceError: i18n.M("worlds.upload.not_zip"), NameError: msgNameEmpty(), VersionError: msgBadGameVersion()}}},
		{"generate empty", "todd", 200, GeneratePage{Form: generateCase(nil)}},
		{"new map loading", "todd", 200, NewMapPage{World: world.Summary{ID: "w1", Name: "W", Unfinished: true}, Loading: true}},
		{"new map refused", "todd", 409, NewMapPage{World: world.Summary{ID: "w1", Name: "W"}, Why: i18n.M("newmap.why.made")}},
		{"new map form", "todd", 200, NewMapPage{World: world.Summary{ID: "w1", Name: "W", Unfinished: true}, CanPreview: true, Gone: []string{"fake-ore"},
			Builtin: i18n.M("newmap.builtin.failed"), Form: NewMapForm{MapForm: generateCase(nil).MapForm, ID: "w1", Name: "W", Version: "2.0.77"}}},
		{"generate errors", "todd", 400, GeneratePage{Form: generateCase(func(f *GenerateForm) {
			f.Name = longName
			f.NameError, f.VersionError, f.SpaceAgeError = msgNameEmpty(), msgBadGameVersion(), msgSpaceAgeOld()
			f.PresetError = i18n.M("worlds.generate.error.preset")
			f.FormError = i18n.M("worlds.generate.error.settings")
		})}},
		{"new map settings errors and warnings", "todd", 400, NewMapPage{World: world.Summary{ID: "w1", Name: "W", Unfinished: true}, Form: NewMapForm{ID: "w1", Name: "W", Version: "2.0.77", MapForm: generateCase(func(f *GenerateForm) {
			f.Preset, f.Modified, f.Tab = "death-world", true, tabEnemy
			f.MapGen.Peaceful.Checked, f.MapGen.Peaceful.Blocked = true, true
			f.MapGen.Seed.Error = i18n.M("mapgen.err.seed", "max", "4294967295")
			f.SettingsProblems = []Problem{{FieldID: mgSeedID, Message: f.MapGen.Seed.Error}}
			f.Reasons = []AchReason{{Key: "mapgen.achievement.not_in_peaceful_mode", Msg: achievementMsgs["mapgen.achievement.not_in_peaceful_mode"], Active: true}}
		}).MapForm}}},
		{"new map untested layout", "todd", 200, NewMapPage{World: world.Summary{ID: "w1", Name: "W", Unfinished: true}, Form: NewMapForm{ID: "w1", Name: "W", Version: "2.1.15", MapForm: generateCase(func(f *GenerateForm) {
			f.Version, f.Line, f.MapKey, f.Presets = "2.1.15", "2.1", "2.1|1", mapgen.Presets("2.1")
			f.cat = mapgen.Builtin("2.1", true)
			f.fill("2.1.15", nil)
		}).MapForm}}},
		{"clone with save", "todd", 200, ClonePage{World: world.Summary{ID: "base", Name: longName, GameVersion: "2.0.77", SpaceAge: true},
			Name: longName + " (copy)", Choice: cloneKeep, SaveName: "autosave_3.zip", SaveTime: time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC), RunningNote: true}},
		{"clone fresh only errors", "todd", 400, ClonePage{World: world.Summary{ID: "base", Name: "Base", GameVersion: "1.1.110"},
			Name: "", Choice: cloneFresh, FreshOnlyWhy: i18n.M("worlds.clone.no_save"), NameError: msgNameEmpty(),
			Error: msgBusy(), ErrorBusy: true}},
		{"world file preview", "todd", 200, WorldFilePage{Staged: world.PrefixWorldFile + "0123456789abcdef", Name: longName, Download: true,
			Info: world.WorldFileInfo{Name: longName, GameVersion: "2.0.77", SpaceAge: true, Saves: 3, ModFiles: 12, Bytes: 2_100_000_000,
				LoadSave: longName + ".zip", ForemanVersion: "1.4.0", GamePasswordSet: true}}},
		{"world file preview errors", "todd", 507, WorldFilePage{Staged: world.PrefixWorldFile + "0123456789abcdef", Name: "", ImageHere: true,
			NameError: msgNameEmpty(), Error: i18n.M("worlds.error.nospace", "need", "3 GB", "reserve", "2 GB", "free", "1 GB"),
			Info: world.WorldFileInfo{GameVersion: "2.1.24", Saves: 1}}},
		{"chat", "todd", 200, ChatPage{}},
		{"notifications", "todd", 200, NotificationsPage{}},
		{"notifications no key", "todd", 200, NotificationsPage{NoKey: true}},
		{"notifications list", "todd", 200, NotificationsPage{Done: i18n.M("notify.done.added", "preset", i18n.M("notify.preset.discord"), "host", "discord.com"), Hooks: []WebhookView{
			{ID: 1, Preset: i18n.M("notify.preset.discord"), Host: "discord.com", LangTag: "en", LangName: "English", AllOn: true},
			{ID: 2, Preset: i18n.M("notify.preset.ntfy"), Host: "ntfy.lan", LangTag: "de", LangName: "Deutsch", EventList: []string{"Crash", "Low disk"}, Plain: true},
			{ID: 3, Preset: i18n.M("notify.preset.generic"), Host: "hooks.example.org", LangTag: "fr", LangName: "Français", AllOn: true, Unreadable: true},
		}}},
		{"notification add", "todd", 200, formPage(notify.Discord, defaultEvents(), "en")},
		{"notification add refused", "todd", 400, func() WebhookFormPage {
			p := formPage("", map[notify.Event]bool{}, "xx")
			p.PresetError, p.URLError, p.EventsError, p.LangError = i18n.M("notify.preset.invalid"), i18n.M("notify.url.scheme"), i18n.M("notify.events.none"), i18n.M("notify.lang.invalid")
			return p
		}()},
		{"notification edit plain", "todd", 200, func() WebhookFormPage {
			p := formPage(notify.Ntfy, defaultEvents(), "de")
			p.Edit, p.ID, p.Kept = true, 2, WebhookView{ID: 2, Preset: i18n.M("notify.preset.ntfy"), Host: "ntfy.lan", Plain: true}
			return p
		}()},
		{"notification edit unreadable", "todd", 400, func() WebhookFormPage {
			p := formPage(notify.Generic, defaultEvents(), "fr")
			p.Edit, p.ID, p.Kept = true, 3, WebhookView{ID: 3, Preset: i18n.M("notify.preset.generic"), Host: longName, Unreadable: true}
			p.URLError = i18n.M("notify.url.missing")
			return p
		}()},
		{"notification delete", "todd", 200, WebhookDeletePage{Hook: WebhookView{ID: 1, Preset: i18n.M("notify.preset.discord"), Host: "discord.com"}}},
		{"public mods none", "", 200, PublicModsPage{}},
		{"public mods listed", "", 200, PublicModsPage{PublicModsData{PortalUnchecked: true, Worlds: []PublicWorld{{
			ID: "w", Name: longName, GameVersion: "2.0.72", AllPath: PublicModsAllPath("w"), Mods: []PublicMod{
				{Name: "a", Title: longName, Version: "1.0.0", DownloadPath: PublicModFilePath("w", "a_1.0.0.zip"), NotOnPortal: true, Hidden: true},
				{Name: "b", Version: "2.0.0", Folder: true},
			}}}}}},
		{"general", "todd", 200, generalTestPage(GeneralPage{})},
		{"general saved with a trim", "todd", 200, generalTestPage(GeneralPage{Saved: true, Trims: true, Trim: trimCount{Snapshots: 1, Worlds: 1}})},
		{"general errors", "todd", 400, generalTestPage(GeneralPage{SnapshotRetention: GeneralField{Value: "0", Error: settingSnapshotRetention.rangeMsg()},
			ModUpload: GeneralField{Value: "x", Error: settingModUpload.rangeMsg()}})},
		{"general confirm", "todd", 200, GeneralConfirmPage{Trim: trimCount{Snapshots: 3, Worlds: 2}, Hidden: []GeneralHidden{{Name: "snapshot_retention", Value: "2"}},
			Changes: []GeneralChange{{Label: i18n.M(settingSnapshotRetention.Label), From: 10, To: 2}}}},
		{"public mods settings off", "todd", 200, PublicModsSettingsPage{}},
		{"public mods settings on", "todd", 200, PublicModsSettingsPage{On: true, Done: PublicModsOn}},
		{"api tokens empty", "todd", 200, APITokensPage{Admin: true, Form: TokenForm{Scope: "read"}}},
		{"api tokens listed", "todd", 200, APITokensPage{Admin: true, MCPOn: true,
			Mine: []TokenRow{{ID: 1, Owner: "todd", Name: "Claude", Scope: "operate", State: auth.TokenWorking, Mine: true}},
			All:  []TokenRow{{ID: 1, Owner: "todd", Name: "Claude", Scope: "operate", State: auth.TokenWorking, Mine: true}, {ID: 2, Owner: "bob", Name: "Old", Scope: "admin", State: auth.TokenRevoked}},
			Form: TokenForm{Name: "a[b]", Scope: "admin", NameError: i18n.M("apitokens.create.name.taken")}}},
		{"api tokens used", "todd", 200, APITokensPage{Form: TokenForm{Scope: "read"}, Mine: []TokenRow{{ID: 3, Owner: "todd", Name: "Used", Scope: "read", State: auth.TokenWorking, Mine: true, LastUsed: time.Date(2026, 11, 2, 9, 7, 30, 0, time.UTC)}}}},
		{"api tokens forced off", "todd", 200, APITokensPage{MCPForced: true, Done: tokenDoneRevoked, DoneName: "Claude", Form: TokenForm{Scope: "read"}}},
		{"api token created", "todd", 200, APITokenCreatedPage{Token: TokenRow{ID: 1, Name: "Claude", Scope: "read", State: auth.TokenWorking}, Secret: "fmn_x", Endpoint: "https://f.example/mcp"}},
		{"api token revoke", "todd", 200, APITokenRevokePage{Token: TokenRow{ID: 1, Owner: "bob", Name: "Claude", Scope: "read", State: auth.TokenExpired}}},
		{"users", "todd", 200, UsersPage{MyKind: SignInPassword, MinLength: 12, Done: userDoneDeleted, Users: []UserRow{
			{ID: 1, Username: "todd", Kind: SignInPassword, Me: true}, {ID: 2, Username: "carol", Kind: SignInOIDC}, {ID: 3, Username: "dave", Kind: SignInProxy}, {ID: 4, Username: "erin", Kind: SignInPassword, Blocked: true}}}},
		{"users errors", "todd", 401, UsersPage{MyKind: SignInPassword, MinLength: 12, Error: i18n.M("users.password.limited"),
			Form: PasswordForm{CurrentError: i18n.M("users.password.current.wrong"), NewError: i18n.M("users.password.new.short", "count", 12), ConfirmError: i18n.M("users.password.confirm.mismatch")}}},
		{"users oidc", "carol", 200, UsersPage{MyKind: SignInOIDC, Done: userDonePassword}},
		{"users proxy", "dave", 200, UsersPage{MyKind: SignInProxy}},
		{"user delete", "todd", 200, UserDeletePage{User: UserRow{ID: 3, Username: "dave", Kind: SignInProxy}, Tokens: 2}},
		{"user delete oidc", "todd", 200, UserDeletePage{User: UserRow{ID: 2, Username: "carol", Kind: SignInOIDC}}},
		{"user rename", "todd", 200, UserRenamePage{User: UserRow{ID: 2, Username: "carol", Kind: SignInPassword}, Name: "carol"}},
		{"user rename taken", "todd", 422, UserRenamePage{User: UserRow{ID: 2, Username: "carol", Kind: SignInPassword}, Name: "dave", NameError: i18n.M("users.rename.taken")}},
		{"user reset", "todd", 200, UserResetPage{User: UserRow{ID: 2, Username: "carol", Kind: SignInPassword}}},
		{"user reset done", "todd", 200, UserResetDonePage{User: UserRow{ID: 2, Username: "carol", Kind: SignInPassword}, Password: "example-password"}},
		{"user block", "todd", 200, UserBlockPage{User: UserRow{ID: 2, Username: "carol", Kind: SignInOIDC}}},
		{"audit log empty", "todd", 200, AuditLogPage{}},
		{"audit log filtered", "todd", 200, AuditLogPage{Filtered: true, Older: "/settings/audit-log?before=1.2",
			Users:   []AuditOption{{Value: "todd", Label: "todd", Selected: true}},
			Actions: []AuditOption{{Value: "start", Word: i18n.M("audit.action.start")}, {Value: "odd", Label: "odd"}},
			Worlds:  []AuditOption{{Value: "gone", Word: i18n.M("audit.world.deleted", "world", "gone")}},
			Rows: []AuditRow{
				{ID: 2, Time: time.Date(2026, 11, 2, 9, 7, 30, 0, time.UTC), User: "todd", Token: "Claude", Action: "start", Word: i18n.M("audit.action.start"), WorldID: "base", WorldName: "Base", WorldKnown: true, Detail: "<b>x</b>"},
				{ID: 1, Time: time.Date(2026, 11, 2, 9, 7, 0, 0, time.UTC), User: "system", Action: "odd", WorldID: "gone"},
			}}},
		{"schedule", "todd", 200, SchedulePage{Clock: "04:00", Zone: "UTC", Limit: "1"}.withZones()},
		{"schedule on", "todd", 200, SchedulePage{On: true, Next: time.Date(2026, 11, 13, 4, 0, 0, 0, time.UTC), SavedClock: "04:00", SavedZone: "Europe/London",
			Enabled: true, Clock: "04:00", Zone: "Europe/London", Limit: "1", Saved: true}.withZones()},
		{"schedule saved off", "todd", 200, SchedulePage{Clock: "04:00", Zone: "UTC", Limit: "1", Saved: true}.withZones()},
		{"schedule errors", "todd", 400, SchedulePage{Enabled: true, Clock: "25:00", Zone: "Mars", Limit: "x",
			ClockError: i18n.M("schedule.time.error"), ZoneError: i18n.M("schedule.zone.error"), LimitError: i18n.M("schedule.limit.error", "max", 12)}.withZones()},
		{"about", "todd", 200, AboutPage{Info: aboutOf("")}},
		{"account none", "todd", 200, AccountPage{Source: factorioaccount.None, CanStore: true}},
		{"account stored", "todd", 200, AccountPage{Source: factorioaccount.Stored, CanStore: true, UpdatedAt: time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC),
			UpdatedBy: longName, Return: "/worlds/base/mods", Done: i18n.M("account.done.saved")}},
		{"account env", "todd", 200, AccountPage{Source: factorioaccount.Env}},
		{"account remove", "todd", 200, AccountRemovePage{Return: "/worlds"}},
		{"account unreadable", "todd", 200, AccountPage{Source: factorioaccount.Unreadable, CanStore: true}},
		{"account no key", "todd", 200, AccountPage{Source: factorioaccount.None}},
		{"account unreadable without a key", "todd", 200, AccountPage{Source: factorioaccount.Unreadable}},
		{"account errors", "todd", 400, AccountPage{Source: factorioaccount.None, CanStore: true,
			UsernameError: i18n.M("account.username.missing"), TokenError: i18n.M("account.token.missing")}},
		{"account refused without a key", "todd", 409, AccountPage{Source: factorioaccount.None, Return: "/worlds/base/mods",
			Error: i18n.M("account.error.nokey")}},
		{"signed out", "", 200, SignedOutPage{}},
		{"sign in empty", "", 200, SignInPage{}},
		{"sign in with single sign-on only", "", 200, SignInPage{SignInMethods: SignInMethods{OIDC: true, NoLocal: true}, Next: "/worlds"}},
		{"sign in with both", "", 200, SignInPage{SignInMethods: SignInMethods{OIDC: true}, Next: "/worlds"}},
		{"sign in with both and an error", "", 401, SignInPage{SignInMethods: SignInMethods{OIDC: true}, Username: longName, PasswordError: i18n.M("accounts.signin.bad")}},
		{"signed out with single sign-on only", "", 200, SignedOutPage{SignInMethods{OIDC: true, NoLocal: true}}},
		{"signed out with both", "", 200, SignedOutPage{SignInMethods{OIDC: true}}},
		{"sign in one error", "", 401, SignInPage{Username: "todd",
			PasswordError: i18n.M("accounts.signin.bad")}},
		{"sign in two errors", "", 400, SignInPage{UsernameError: i18n.M("accounts.signin.username.missing"), PasswordError: i18n.M("accounts.signin.password.missing")}},
		{"sign in rate limited", "", 429, SignInPage{Username: longName, RateLimited: true, RetryAfter: 14*time.Minute + time.Second}},
		{"setup empty", "", 200, SetupPage{}},
		{"setup with hint", "", 200, SetupPage{MinPasswordLength: 12}},
		{"setup all errors", "", 400, SetupPage{Username: longName, MinPasswordLength: 12, //nolint:gosec // error wording, not a credential
			UsernameError: i18n.M("accounts.username.missing"), PasswordError: i18n.M("accounts.setup.password.short", "count", 12),
			ConfirmError: i18n.M("accounts.setup.confirm.mismatch")}},
		{"error 403", "todd", 403, ErrorPage{Status: 403}},
		{"error 404", "", 404, ErrorPage{Status: 404}},
		{"error 500", "", 500, ErrorPage{Status: 500}},
		{"error other with detail", "", 400, ErrorPage{Status: 400, Detail: i18n.M("worlds.upload.bad_name")}},
		{"server no world", "todd", 200, ServerPage{}},
		{"server running", "todd", 200, serverCase(game.StateRunning, func(p *ServerPage) {
			p.Status.Uptime, p.Status.StartedAt = 3*time.Hour+12*time.Minute, time.Date(2026, 11, 3, 11, 0, 0, 0, time.UTC)
			p.Status.Save, p.Status.HaveUsage, p.Status.CPUPercent, p.Status.MemoryBytes = longName, true, 12.5, 1_500_000_000
			p.PlayersKnown = true
			p.Players = []game.Player{{Name: longName, Joined: time.Date(2026, 11, 3, 13, 0, 0, 0, time.UTC), Duration: 85 * time.Minute}, {Name: "bob"}}
		})},
		{"server starting", "todd", 200, serverCase(game.StateStarting, func(p *ServerPage) {
			p.Status.Operation = &game.Operation{Action: game.AuditStart, Steps: []game.Step{
				{Name: game.StepCheck, State: game.StepDone}, {Name: game.StepSnapshot, State: game.StepSkipped},
				{Name: game.StepLoad, State: game.StepProgress}, {Name: game.StepRCON, State: game.StepWaiting}}}
		})},
		{"server refused by the check", "todd", 200, serverCase(game.StateStopped, func(p *ServerPage) {
			err := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{
				{Kind: world.ProblemModMissing, Text: longName, StartAnyway: true}}}}
			p.Status.Operation = &game.Operation{Action: game.AuditStart, Done: true, Error: err.Error(), Steps: []game.Step{
				{Name: game.StepCheck, State: game.StepFailed}, {Name: game.StepLoad, State: game.StepWaiting}}}
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: err}, true
		})},
		{"server restart refused by the check", "todd", 200, serverCase(game.StateRunning, func(p *ServerPage) {
			err := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{
				{Kind: world.ProblemModMissing, Text: longName, Mods: []string{longName}, StartAnyway: true}}}}
			p.Status.Operation = &game.Operation{Action: game.AuditRestart, Done: true, Error: err.Error(), Steps: []game.Step{
				{Name: game.StepCheck, State: game.StepFailed}, {Name: game.StepLoad, State: game.StepWaiting}}}
			p.Result, p.HaveResult = actionResult{Action: game.AuditRestart, Err: err}, true
		})},
		{"server switch refused by the check", "todd", 200, serverCase(game.StateRunning, func(p *ServerPage) {
			err := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{
				{Kind: world.ProblemModDisabled, Text: longName, StartAnyway: true}}}}
			p.Result, p.HaveResult = actionResult{Action: game.AuditSwitch, Err: err, Target: "other"}, true
			p.WorldNames = map[string]string{"other": longName}
		})},
		{"server plain refusal", "todd", 200, serverCase(game.StateStopped, func(p *ServerPage) {
			err := &game.PrecheckError{Check: world.PreCheck{Problems: []world.Problem{
				{Kind: world.ProblemSaveNewer, Text: longName}}}}
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: err}, true
		})},
		{"server image missing", "todd", 200, serverCase(game.StateStopped, func(p *ServerPage) {
			p.Status.Download = &game.Operation{Action: game.AuditImageDownload, Done: true, Error: "no route to registry",
				Steps: []game.Step{{Name: game.StepDownload, State: game.StepFailed}}}
			p.Result, p.HaveResult = actionResult{Action: game.AuditStart, Err: game.ErrImageMissing}, true
		})},
		{"server crash-looping", "todd", 200, serverCase(game.StateCrashLooping, func(p *ServerPage) {
			p.Status.CrashReason = ". Factorio said: " + longName
		})},
		{"server crashed", "todd", 200, serverCase(game.StateCrashed, func(p *ServerPage) {
			p.Status.LastCrash = time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC)
		})},
		{"server unknown", "todd", 200, serverCase(game.StateUnknown, func(p *ServerPage) {
			p.Status.Reason = "Foreman cannot reach Docker: " + longName
		})},
		{"server restored", "todd", 200, serverCase(game.StateRunning, func(p *ServerPage) {
			p.Result, p.HaveResult = actionResult{Action: game.AuditRestore, Restored: "a", Undo: "b"}, true
		})},
		{"server players with actions", "todd", 200, liveOpsCase(func(p *ServerPage) {
			p.PlayerResult = &PlayerResult{WorldID: "base", WorldName: longName, Action: game.PlayerPromote, Name: "alice", Return: PathServer}
		})},
		{"server player action failed", "todd", 200, liveOpsCase(func(p *ServerPage) {
			p.PlayerResult = &PlayerResult{WorldID: "base", WorldName: longName, Action: game.PlayerKick, Name: "alice",
				Error: i18n.M("players.error.refused", "name", "alice", "world", longName), Reply: "Player not found."}
		})},
		{"server scheduled restart waiting", "todd", 200, liveOpsCase(func(p *ServerPage) {
			p.Schedule.Phase, p.Schedule.WorldID, p.Schedule.Until = schedule.PhaseWaiting, "base", scheduleNow.Add(time.Hour)
			p.Schedule.Joined, p.Schedule.Unasked = "alice", true
		})},
		{"server scheduled restart skipped", "todd", 200, serverCase(game.StateRunning, func(p *ServerPage) {
			p.Schedule = schedule.State{Next: scheduleNow.Add(24 * time.Hour), Phase: schedule.PhaseSkipped, WorldID: "base", SkippedAt: scheduleNow, Reason: schedule.SkipAdmin}
		})},
		{"server scheduled restart countdown", "todd", 200, serverCase(game.StateStopping, func(p *ServerPage) {
			p.Schedule = schedule.State{Next: scheduleNow.Add(24 * time.Hour), Phase: schedule.PhaseCountdown, WorldID: "base", CountdownEnds: scheduleNow.Add(time.Minute)}
			p.Status.Operation = &game.Operation{Action: game.AuditRestart, Steps: []game.Step{
				{Name: game.StepWarn, State: game.StepProgress, Until: scheduleNow.Add(time.Minute)}, {Name: game.StepSave, State: game.StepWaiting}}}
		})},
		{"server crashed out of memory", "todd", 200, serverCase(game.StateCrashed, func(p *ServerPage) {
			p.Status.LastCrash, p.Status.Crash = scheduleNow, game.LoadReason{Kind: crashreasons.OutOfMemory}
			p.Status.LowDisk, p.Status.FreeBytes = true, 3_140_000_000
		})},
		{"stop", "todd", 200, StopPage{World: world.Summary{ID: "base", Name: longName}, CountdownForm: CountdownForm{Countdown: "60"}}},
		{"kick confirm", "todd", 200, PlayerActionPage{World: world.Summary{ID: "base", Name: longName}, Action: game.PlayerKick, Name: "Alice", Online: true}},
		{"kick player gone", "todd", 200, PlayerActionPage{World: world.Summary{ID: "base", Name: "Base"}, Action: game.PlayerKick, Name: "Alice", Gone: true}},
		{"ban reason error", "todd", 400, PlayerActionPage{World: world.Summary{ID: "base", Name: "Base"}, Action: game.PlayerBan, Name: "Alice",
			Return: "/worlds/base/settings", Reason: "x", ReasonError: i18n.M("players.error.reason", "max", 200)}},
		{"ban not running", "todd", 200, PlayerActionPage{World: world.Summary{ID: "base", Name: "Base"}, Action: game.PlayerBan, Name: "Alice",
			Error: i18n.M("players.error.not_running", "world", "Base")}},
		{"restart countdown error", "todd", 400, StopPage{World: world.Summary{ID: "base", Name: "Base"}, Restart: true,
			CountdownForm: CountdownForm{Countdown: "-1", CountdownError: i18n.M("server.countdown.invalid", "max", 600)}}},
		{"switch running", "todd", 200, SwitchPage{From: world.Summary{ID: "base", Name: longName}, To: world.Summary{ID: "other", Name: longName},
			Plan: game.SwitchPlan{Running: true}, CountdownForm: CountdownForm{Countdown: "60"}}},
		{"switch with a download and problems", "todd", 200, SwitchPage{From: world.Summary{ID: "base", Name: "Base"}, To: world.Summary{ID: "other", Name: "Other"},
			Plan: game.SwitchPlan{Running: true, Download: true, Image: "factoriotools/factorio:2.0.76",
				Check: world.PreCheck{Problems: []world.Problem{{Kind: world.ProblemModMissing, Text: "Mod a is missing.", StartAnyway: true}}}},
			ImageSize: 345678901, Lead: i18n.M("server.switch.problems_lead", "world", "Other"), CheckProblems: []i18n.Msg{i18n.M("server.problem.other", "text", "Mod a is missing.")},
			CountdownForm: CountdownForm{Countdown: "60"}}},
		{"switch stopped", "todd", 200, SwitchPage{From: world.Summary{ID: "base", Name: "Base"}, To: world.Summary{ID: "other", Name: "Other"}}},
		{"switch countdown error", "todd", 400, SwitchPage{From: world.Summary{ID: "base", Name: "Base"}, To: world.Summary{ID: "other", Name: "Other"},
			Plan: game.SwitchPlan{Running: true}, CountdownForm: CountdownForm{Countdown: "x", CountdownError: i18n.M("server.countdown.invalid", "max", 600)}}},
		{"switch refused", "todd", 409, SwitchPage{From: world.Summary{ID: "base", Name: "Base"}, To: world.Summary{ID: "other", Name: "Other"},
			Refusal: i18n.M("server.error.switch_same")}},
		{"force stop", "todd", 200, ForceStopPage{World: world.Summary{ID: "base", Name: longName,
			LastPlayed: time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC)}}},
		{"restore running", "todd", 200, RestorePage{WorldID: "base", WorldName: longName, Snapshot: snapshotsCase().Snapshots[0],
			Running: true, CountdownForm: CountdownForm{Countdown: "60"}}},
		{"restore countdown error", "todd", 400, RestorePage{WorldID: "base", WorldName: "Base", Snapshot: snapshotsCase().Snapshots[0],
			Running: true, CountdownForm: CountdownForm{Countdown: "x", CountdownError: i18n.M("server.countdown.invalid", "max", 600)}}},
		{"console no world", "todd", 200, ConsolePage{}},
		{"console empty", "todd", 200, ConsolePage{World: world.Summary{ID: "base", Name: longName}, HasWorld: true}},
		{"console log and history", "todd", 200, ConsolePage{World: world.Summary{ID: "base", Name: "Base"}, HasWorld: true,
			Lines: []string{"2026-11-03 10:00:00 [JOIN] alice joined the game", longName},
			History: []consoleEntry{{Command: "/players online", Reply: "Online players (1):\n  alice (online)\n"},
				{Command: longName, Reply: longName, Cut: true},
				{Command: "/server-save", Last: true}}}},
		{"console command refused", "todd", 400, ConsolePage{World: world.Summary{ID: "base", Name: "Base"}, HasWorld: true,
			Command: "/c game.print(1)", CommandError: i18n.M("server.console.error.long", "max", 1000)}},
		{"console not running", "todd", 409, ConsolePage{World: world.Summary{ID: "base", Name: "Base"}, HasWorld: true,
			Failure: i18n.M("server.console.not_running")}},
		{"world update offers", "todd", 200, WorldPage{World: world.Summary{ID: "base", Name: longName, GameVersion: "2.1.24", Active: true},
			Name: longName, ReleasesPath: "/worlds/base/releases",
			Rollback: &RollbackOffer{Snapshot: snapshotsCase().Snapshots[0], Version: "2.0.77", Path: "/worlds/base/rollback"}}},
		{"world update not active", "todd", 200, WorldPage{World: world.Summary{ID: "other", Name: "Other", GameVersion: "2.0.77"},
			Name: "Other", ReleasesPath: "/worlds/other/releases"}},
		{"versions", "todd", 200, VersionPicker{}},
		{"update stopped", "todd", 200, UpdatePage{World: world.Summary{ID: "base", Name: longName, GameVersion: "2.0.77", Active: true}}},
		{"update running", "todd", 200, UpdatePage{World: world.Summary{ID: "base", Name: "Base", GameVersion: "2.0.77", Active: true},
			Target: "2.1.24", Running: true, CountdownForm: CountdownForm{Countdown: "60"}}},
		{"update errors", "todd", 400, UpdatePage{World: world.Summary{ID: "base", Name: "Base", GameVersion: "2.0.77", Active: true},
			Target: "2.0.70", VersionError: i18n.M("server.error.version_not_newer"), Running: true,
			CountdownForm: CountdownForm{Countdown: "x", CountdownError: i18n.M("server.countdown.invalid", "max", 600)}}},
		{"update refused", "todd", 409, UpdatePage{World: world.Summary{ID: "base", Name: "Base", GameVersion: "2.0.77", Active: true},
			Target: "2.1.24", Refusal: i18n.M("server.error.version_unsupported")}},
		{"rollback stopped", "todd", 200, RollbackPage{World: world.Summary{ID: "base", Name: longName, GameVersion: "2.1.24"},
			Snapshot: snapshotsCase().Snapshots[0], Version: "2.0.77"}},
		{"rollback running", "todd", 200, RollbackPage{World: world.Summary{ID: "base", Name: "Base", GameVersion: "2.1.24"},
			Snapshot: snapshotsCase().Snapshots[0], Version: "2.0.77", Running: true, CountdownForm: CountdownForm{Countdown: "60"},
			Error: i18n.M("server.error.image_missing")}},
		{"settings form", "todd", 200, settingsFormCase(false)},
		{"settings form errors", "todd", 400, settingsFormCase(true)},
		{"settings raw", "todd", 200, settingsRawCase(false)},
		{"settings raw errors", "todd", 400, settingsRawCase(true)},
		{"settings preview", "todd", 200, settingsPreviewCase()},
		{"settings nothing changed", "todd", 200, SettingsPreviewPage{WorldID: "base", WorldName: longName}},
		{"settings promoted with undo", "todd", 200, settingsPlayerCase(game.PlayerPromote, false)},
		{"settings demoted with undo", "todd", 200, settingsPlayerCase(game.PlayerDemote, false)},
		{"settings banned with unban", "todd", 200, settingsPlayerCase(game.PlayerBan, false)},
		{"settings unbanned with undo", "todd", 200, settingsPlayerCase(game.PlayerUnban, false)},
		{"settings whitelist added", "todd", 200, settingsPlayerCase(game.PlayerWhitelistAdd, false)},
		{"settings whitelist removed", "todd", 200, settingsPlayerCase(game.PlayerWhitelistRemove, false)},
		{"settings kicked", "todd", 200, settingsPlayerCase(game.PlayerKick, false)},
		{"settings unban refused", "todd", 200, settingsPlayerCase(game.PlayerUnban, true)},
	}, append(append(modPageCases(), modSettingsPageCases()...), flowModSettingsPageCases()...)...)
}

// The version fragments render each of their states (SPEC 10.2, 10.7).
func TestVersionFragments(t *testing.T) {
	r := newTestRenderer(t)
	cases := []struct {
		name string
		page Page
		frag string
		want []string
	}{
		{"list", VersionPicker{Versions: []string{"2.1.24", "2.0.77", "2.0.76"}, Stable: "2.0.77", Experimental: "2.1.24"},
			"version-list", []string{`<option value="2.1.24">2.1.24 (experimental)</option>`, `<option value="2.0.77">2.0.77 (stable)</option>`, `<option value="2.0.76">2.0.76</option>`}},
		{"list unreachable", VersionPicker{Unreachable: true}, "version-list", []string{`<option value="" disabled data-unreachable>Docker Hub cannot be reached; type a version below</option>`}},
		{"notice newer", ReleaseNotice{Current: "2.0.76", Stable: "2.0.77", Experimental: "2.1.24", UpdatePath: "/worlds/base/update",
			ChangelogURL: "https://wiki.factorio.com/Version_history/2.1.0"}, "release-notice",
			[]string{"stable <code>2.0.77</code>", "experimental <code>2.1.24</code>", `href="https://wiki.factorio.com/Version_history/2.1.0"`, `href="/worlds/base/update"`}},
		{"notice no image", ReleaseNotice{Current: "2.0.77", Experimental: "2.1.25"}, "release-notice",
			[]string{"No image yet"}},
		{"notice unreachable", ReleaseNotice{Current: "2.0.77", Unreachable: true}, "release-notice",
			[]string{"Docker Hub cannot be reached"}},
		{"notice newest", ReleaseNotice{Current: "2.1.24"}, "release-notice", []string{"newest Factorio release"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var b strings.Builder
			if err := r.Fragment(&b, i18n.English, c.page, c.frag); err != nil {
				t.Fatal(err)
			}
			if c.want == nil && strings.TrimSpace(b.String()) != "" {
				t.Errorf("want empty, got %q", b.String())
			}
			for _, w := range c.want {
				if !strings.Contains(b.String(), w) {
					t.Errorf("missing %q in %q", w, b.String())
				}
			}
		})
	}
}

// generateCase is the Generate form as first offered, with edit applied.
func generateCase(edit func(*GenerateForm)) GenerateForm {
	f := GenerateForm{Version: "2.0.77", DefaultVersion: "2.0.77", SpaceAge: true, Download: true,
		Preset: "default", Presets: mapgen.Presets("2.0"), Line: "2.0", MapKey: "2.0|1", Tab: tabResources}
	f.cat = mapgen.Builtin("2.0", true)
	f.fill("2.0.77", &MapGenText{Value: "42"})
	if edit != nil {
		edit(&f)
	}
	return f
}

// serverCase is the server page for an active world in state s.
func serverCase(s game.State, edit func(*ServerPage)) ServerPage {
	p := ServerPage{World: world.Summary{ID: "base", Name: longName, GameVersion: "2.1.24", Active: true}, HasWorld: true,
		Status: game.Status{World: "base", State: s}}
	edit(&p)
	return p
}

// scheduleNow is a fixed time for the restart schedule's cases.
var scheduleNow = time.Date(2026, 11, 12, 4, 0, 0, 0, time.UTC)

// liveOpsCase is a running server page with players on, the lists known,
// the whitelist kept, the schedule on and the disk low (Epic 9).
func liveOpsCase(edit func(*ServerPage)) ServerPage {
	return serverCase(game.StateRunning, func(p *ServerPage) {
		p.Status.StartedAt, p.Status.Uptime = scheduleNow.Add(-time.Hour), time.Hour
		p.Status.LowDisk, p.Status.FreeBytes = true, 3_140_000_000
		p.PlayersKnown = true
		p.Players = []game.Player{{Name: "alice", Duration: time.Minute}, {Name: "Bob"}, {Name: longName}, {Name: "two words"}}
		p.Lists = PlayerLists{Admins: map[string]bool{"bob": true}, AdminsKnown: true, WhitelistKept: true, Whitelisted: map[string]bool{"alice": true}}
		p.Schedule = schedule.State{Next: scheduleNow.Add(7 * time.Hour)}
		edit(p)
	})
}

func render(t *testing.T, r *Renderer, c pageCase) (*httptest.ResponseRecorder, string) {
	t.Helper()
	return renderIn(t, r, c, i18n.English)
}

// renderIn renders c for a GET request in language loc.
func renderIn(t *testing.T, r *Renderer, c pageCase, loc i18n.Locale) (*httptest.ResponseRecorder, string) {
	t.Helper()
	rec := httptest.NewRecorder()
	if err := r.Render(rec, requestIn(loc), c.status, c.user, LiveState{}, nil, "", c.page); err != nil {
		t.Fatalf("Render: %v", err)
	}
	return rec, rec.Body.String()
}

var (
	reInput       = regexp.MustCompile(`<input\b[^>]*>`)
	reID          = regexp.MustCompile(`\bid="([^"]*)"`)
	rePlaceholder = regexp.MustCompile(`\bplaceholder="([^"]*)"`)
	reDescribed   = regexp.MustCompile(`aria-describedby="([^"]*)"`)
	reHrefAnchor  = regexp.MustCompile(`href="#([^"]*)"`)
	reTitle       = regexp.MustCompile(`<title>([^<]+)</title>`)
)

// Every page renders and meets the document rules every screen shares
// (SPEC 17.1, DESIGN 2 and 7.2), in every language (SPEC 22.1).
func TestEveryPageRenders(t *testing.T) {
	r := newTestRenderer(t)
	for _, l := range i18n.Languages {
		for _, c := range pageCases() {
			t.Run(string(l.Tag)+"/"+c.name, func(t *testing.T) { checkPage(t, r, c, l.Tag) })
		}
	}
}

func checkPage(t *testing.T, r *Renderer, c pageCase, loc i18n.Locale) {
	t.Helper()
	rec, body := renderIn(t, r, c, loc)

	if rec.Code != c.status {
		t.Errorf("status %d, want %d", rec.Code, c.status)
	}
	if got := rec.Header().Get("Content-Type"); got != "text/html; charset=utf-8" {
		t.Errorf("Content-Type %q", got)
	}
	// A public page keeps the no-cache its route sets (SPEC 14.18).
	if _, public := c.page.(publicPage); !public && rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control %q", rec.Header().Get("Cache-Control"))
	}
	if !strings.HasPrefix(body, "<!doctype html>") {
		t.Errorf("body does not start with a doctype: %.40q", body)
	}
	if !strings.Contains(body, `<html lang="`+loc.String()+`">`) {
		t.Error("no lang on html")
	}
	if m := reTitle.FindAllStringSubmatch(body, -1); len(m) != 1 || strings.TrimSpace(m[0][1]) == "" {
		t.Errorf("want one non-empty title, got %v", m)
	}
	if n := strings.Count(body, "<h1"); n != 1 {
		t.Errorf("%d h1 elements, want 1", n)
	}
	if strings.Contains(body, "<b>") {
		t.Error("user text was not escaped")
	}

	ids := map[string]int{}
	for _, m := range reID.FindAllStringSubmatch(body, -1) {
		ids[m[1]]++
	}
	for id, n := range ids {
		if n > 1 {
			t.Errorf("id %q used %d times", id, n)
		}
	}
	for _, in := range reInput.FindAllString(body, -1) {
		// Radios and checkboxes sit inside their label (DESIGN 7.2); a
		// hidden field is never shown, so has none.
		if strings.Contains(in, `type="radio"`) || strings.Contains(in, `type="checkbox"`) || strings.Contains(in, `type="hidden"`) {
			continue
		}
		m := reID.FindStringSubmatch(in)
		if m == nil {
			t.Errorf("input without id: %s", in)
			continue
		}
		if !regexp.MustCompile(`<label for="` + regexp.QuoteMeta(m[1]) + `"[ >]`).MatchString(body) {
			t.Errorf("input %q has no label", m[1])
		}
		// A placeholder may give an example, never the label (DESIGN 7.2):
		// the label above is required, and the example must not repeat it.
		if p := rePlaceholder.FindStringSubmatch(in); p != nil && strings.Contains(body, `">`+p[1]+`</label>`) {
			t.Errorf("input %q's placeholder repeats its label", m[1])
		}
	}
	for _, m := range reDescribed.FindAllStringSubmatch(body, -1) {
		for _, id := range strings.Fields(m[1]) {
			if ids[id] == 0 {
				t.Errorf("aria-describedby names missing id %q", id)
			}
		}
	}
	for _, m := range reHrefAnchor.FindAllStringSubmatch(body, -1) {
		if ids[m[1]] == 0 {
			t.Errorf("link to missing id #%s", m[1])
		}
	}
	if strings.Contains(body, "autofocus") && strings.Count(body, "autofocus") != 1 {
		t.Error("more than one autofocus")
	}

	// Sign-out is a POST form shown only when someone is signed in (DESIGN 6).
	signOut := `<form method="post" action="` + PathSignOut + `"`
	if got := strings.Contains(body, signOut); got != (c.user != "") {
		t.Errorf("sign-out form shown=%v with user %q", got, c.user)
	}
}

// Each template file has a page type, so the test above covers every one.
func TestEveryTemplateHasAPage(t *testing.T) {
	r := newTestRenderer(t)
	files, err := fs.Glob(templateFS, "templates/*.html")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		name := strings.TrimSuffix(path.Base(f), ".html")
		if name == "layout" || isPartial(name) {
			continue
		}
		if _, ok := r.base[name]; !ok {
			t.Errorf("template %s has no page type", f)
		}
	}
	covered := map[string]bool{}
	for _, c := range pageCases() {
		covered[c.page.templateName()] = true
	}
	for name := range r.base {
		if !covered[name] {
			t.Errorf("page %s has no render case", name)
		}
	}
}

func TestErrorSummary(t *testing.T) {
	r := newTestRenderer(t)
	cases := []struct {
		page    Page
		heading string
		links   []string
	}{
		{SignInPage{PasswordError: i18n.M("accounts.username.missing")}, "Fix this problem to continue", []string{"password"}},
		{SignInPage{UsernameError: i18n.M("accounts.username.missing"), PasswordError: i18n.M("accounts.setup.confirm.mismatch")}, "Fix 2 problems to continue", []string{"username", "password"}},
		{SetupPage{UsernameError: i18n.M("accounts.username.missing"), PasswordError: i18n.M("accounts.setup.confirm.mismatch"), ConfirmError: i18n.M("accounts.setup.confirm.mismatch")}, "Fix 3 problems to continue", []string{"username", "password", "confirm"}},
	}
	for _, c := range cases {
		_, body := render(t, r, pageCase{page: c.page, status: 400})
		if !strings.Contains(body, c.heading) {
			t.Errorf("%T: no heading %q", c.page, c.heading)
		}
		var got []string
		for _, m := range reHrefAnchor.FindAllStringSubmatch(body, -1) {
			if m[1] != "main" {
				got = append(got, m[1])
			}
		}
		if !slices.Equal(got, c.links) {
			t.Errorf("%T: summary links %v, want %v", c.page, got, c.links)
		}
		if !strings.Contains(body, `id="error-summary" tabindex="-1" autofocus`) {
			t.Errorf("%T: summary does not take focus", c.page)
		}
	}

	_, body := render(t, r, pageCase{page: SignInPage{}, status: 200})
	if strings.Contains(body, "error-summary") {
		t.Error("summary shown with no errors")
	}
}

// A form with errors says so first in the title, and the summary is named
// by its own content, not by aria-labelledby (WCAG 3.3.1).
func TestErrorTitleAndSummaryName(t *testing.T) {
	r := newTestRenderer(t)
	cases := []struct {
		page  Page
		title string
	}{
		{SignInPage{}, "Sign in – Foreman"},
		{SignInPage{PasswordError: i18n.M("accounts.username.missing")}, "Error: Sign in – Foreman"},
		{SignInPage{RateLimited: true}, "Error: Sign in – Foreman"},
		{SignInPage{Busy: true}, "Error: Sign in – Foreman"},
		{SetupPage{}, "Create the first admin account – Foreman"},
		{SetupPage{ConfirmError: i18n.M("accounts.username.missing")}, "Error: Create the first admin account – Foreman"},
		{ErrorPage{Status: 404}, "Page not found – Foreman"},
	}
	for _, c := range cases {
		_, body := render(t, r, pageCase{page: c.page, status: 400})
		m := reTitle.FindStringSubmatch(body)
		if m == nil || m[1] != c.title {
			t.Errorf("%T %+v: title %v, want %q", c.page, c.page, m, c.title)
		}
		if strings.Contains(body, "aria-labelledby") {
			t.Errorf("%T: aria-labelledby on the page", c.page)
		}
	}
}

// Pages must not be framed by another site (clickjacking on the sign-in form).
func TestPagesRefuseFraming(t *testing.T) {
	r := newTestRenderer(t)
	for _, c := range pageCases() {
		rec, _ := render(t, r, c)
		// The policy also limits images (SPEC 14.10); framing must stay refused.
		if got := rec.Header().Get("Content-Security-Policy"); !slices.Contains(strings.Split(got, "; "), "frame-ancestors 'none'") {
			t.Errorf("%s: Content-Security-Policy %q", c.name, got)
		}
		if got := rec.Header().Get("X-Frame-Options"); got != "DENY" {
			t.Errorf("%s: X-Frame-Options %q", c.name, got)
		}
	}
}

func TestSignInRateLimit(t *testing.T) {
	cases := []struct {
		after time.Duration
		want  string
	}{
		{0, "Too many failed sign-ins. Wait a few minutes, then try again."},
		{time.Second, "Too many failed sign-ins. Wait 1 minute, then try again."},
		{time.Minute, "Too many failed sign-ins. Wait 1 minute, then try again."},
		{14*time.Minute + time.Second, "Too many failed sign-ins. Wait 15 minutes, then try again."},
	}
	for _, c := range cases {
		if got := i18n.English.Format((SignInPage{RateLimited: true, RetryAfter: c.after}).RateLimitMessage()); got != c.want {
			t.Errorf("RateLimitMessage(%v) = %q, want %q", c.after, got, c.want)
		}
	}

	r := newTestRenderer(t)
	_, body := render(t, r, pageCase{status: 429, page: SignInPage{RateLimited: true, PasswordError: i18n.M("accounts.username.missing")}})
	if !strings.Contains(body, "Too many failed sign-ins. Wait a few minutes, then try again.") {
		t.Error("no rate-limit message")
	}
	if strings.Contains(body, "Fix this problem") {
		t.Error("rate limit should replace the field error summary")
	}
}

// A busy server is a form-level message: no field is marked invalid, and
// the message is a toast over the page, as the rate-limit one is.
func TestSignInBusyIsFormLevel(t *testing.T) {
	r := newTestRenderer(t)
	_, body := render(t, r, pageCase{status: 503, page: SignInPage{Busy: true}})
	if !strings.Contains(body, "Foreman is busy. Wait a moment and try again.") {
		t.Error("no busy message")
	}
	if strings.Contains(body, "aria-invalid") {
		t.Error("a busy page marks a field invalid")
	}
	if !strings.Contains(body, `<div class="toast toast--error" data-toast>`) {
		t.Error("busy message is not a toast")
	}
}

func TestSignInNeverEchoesPassword(t *testing.T) {
	r := newTestRenderer(t)
	_, body := render(t, r, pageCase{status: 401, page: SignInPage{Username: "todd", PasswordError: i18n.M("accounts.username.missing")}})
	for _, in := range reInput.FindAllString(body, -1) {
		if strings.Contains(in, `type="password"`) && strings.Contains(in, "value=") {
			t.Errorf("password input carries a value: %s", in)
		}
	}
	if !strings.Contains(body, `value="todd"`) {
		t.Error("username not refilled")
	}
}

func TestErrorPageCopy(t *testing.T) {
	for _, s := range []int{403, 404, 500, 418} {
		p := ErrorPage{Status: s}
		if p.Heading().IsZero() || p.Explanation().IsZero() {
			t.Errorf("status %d has no copy", s)
		}
	}
	if got := i18n.English.Format((ErrorPage{Status: 403, Detail: i18n.M("worlds.upload.bad_name")}).Explanation()); got != i18n.English.T("worlds.upload.bad_name") {
		t.Errorf("Detail not used: %q", got)
	}
}

// The vendored htmx 2.0.11 and its SSE extension (npm htmx-ext-sse 2.2.4,
// dist/sse.min.js, tarball integrity sha512-LJmxVhyk...EI8O2wXXn4ZZtBdpEMqmEQ==)
// are exactly the pinned releases (STACK 3, SPEC 3.7).
func TestVendoredChecksums(t *testing.T) {
	listed := checkSums(t, "static/vendor")
	for name, marker := range map[string]string{
		"htmx.min.js":         `version:"2.0.11"`,
		"htmx-ext-sse.min.js": `defineExtension("sse"`,
	} {
		if !listed[name] {
			t.Errorf("%s is not in SHA256SUMS", name)
			continue
		}
		body, err := staticFS.ReadFile("static/vendor/" + name)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Contains(body, []byte(marker)) {
			t.Errorf("%s does not contain %s", name, marker)
		}
	}
}

// The flags are flag-icons 7.6.0's 4x3 pictures (npm tarball integrity
// sha512-hir/PsXw...PfC9/BaGSQ==), unchanged except es.svg, whose coat of arms
// is redrawn small (SPEC 22.2), with its MIT licence (STACK 3).
// They hold nothing active (unsafeSVG), since they are served as images.
func TestFlagChecksums(t *testing.T) {
	for _, bad := range []string{`<SCRIPT>`, `<g OnLoad ="x">`, `<foreignObject>`, `<!doctype svg>`, `<!ENTITY a "b">`, `<use href="https://x/y"/>`, `<a xlink:href='javascript:x'>`} {
		if unsafeSVG.FindString(bad) == "" {
			t.Errorf("unsafeSVG misses %s", bad)
		}
	}
	if m := unsafeSVG.FindString(`<use xlink:href="#cn-a" fill="red" stroke-width="1"/>`); m != "" {
		t.Errorf("unsafeSVG refuses a fragment link: %q", m)
	}
	listed := checkSums(t, "static/flags")
	if !listed["FLAG-ICONS-LICENSE.txt"] {
		t.Error("the flag-icons licence is not listed")
	}
	for _, f := range flags {
		name := strings.TrimPrefix(f, "flags/")
		if !listed[name] {
			t.Errorf("%s is not in SHA256SUMS", name)
		}
		body, err := staticFS.ReadFile("static/" + f)
		if err != nil {
			t.Fatal(err)
		}
		if m := unsafeSVG.Find(body); m != nil {
			t.Errorf("%s holds %q", name, m)
		}
	}
}

// unsafeSVG is what a static picture must not hold: a script, an event
// handler, embedded HTML, a DTD or entity, or a link off the file itself.
var unsafeSVG = regexp.MustCompile(`(?i)<script|\son[a-z]+\s*=|foreignObject|<!DOCTYPE|<!ENTITY|href\s*=\s*["']?[^"'#]`)

// checkSums checks each file in dir against dir's SHA256SUMS, and that every
// file in dir is listed. It returns the names listed.
func checkSums(t *testing.T, dir string) map[string]bool {
	t.Helper()
	sums, err := staticFS.ReadFile(dir + "/SHA256SUMS")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]bool{}
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		want, name, ok := strings.Cut(sc.Text(), "  ")
		if !ok {
			t.Fatalf("bad SHA256SUMS line %q", sc.Text())
		}
		body, err := staticFS.ReadFile(dir + "/" + name)
		if err != nil {
			t.Fatalf("%s listed but missing: %v", name, err)
		}
		sum := sha256.Sum256(body)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s: sha256 %s, want %s", name, got, want)
		}
		listed[name] = true
	}
	entries, err := fs.ReadDir(staticFS, dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Name() != "SHA256SUMS" && !listed[e.Name()] {
			t.Errorf("file %s in %s has no checksum", e.Name(), dir)
		}
	}
	return listed
}

func TestStaticHandler(t *testing.T) {
	r := newTestRenderer(t)
	h := r.Static()
	css, err := r.staticURL("foreman.css")
	if err != nil {
		t.Fatal(err)
	}
	js, err := r.staticURL("vendor/htmx.min.js")
	if err != nil {
		t.Fatal(err)
	}

	get := func(target string, hdr ...string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, target, nil)
		for i := 0; i+1 < len(hdr); i += 2 {
			req.Header.Set(hdr[i], hdr[i+1])
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	rec := get(css)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/css; charset=utf-8" {
		t.Errorf("css: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if cc := rec.Header().Get("Cache-Control"); !strings.Contains(cc, "immutable") {
		t.Errorf("hashed URL Cache-Control %q", cc)
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Error("no nosniff")
	}
	etag := rec.Header().Get("ETag")
	if rec := get(css, "If-None-Match", etag); rec.Code != http.StatusNotModified {
		t.Errorf("If-None-Match: %d", rec.Code)
	}

	rec = get(js)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("js: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}

	// A flag is an SVG picture; opened on its own it may run nothing.
	svg, err := r.staticURL("flags/gb.svg")
	if err != nil {
		t.Fatal(err)
	}
	rec = get(svg)
	if rec.Code != 200 || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Errorf("svg: %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") || !strings.Contains(csp, "sandbox") {
		t.Errorf("svg Content-Security-Policy %q", csp)
	}
	if rec := get(PathStatic + "flags/FLAG-ICONS-LICENSE.txt"); rec.Code != http.StatusNotFound {
		t.Errorf("licence served: %d", rec.Code)
	}

	// An old or missing version must not be cached forever.
	for _, u := range []string{PathStatic + "foreman.css", PathStatic + "foreman.css?v=old"} {
		if cc := get(u).Header().Get("Cache-Control"); cc != "no-cache" {
			t.Errorf("%s: Cache-Control %q", u, cc)
		}
	}

	for _, u := range []string{PathStatic, PathStatic + "vendor/", PathStatic + "vendor/SHA256SUMS", PathStatic + "nope.css", PathStatic + "../render.go"} {
		if rec := get(u); rec.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", u, rec.Code)
		}
	}
}

// Every asset URL a page links to is served by the static handler.
func TestPageAssetsResolve(t *testing.T) {
	r := newTestRenderer(t)
	_, body := render(t, r, pageCase{status: 200, page: WorldsPage{}, user: "todd"})
	re := regexp.MustCompile(`(?:href|src|srcset)="(` + regexp.QuoteMeta(PathStatic) + `[^" ]+)`)
	found := re.FindAllStringSubmatch(body, -1)
	if len(found) != 25 {
		t.Fatalf("want three icons, the stylesheet, htmx, its SSE extension, text.js, time.js, menu.js, subnav.js, toast.js, swap.js, labelfocus.js, about.js, live.js, the wordmark in the bar, the wordmark again in the About dialog and eight flags, found %v", found)
	}
	for _, m := range found {
		u := strings.ReplaceAll(m[1], "&amp;", "&")
		rec := httptest.NewRecorder()
		r.Static().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, u, nil))
		if rec.Code != 200 {
			t.Errorf("%s: %d", u, rec.Code)
		}
	}
}

// The stylesheet uses colour only through tokens (DESIGN 3).
func TestCSSHasNoRawColoursOutsideTokens(t *testing.T) {
	css, err := stylesheet()
	if err != nil {
		t.Fatal(err)
	}
	hex := regexp.MustCompile(`#[0-9a-fA-F]{3,8}\b`)
	for i, line := range strings.Split(string(css), "\n") {
		if hex.MatchString(line) && !strings.HasPrefix(strings.TrimSpace(line), "--color-") {
			t.Errorf("line %d: raw colour outside a token: %s", i+1, line)
		}
	}
}

// The brand icons are linked from the page head and served without a session.
func TestFaviconLinksAndFiles(t *testing.T) {
	r := newTestRenderer(t)
	_, body := render(t, r, pageCase{status: 200, page: WorldsPage{}, user: "todd"})
	head := body[:strings.Index(body, "</head>")]
	for _, want := range []string{
		`rel="icon" href="/static/icons/icon-16.png?v=`,
		`sizes="16x16" type="image/png"`,
		`rel="icon" href="/static/icons/icon-32.png?v=`,
		`sizes="32x32" type="image/png"`,
		`rel="apple-touch-icon" href="/static/icons/apple-touch-icon.png?v=`,
	} {
		if !strings.Contains(head, want) {
			t.Errorf("head lacks %s", want)
		}
	}

	hn := newHarness(t, nil)
	for _, c := range []struct{ path, contentType string }{
		{PathFavicon, "image/x-icon"},
		{PathStatic + "icons/favicon.ico", "image/x-icon"},
		{PathStatic + "icons/icon-16.png", "image/png"},
		{PathStatic + "icons/icon-32.png", "image/png"},
		{PathStatic + "icons/apple-touch-icon.png", "image/png"},
		{PathStatic + "icons/wordmark-480.webp", "image/webp"},
		{PathStatic + "icons/wordmark-296.webp", "image/webp"},
	} {
		rec := hn.get(c.path)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != c.contentType {
			t.Errorf("%s: %d %q, want 200 %q", c.path, rec.Code, rec.Header().Get("Content-Type"), c.contentType)
		}
		if rec.Body.Len() == 0 {
			t.Errorf("%s: empty body", c.path)
		}
	}
}

// The players table offers each online player's actions from their name
// (SPEC 8.2, DESIGN 8.12): the admin change the list allows, the whitelist
// change only while the game keeps the whitelist, then Kick and Ban, which
// confirm. A name that fails the check of SPEC 14.9 is never acted on.
func TestPlayerRowsOfferTheirActions(t *testing.T) {
	html := fragmentHTML(t, liveOpsCase(func(*ServerPage) {}), "server-players")
	wantAll(t, "alice's row", html,
		`<details class="player-actions disclosure" name="player-actions" id="pd-alice" data-keep-open>`,
		`<summary id="ps-alice"><span class="player-actions__name" translate="no">alice</span> <span class="badge badge--online">Online</span><span class="visually-hidden">, actions</span></summary>`,
		`<form method="post" action="/worlds/base/players/promote" hx-post="/worlds/base/players/promote" hx-select="#main" hx-target="#main" hx-swap="outerHTML" hx-sync="this:drop" data-in-place>`,
		`id="pa-promote-alice">Make admin<span class="visually-hidden"> alice</span>`,
		`<form method="post" action="/worlds/base/players/whitelist-remove" hx-post="/worlds/base/players/whitelist-remove" hx-select="#main" hx-target="#main" hx-swap="outerHTML" hx-sync="this:drop" data-in-place>`,
		`id="pa-wl-remove-alice">Remove from whitelist`,
		`<a href="/worlds/base/players/kick?name=alice&amp;return=%2F" class="button button--risky" id="pa-kick-alice">Kick<span class="visually-hidden"> alice</span></a>`,
		`<a href="/worlds/base/players/ban?name=alice&amp;return=%2F" class="button button--risky" id="pa-ban-alice">Ban<span class="visually-hidden"> alice</span></a>`,
		`<input type="hidden" name="return" value="/">`)
	// The admin list is read without regard to case, as the game reads it.
	wantAll(t, "Bob's row", html, `id="pa-demote-Bob">Remove admin`, `<span class="badge">Admin</span>`, `id="pa-wl-add-Bob">Add to whitelist`)
	wantNone(t, "Bob's row", html, `id="pa-promote-Bob"`)
	// The order is the design's: the changes that act at once, then Kick, then Ban.
	if a, w, k, b := strings.Index(html, "pa-promote-alice"), strings.Index(html, "pa-wl-remove-alice"), strings.Index(html, "pa-kick-alice"), strings.Index(html, "pa-ban-alice"); a >= w || w >= k || k >= b {
		t.Errorf("buttons out of order: promote %d, whitelist %d, kick %d, ban %d", a, w, k, b)
	}
	// A name with a space is shown as it is, with nothing to act on it.
	wantAll(t, "the unusable name", html, `<td role="cell"><span translate="no">two words</span> <span class="badge badge--online">`)
	wantNone(t, "the unusable name", html, `player-two words`, `name=two`)

	// Without the whitelist kept, and with the admin list unreadable, only Kick and Ban.
	html = fragmentHTML(t, liveOpsCase(func(p *ServerPage) { p.Lists = PlayerLists{} }), "server-players")
	wantAll(t, "rows with no lists", html, `id="pa-kick-alice"`, `id="pa-ban-alice"`)
	wantNone(t, "rows with no lists", html, "act-promote", "act-demote", "act-whitelist")

	// The list a stop's warning keeps is who was online then: no actions.
	stopping := serverCase(game.StateStopping, func(p *ServerPage) {
		p.Status.Operation = &game.Operation{Action: game.AuditStop, Players: []game.Player{{Name: "alice"}}}
	})
	html = fragmentHTML(t, stopping, "server-players")
	wantAll(t, "the stop's list", html, `<td role="cell"><span translate="no">alice</span> <span class="badge badge--online">`)
	wantNone(t, "the stop's list", html, "<details", "act-kick")
}

// The result of a player action shows once, as a toast, and its Undo sits
// under the table, outside its live region, so no row moves; Undo posts the
// opposite change back to the Server page (DESIGN 6, 8.12).
func TestPlayerResultOnTheServerPage(t *testing.T) {
	body := pageHTML(t, liveOpsCase(func(p *ServerPage) {
		p.PlayerResult = &PlayerResult{WorldID: "base", WorldName: "Base", Action: game.PlayerPromote, Name: "alice", Return: PathServer}
	}))
	wantAll(t, "the Server page", body,
		`<div class="toast toast--success" data-toast>`,
		"alice is now an admin of Base.",
		`<div class="actions result-undo" id="player-undo">`,
		`<form method="post" action="/worlds/base/players/demote" hx-post="/worlds/base/players/demote" hx-select="#main" hx-target="#main" hx-swap="outerHTML" hx-sync="this:drop" data-in-place>`,
		`Undo: remove alice as admin`)
	wantNone(t, "the Server page", body, `id="player-done"`, "autofocus")
	undoAt, region := strings.Index(body, `id="player-undo"`), strings.Index(body, `sse-swap="players"`)
	if undoAt < 0 || region < 0 || undoAt < region {
		t.Errorf("the Undo must come after the players region: Undo at %d, region at %d", undoAt, region)
	}
	undo := body[strings.Index(body, `action="/worlds/base/players/demote"`):]
	wantAll(t, "the Undo form", undo[:strings.Index(undo, "</form>")], `<input type="hidden" name="return" value="/">`)

	body = pageHTML(t, liveOpsCase(func(p *ServerPage) {
		p.PlayerResult = &PlayerResult{WorldID: "base", WorldName: "Base", Action: game.PlayerKick, Name: "alice",
			Error: i18n.M("players.error.refused", "name", "alice", "world", "Base"), Reply: "Player not found."}
	}))
	wantAll(t, "a refused kick", body, `<div class="toast toast--error" data-toast>`, `Player not found.`)
	wantNone(t, "a refused kick", body, `id="player-undo"`, `toast--success`)
}

// The crash notice names the catalogue's reason in plain words, and a
// crash Foreman cannot name says so (SPEC 8.7, 8.8).
func TestCrashReasonInPlainWords(t *testing.T) {
	for kind, want := range map[string]string{
		crashreasons.ModMissingDependency: "A mod needs another mod that is not installed.",
		crashreasons.ModError:             "A mod stopped the game.",
		crashreasons.SaveUnreadable:       "The save could not be read. It may be damaged or incomplete.",
		crashreasons.PortInUse:            "Another program on this host already uses the game&#39;s port.",
		crashreasons.OutOfMemory:          "The game ran out of memory, so the system stopped it.",
		crashreasons.ModsForOtherVersion:  "Some mods were made for another version of Factorio.",
	} {
		for _, st := range []game.State{game.StateCrashed, game.StateCrashLooping} {
			html := controlHTML(t, serverCase(st, func(p *ServerPage) { p.Status.Crash = game.LoadReason{Kind: kind} }))
			wantAll(t, kind+" "+string(st), html, `<p class="crash-cause">`+want+`</p>`)
			wantNone(t, kind, html, "could not tell why")
		}
	}
	html := controlHTML(t, serverCase(game.StateCrashed, func(*ServerPage) {}))
	wantAll(t, "an unknown crash", html, "Foreman could not tell why from the log.")
	wantNone(t, "an unknown crash", html, "crash-cause")

	// Mods made for another Factorio are already named in the sentence.
	html = controlHTML(t, serverCase(game.StateCrashed, func(p *ServerPage) {
		p.Status.Crash = game.LoadReason{Kind: crashreasons.ModsForOtherVersion, Mods: 2, Required: "2.0", Current: "2.1"}
	}))
	wantNone(t, "a crash for mods of another version", html, "crash-cause")

	// A start Docker refused for the port names it too, in the step list's error.
	err := &game.StartError{Kind: game.StartDockerRefused, Detail: "Bind for 0.0.0.0:34197 failed: port is already allocated", Reason: game.LoadReason{Kind: crashreasons.PortInUse}}
	got := i18n.English.Format(failureText(err))
	if want := "The game did not start. Another program on this host already uses the game's port."; got != want {
		t.Errorf("port in use: got %q, want %q", got, want)
	}
}

// The restart schedule on the Server page (SPEC 7.12, DESIGN 8.15): the
// next time while the game runs, the waiting note, the countdown's heading
// and the skip.
func TestScheduledRestartOnTheServerPage(t *testing.T) {
	next := liveOpsCase(func(*ServerPage) {})
	html := fragmentHTML(t, next, "server-schedule")
	wantAll(t, "the next restart", html, "Next restart", `<a class="button button--quiet" href="/settings/restart-schedule" id="act-schedule">`,
		`<time datetime="2026-11-12T11:00:00Z" data-age>2026-11-12 11:00 UTC</time>`, ", change the restart schedule")
	for _, st := range []game.State{game.StateStopped, game.StateCrashed, game.StateStarting} {
		p := next
		p.Status.State = st
		wantNone(t, "the next restart while "+string(st), fragmentHTML(t, p, "server-schedule"), "Next restart")
	}

	waiting := liveOpsCase(func(p *ServerPage) {
		p.Schedule.Phase, p.Schedule.WorldID, p.Schedule.Until = schedule.PhaseWaiting, "base", scheduleNow.Add(time.Hour)
	})
	html = controlHTML(t, waiting)
	wantAll(t, "the waiting note", html, `id="schedule-waiting"`,
		"A scheduled restart is waiting for nobody to be online. If players are still on at", "it is skipped today.",
		`<a href="/settings/restart-schedule" id="act-schedule-note">Restart schedule</a>`)
	// The name is the game's, as a chat line's is: marked English and escaped.
	waiting.Schedule.Joined, waiting.Schedule.Unasked = "<b>alice</b>", true
	wantAll(t, "the waiting note after a join", controlHTML(t, waiting),
		`<span lang="en">&lt;b&gt;alice&lt;/b&gt;</span> joined during the warning, so the restart waits again.`,
		"Foreman cannot ask the game who is online, so it waits as if someone were.")
	// Another world's wait is not this page's.
	waiting.Schedule.WorldID = "other"
	wantNone(t, "another world's wait", controlHTML(t, waiting), "schedule-waiting")

	countdown := serverCase(game.StateStopping, func(p *ServerPage) {
		p.Schedule = schedule.State{Phase: schedule.PhaseCountdown, WorldID: "base"}
		p.Status.Operation = &game.Operation{Action: game.AuditRestart, Steps: []game.Step{{Name: game.StepWarn, State: game.StepProgress, Until: scheduleNow.Add(time.Minute)}}}
		p.Now = scheduleNow
	})
	wantAll(t, "the countdown", controlHTML(t, countdown), `<h2 class="op-heading">Scheduled restart</h2>`, `id="act-cancel-stop"`)
	countdown.Schedule.Phase = schedule.PhaseNone
	wantAll(t, "a restart by hand", controlHTML(t, countdown), `<h2 class="op-heading">Restarting the server</h2>`)

	for reason, want := range map[schedule.SkipReason]string{
		schedule.SkipPlayers: "because players were still online.",
		schedule.SkipAdmin:   "because an admin canceled it.",
		schedule.SkipMissed:  "Today&#39;s scheduled restart was missed because Foreman was paused or stalled past the set time, so it did not restart the game.",
	} {
		skipped := serverCase(game.StateRunning, func(p *ServerPage) {
			p.Schedule = schedule.State{Next: scheduleNow.Add(24 * time.Hour), Phase: schedule.PhaseSkipped, WorldID: "base", SkippedAt: scheduleNow, Reason: reason}
		})
		wantAll(t, "the skip for "+string(reason), controlHTML(t, skipped), `id="schedule-skipped"`, want, "The next restart is", `act-schedule-note`)
		// A later result takes the card.
		skipped.Result, skipped.HaveResult = actionResult{Action: actionSnapshot, At: scheduleNow.Add(time.Minute)}, true
		wantNone(t, "the skip after a later result", controlHTML(t, skipped), "schedule-skipped")
	}
}

// Low disk space warns while the game runs, in its own region, with the
// way to free space (SPEC 8.13, DESIGN 8.17).
func TestLowDiskNotice(t *testing.T) {
	low := liveOpsCase(func(*ServerPage) {})
	html := fragmentHTML(t, low, "server-disk")
	wantAll(t, "the low-disk warning", html, `<div class="message message--warning">`,
		"Only 3.1 GB of disk space is free. Autosaves can fail below 2.0 GB",
		`<a href="/snapshots" class="button" id="act-disk-snapshots">Snapshots</a>`)
	for _, edit := range []func(*ServerPage){
		func(p *ServerPage) { p.Status.LowDisk = false },
		func(p *ServerPage) { p.Status.State = game.StateStopped },
	} {
		p := low
		edit(&p)
		// The wrapper stays, so the clearing is still sent (an empty event is never delivered).
		if got := strings.Join(strings.Fields(fragmentHTML(t, p, "server-disk")), ""); got != "<div></div>" {
			t.Errorf("want an empty wrapper, got %q", got)
		}
	}
	if !slices.Contains(liveRegions, "disk") || !slices.Contains(liveRegions, "schedule") {
		t.Errorf("live regions %v lack disk or schedule", liveRegions)
	}
}

// A VPN sidecar that publishes no LAN port warns while the game runs, in the
// same region as the low-disk warning, and never blocks anything (SPEC 4.13).
// It is worded in every language and names the configured sidecar.
func TestLANUnpublishedWarning(t *testing.T) {
	quiet := liveOpsCase(func(p *ServerPage) { p.Status.LowDisk = false })
	if got := strings.Join(strings.Fields(fragmentHTML(t, quiet, "server-disk")), ""); got != "<div></div>" {
		t.Errorf("no sidecar: want an empty wrapper, got %q", got)
	}
	warn := liveOpsCase(func(p *ServerPage) { p.Status.LANUnpublished = "vpn" })
	html := fragmentHTML(t, warn, "server-disk")
	wantAll(t, "the LAN warning", html, `<div class="message message--warning" id="lan-unpublished">`,
		"Warning:", "LAN players cannot reach the game: vpn does not publish UDP 34197 on the host.",
		"Only 3.1 GB of disk space is free.") // both warnings can show together
	for _, edit := range []func(*ServerPage){
		func(p *ServerPage) { p.Status.LANUnpublished = "" },
		func(p *ServerPage) { p.Status.State = game.StateStopped },
	} {
		p := warn
		p.Status.LowDisk = false
		edit(&p)
		if got := strings.Join(strings.Fields(fragmentHTML(t, p, "server-disk")), ""); got != "<div></div>" {
			t.Errorf("want an empty wrapper so the clearing is sent, got %q", got)
		}
	}
	// Every language words it with the sidecar's name and no English left.
	for _, lang := range []string{"de", "ru", "zh-Hans", "fr", "es", "pl", "cs"} {
		got := warn.LANUnpublished()
		text := i18n.Locale(lang).Format(got)
		if !strings.Contains(text, "vpn") || !strings.Contains(text, "34197") || text == english(got) {
			t.Errorf("%s: %q", lang, text)
		}
	}
}

// Every id on the Server page is unique whatever the players are called: a
// player's ids take prefixes that begin no other id on the page, so a name
// such as "done", "undo" or "row-alice" cannot take the id of the Done
// message, its Undo button or another player's row (DESIGN 8.12).
func TestPlayerIDsAreUniqueWhateverTheName(t *testing.T) {
	p := liveOpsCase(func(p *ServerPage) {
		p.Players = []game.Player{{Name: "alice"}, {Name: "done"}, {Name: "undo"}, {Name: "error"}, {Name: "row-alice"}, {Name: "heading"}}
		p.Lists.Admins = map[string]bool{"done": true}
		p.PlayerResult = &PlayerResult{WorldID: "base", WorldName: "Base", Action: game.PlayerPromote, Name: "alice", Return: PathServer}
	})
	body := pageHTML(t, p)
	seen := map[string]int{}
	for _, m := range reID.FindAllStringSubmatch(body, -1) {
		seen[m[1]]++
	}
	for id, n := range seen {
		if n > 1 {
			t.Errorf("id %q used %d times", id, n)
		}
	}
	// The fixed ids are the page's own, not a player's.
	for _, id := range []string{"player-undo", "ps-undo", "players-heading"} {
		if seen[id] != 1 {
			t.Errorf("id %q appears %d times, want once", id, seen[id])
		}
	}
	// No per-player prefix is the start of another, so no name can make one
	// kind of id into another.
	for i, a := range playerIDPrefixes {
		for j, b := range playerIDPrefixes {
			if i != j && strings.HasPrefix(b, a) {
				t.Errorf("prefix %q begins prefix %q", a, b)
			}
		}
		for id := range seen {
			if strings.HasPrefix(id, a) && !slices.ContainsFunc(p.Players, func(pl game.Player) bool { return id == a+pl.Name }) {
				t.Errorf("id %q takes the player prefix %q", id, a)
			}
		}
	}
}

// generalTestPage fills the fields a page always has, with the default
// value where the case gave none.
func generalTestPage(p GeneralPage) GeneralPage {
	p = p.withFields()
	for _, d := range generalSettings {
		if f := p.field(d.Key); f.Value == "" {
			f.Value = strconv.Itoa(d.Default)
		}
	}
	return p
}

// factoryMapCase is the factory map page with a kept drawing of two surfaces;
// refused adds the refusal a click on the draw button meets.
func factoryMapCase(refused bool) FactoryMapPage {
	p := FactoryMapPage{
		World:      world.Summary{ID: "base", Name: longName, Active: true},
		Categories: factorymap.Categories,
		Surface:    1,
		CanDraw:    true,
		CanSetMode: true,
		View: game.FactoryMapView{
			State: "drawn",
			Mode:  world.FactoryMapMode{Mode: world.FactoryMapManual, SkipOnline: true},
			Drawing: factorymap.Drawing{
				DrawnAt: time.Date(2026, 11, 3, 14, 25, 0, 0, time.UTC), GameVersion: "2.0.77",
				Surfaces: []factorymap.Surface{
					{Index: 1, Name: "nauvis", Kind: "planet", Width: 900, Height: 700, TilesPerPixel: 1},
					{Index: 4, Name: "Big <b>one</b>", Kind: "surface", Width: 4096, Height: 4096, TilesPerPixel: 3},
				},
			},
		},
	}
	if refused {
		p.View.Running, p.View.PlayersOnline = true, true
		p.Refused = refusedMsg(refusedPlayersOnline)
	}
	return p
}

// Every page in every other language is parsed when first rendered, not at
// start, so this makes each one: a parse that fails would otherwise surface
// only on a live request. TestEveryPageRenders runs each one (SPEC 22.1).
func TestEveryTemplateParsesInEveryLanguage(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	if len(r.base) == 0 {
		t.Fatal("no templates parsed")
	}
	for _, l := range i18n.Languages {
		for name := range r.base {
			tpl, err := r.page(l.Tag, name)
			if err != nil {
				t.Errorf("%s/%s: %v", l.Tag, name, err)
				continue
			}
			if tpl.Lookup("layout") == nil {
				t.Errorf("%s/%s: parse has no layout", l.Tag, name)
			}
		}
	}
}

// Two first renders of the same page in the same language at once share one
// parse of its template, so a page is never parsed twice (SPEC 22.1).
func TestTemplateParseIsSharedByConcurrentFirstUse(t *testing.T) {
	r, err := NewRenderer()
	if err != nil {
		t.Fatal(err)
	}
	const n = 8
	got := make([]*template.Template, n)
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			tpl, err := r.template(i18n.Locale("de"), AboutPage{})
			if err != nil {
				t.Error(err)
				return
			}
			got[i] = tpl
		}()
	}
	wg.Wait()
	for i := 1; i < n; i++ {
		if got[i] != got[0] {
			t.Fatalf("goroutine %d got a different template", i)
		}
	}
}

// A language Foreman does not have renders in English, and a page with no
// template is an error.
func TestTemplateFallbacks(t *testing.T) {
	r := newTestRenderer(t)
	unknown, err := r.template(i18n.Locale("xx"), AboutPage{})
	if err != nil {
		t.Fatal(err)
	}
	english, err := r.template(i18n.English, AboutPage{})
	if err != nil {
		t.Fatal(err)
	}
	if unknown != english {
		t.Error("an unknown language does not use the English template")
	}
	if _, err := r.template(i18n.English, noTemplatePage{}); err == nil {
		t.Error("a page with no template gave no error")
	}
}

type noTemplatePage struct{}

func (noTemplatePage) templateName() string { return "no-such-page" }

func BenchmarkNewRenderer(b *testing.B) {
	for b.Loop() {
		if _, err := NewRenderer(); err != nil {
			b.Fatal(err)
		}
	}
}
