package game

import (
	"context"
	"net"
	"testing"
	"time"
)

// SPEC 4.13, 14.8: a console request that took world A's RCON client and
// stalled before sending, as during its audit write, must not send A's
// password to world B, which listens at A's former RCON address once a
// switch on the same VPN sidecar has completed.
func TestAnOldRCONClientSendsNothingToTheNextGameOnTheSidecar(t *testing.T) {
	r, _, _ := liveSidecarRig(t, false, true)
	a := r.newWorld("Alpha") // the active world
	b := r.newWorld("Bravo")
	r.stop = r.run(r.c)
	r.start(a)
	ctx := context.Background()
	old, _, err := r.c.liveRCON(r.c.world(a))
	if err != nil {
		t.Fatal(err)
	}

	if err := r.c.Stop(ctx, a, admin, StopOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := r.store.SetActiveWorld(ctx, b, time.Now()); err != nil {
		t.Fatal(err)
	}
	r.start(b)
	// A command reaches the game only after a login on its connection, so
	// a login count that does not move shows A's client sent B nothing.
	// B's own monitor sends commands meanwhile, so they are not counted.
	spoke := r.rconLogins(b)

	if _, err := old.Exec(ctx, "/players online"); err == nil {
		t.Fatal("world A's RCON client reached a game after A stopped")
	}
	if got := r.rconLogins(b); got != spoke {
		t.Errorf("world B received %d logins from A's client", got-spoke)
	}
}

// SPEC 14.8: outside a sidecar too, a new RCON connection is made only to
// the game the client was made for, still running at the address. Here
// the client was made for A, which has stopped, and the address is where
// B now listens.
func TestAnRCONClientChecksItsGameRunsBeforeTheLogin(t *testing.T) {
	r := newRig(t, rigOptions{})
	a := r.newWorld("Alpha")
	b := r.newWorld("Bravo")
	ctx := context.Background()
	r.start(a)
	contA, err := r.docker.InspectContainer(ctx, ContainerName(a))
	if err != nil {
		t.Fatal(err)
	}
	if err := r.c.Stop(ctx, a, admin, StopOptions{}); err != nil {
		t.Fatal(err)
	}
	r.startAsActive(b)
	contB, err := r.docker.InspectContainer(ctx, ContainerName(b))
	if err != nil {
		t.Fatal(err)
	}
	pwA, err := r.worlds.RCONPassword(a)
	if err != nil {
		t.Fatal(err)
	}
	rc := r.c.rconClient(contA, net.JoinHostPort(containerIP(contB), RCONPort), pwA)
	defer closeRCON(rc)
	spoke := r.rconLogins(b)
	if _, err := rc.Exec(ctx, "/players online"); err == nil {
		t.Fatal("a client made for a stopped game logged in to another")
	}
	if got := r.rconLogins(b); got != spoke {
		t.Errorf("world B received %d logins meant for A", got-spoke)
	}
}
