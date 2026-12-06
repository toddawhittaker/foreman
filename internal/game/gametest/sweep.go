// Package gametest removes the containers the real-game tests leave behind
// when a run stops early, such as on a test binary's timeout panic, which
// skips every cleanup. It knows a test's container by the data folder in its
// Foreman label, so it never touches an install's own containers.
package gametest

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/toddawhittaker/foreman/internal/docker"
)

// The real-game tests keep their data under the repository's
// .cache/test-game: the game package makes its folders there, and Main points
// the temporary folder there for the web package's.
const cacheDir = "test-game"

// Owned reports whether a container's labels name a data folder the
// real-game tests in the repository at repo make: under repo's
// .cache/test-game. keys are the labels whose value is the data folder.
func Owned(labels map[string]string, keys []string, repo string) bool {
	for _, k := range keys {
		v, ok := labels[k]
		if !ok {
			continue
		}
		if rel, err := filepath.Rel(filepath.Join(repo, ".cache", cacheDir), v); err == nil && rel != "." && local(rel) {
			return true
		}
	}
	return false
}

func local(rel string) bool {
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

// Sweep force-removes every container, running or not, that Owned picks
// and returns the names it removed.
func Sweep(ctx context.Context, dc *docker.Client, keys []string, repo string) ([]string, error) {
	var removed []string
	var errs []error
	for _, k := range keys {
		list, err := dc.ListContainers(ctx, true, []string{k})
		if err != nil {
			return removed, err
		}
		for _, s := range list {
			if !Owned(s.Labels, keys, repo) {
				continue
			}
			err := dc.RemoveContainer(ctx, s.ID, true)
			if errors.Is(err, docker.ErrConflict) || errors.Is(err, docker.ErrNotFound) {
				continue // a test's own cleanup is already removing it, or has
			}
			if err != nil {
				errs = append(errs, err)
				continue
			}
			removed = append(removed, strings.Join(s.Names, ","))
		}
	}
	return removed, errors.Join(errs...)
}

// nearEnd is how long before the -timeout panic, which would skip the sweep
// after the run, Main starts sweeping every second.
const nearEnd = 15 * time.Second

// Main runs a real-game package's tests between two sweeps, with the
// temporary folder inside the repository's .cache/test-game, so every
// container it sweeps is this checkout's, and removes that folder after the
// run. The last 15 s of a -timeout limit remove this run's live containers
// every second, since the panic skips the sweep after the run.
func Main(m *testing.M, keys ...string) {
	flag.Parse()
	repo, err := RepoRoot()
	if err != nil {
		fmt.Fprintln(os.Stderr, "gametest:", err)
		os.Exit(1)
	}
	host := os.Getenv("DOCKER_HOST")
	if host == "" {
		host = "unix:///var/run/docker.sock"
	}
	dc, err := docker.New(host)
	if err != nil {
		fmt.Fprintln(os.Stderr, "gametest:", err)
		os.Exit(1)
	}
	sweep := func(when string) {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		removed, err := Sweep(ctx, dc, keys, repo)
		if len(removed) > 0 {
			fmt.Fprintf(os.Stderr, "gametest: %s the run, removed test containers %s\n", when, strings.Join(removed, " "))
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "gametest: %s the run, could not sweep test containers: %v\n", when, err)
		}
	}
	base := filepath.Join(repo, ".cache", cacheDir)
	if err := os.MkdirAll(base, 0o750); err != nil {
		fmt.Fprintln(os.Stderr, "gametest:", err)
		os.Exit(1)
	}
	tmp, err := os.MkdirTemp(base, "tmp-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "gametest:", err)
		os.Exit(1)
	}
	if err := os.Setenv("TMPDIR", tmp); err != nil {
		fmt.Fprintln(os.Stderr, "gametest:", err)
		os.Exit(1)
	}
	sweep("before")
	if f := flag.Lookup("test.timeout"); f != nil {
		if limit, ok := f.Value.(flag.Getter).Get().(time.Duration); ok && limit > 2*nearEnd {
			time.AfterFunc(limit-nearEnd, func() {
				for {
					sweep("at the end of")
					time.Sleep(time.Second)
				}
			})
		}
	}
	code := m.Run()
	sweep("after")
	_ = os.RemoveAll(tmp)
	os.Exit(code)
}

// RepoRoot returns the folder holding go.mod, at or above the working folder.
func RepoRoot() (string, error) {
	dir, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", errors.New("go.mod not found above the test's folder")
		}
		dir = parent
	}
}
