package game

// MayBeUp reports whether a game in state s may have a container up, so a
// restore stops it first (SPEC 6.5, 7.6). A crashed game counts: Docker's
// restart policy may bring it back at any moment.
func MayBeUp(s State) bool {
	switch s {
	case StateStarting, StateRunning, StateStopping, StateCrashed:
		return true
	}
	return false
}

// MayForceStop reports whether a forced stop has a container to kill in
// state s (SPEC 7.7): any game whose container may be up. It takes no world
// lock, so it also ends a start or stop that is stuck.
func MayForceStop(s State) bool { return MayBeUp(s) }

// EditsGoLive reports whether the Settings tab sends a change to a list the
// game keeps to the running game instead of writing its file (SPEC 8.3,
// 11). A crashed game counts, as for MayBeUp: a file written while Docker
// restarts it would be one the game keeps.
func EditsGoLive(s State) bool {
	switch s {
	case StateStarting, StateRunning, StateCrashed:
		return true
	}
	return false
}
