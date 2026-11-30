package game

// MayBeUp reports whether a game in state s may have a container up, so a
// restore stops it first (SPEC 6.5, 7.6). A crashed game counts: Docker's
// restart policy may bring it back at any moment. A crash-looping one does
// not: it shows as crash-looping only once Foreman's crash-loop stop held,
// and as crashed while Docker may still run it again (SPEC 8.9).
func MayBeUp(s State) bool {
	switch s {
	case StateStarting, StateRunning, StateStopping, StateCrashed:
		return true
	}
	return false
}

// MayForceStop reports whether a forced stop has a container to kill in
// state s (SPEC 7.7). It is defined as MayBeUp because a forced stop kills
// whatever container may be up. It takes no world lock, so it also ends a
// start or stop that is stuck.
func MayForceStop(s State) bool { return MayBeUp(s) }

// EditsGoLive reports whether the Settings tab sends a change to a list the
// game keeps to the running game instead of writing its file (SPEC 8.3,
// 11). A crashed game has no game to take a change: whether its file can
// be written depends on whether its container is up (CrashedContainerUp).
func EditsGoLive(s State) bool {
	return s == StateStarting || s == StateRunning
}

// CrashedContainerUp reports whether a game in state s that no change can
// reach has its container up, as Controller.ContainerUp says in up: a
// crashed game Docker may run again at any moment, or a crash-looping one
// Docker ran again since the last look. The Settings tab then writes none
// of the files the game keeps, since the game may keep a file written now
// (SPEC 7.6, 8.3, 8.9).
func CrashedContainerUp(s State, up bool) bool {
	return up && (s == StateCrashed || s == StateCrashLooping)
}
