package web

import (
	"context"
	"errors"
	"slices"
	"strings"

	"github.com/toddawhittaker/foreman/internal/game"
	"github.com/toddawhittaker/foreman/internal/gamesettings"
	"github.com/toddawhittaker/foreman/internal/world"
)

// Player actions on a world whose game is not running (SPEC 8.2, 8.3, 8.14).
// Ban, unban and admin then change the world's own list file, after the
// settings snapshot (SPEC 6.2, 11.3); kick and the whitelist buttons need
// the running game.

// playerListFiles is the list file each action changes while the game is
// not running.
var playerListFiles = map[game.PlayerAction]string{
	game.PlayerBan:     world.ServerBanListFile,
	game.PlayerUnban:   world.ServerBanListFile,
	game.PlayerPromote: world.ServerAdminListFile,
	game.PlayerDemote:  world.ServerAdminListFile,
}

// errPlayerListBroken means the list file cannot be read as a list, so it
// is not rewritten; the Settings tab shows it as it is.
var errPlayerListBroken = errors.New("the world's player list cannot be read")

// playerListMode is how a player action reaches a world now.
type playerListMode int

const (
	// playerModeNone: neither the game nor the files take the change, as
	// while a crashed game's container is up (SPEC 8.3).
	playerModeNone playerListMode = iota
	// playerModeLive: the game runs (or starts), so the change goes to it.
	playerModeLive
	// playerModeFiles: no game keeps the lists, so Foreman writes them.
	playerModeFiles
)

// playerMode says how a player action reaches the world now, as the
// Settings tab decides it (SPEC 8.3).
func (s *server) playerMode(sum world.Summary) playerListMode {
	return s.playerModeIn(sum, s.game.Status(sum.ID).State)
}

// playerModeIn is playerMode for a game in state, as a page already read it.
func (s *server) playerModeIn(sum world.Summary, state game.State) playerListMode {
	switch {
	case game.EditsGoLive(state):
		return playerModeLive
	case sum.Newer || sum.Unreadable || game.CrashedContainerUp(state, s.game.ContainerUp(sum.ID)):
		return playerModeNone
	}
	return playerModeFiles
}

// editPlayerList makes one ban, unban or admin change in the list file of a
// world whose game is not running. The save takes the settings snapshot and
// records the audit entry before it writes (SPEC 6.2, 11.3, 12.9). A list
// that already says what was asked is left alone, with no snapshot.
func (s *server) editPlayerList(ctx context.Context, sum world.Summary, by game.Actor, action game.PlayerAction, name, reason string) error {
	if err := game.CheckPlayerAction(action, name, reason); err != nil {
		return err
	}
	file, ok := playerListFiles[action]
	if !ok {
		return game.ErrNotRunning
	}
	read, err := s.worlds.ReadConfig(sum.ID, file)
	if err != nil {
		return err
	}
	next, changed, err := playerListChange(file, read, action, name, reason)
	if err != nil || !changed {
		return err
	}
	detail := string(action) + " " + name
	if reason != "" {
		detail += ": " + reason
	}
	_, err = s.game.SaveSettings(ctx, sum.ID, by, []game.SettingsChange{{File: file, Data: next, SeenHash: read.Hash, Detail: detail, Action: game.AuditPlayer}})
	return err
}

// playerListChange is the list file after action, and whether it differs.
// Names compare without regard to case, as the game's do.
func playerListChange(file string, read world.ConfigRead, action game.PlayerAction, name, reason string) ([]byte, bool, error) {
	same := func(n string) bool { return strings.EqualFold(n, name) }
	if file == world.ServerBanListFile {
		var bans []gamesettings.Ban
		if read.Found {
			var err error
			if bans, err = gamesettings.ParseBanList(read.Data); err != nil {
				return nil, false, errPlayerListBroken
			}
		}
		at := slices.IndexFunc(bans, func(b gamesettings.Ban) bool { return same(b.Name) })
		switch {
		case action == game.PlayerBan && at < 0:
			bans = append(bans, gamesettings.Ban{Name: name, Reason: reason})
		case action == game.PlayerUnban && at >= 0:
			bans = slices.Delete(bans, at, at+1)
		default:
			return nil, false, nil
		}
		return gamesettings.BanListJSON(bans), true, nil
	}
	var names []string
	if read.Found {
		var err error
		if names, err = gamesettings.ParseAdminList(read.Data); err != nil {
			return nil, false, errPlayerListBroken
		}
	}
	at := slices.IndexFunc(names, same)
	switch {
	case action == game.PlayerPromote && at < 0:
		names = append(names, name)
	case action == game.PlayerDemote && at >= 0:
		names = slices.Delete(names, at, at+1)
	default:
		return nil, false, nil
	}
	return gamesettings.NameListJSON(names), true, nil
}
