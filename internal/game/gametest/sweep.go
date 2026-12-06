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

// The game package keeps its data under the repository's .cache/test-game;
// the web package's real-game tests keep theirs in t.TempDir.
const (
	cacheDir   = "test-game"
	tempPrefix = "TestRealGame"
)

// Owned reports whether a container's labels name a data folder the
// real-game tests in the repository at repo make: under repo's
// .cache/test-game, or a TestRealGame temporary folder under tmp. keys are
// the labels whose value is the data folder.
func Owned(labels map[string]string, keys []string, repo, tmp string) bool {
	for _, k := range keys {
		v, ok := labels[k]
		if !ok {
			continue
		}
		if rel, err := filepath.Rel(filepath.Join(repo, ".cache", cacheDir), v); err == nil && rel != "." && local(rel) {
			return true
		}
		if rel, err := filepath.Rel(tmp, v); err == nil && local(rel) &&
			strings.HasPrefix(strings.Split(filepath.ToSlash(rel), "/")[0], tempPrefix) {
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
			if !Owned(s.Labels, keys, repo, os.TempDir()) {
				continue
			}
			err := dc.RemoveContainer(ctx, s.ID, true)
			if errors.Is(err, docker.ErrConflict) {
				continue // a test's own cleanup is already removing it
			}
			if err != nil && !errors.Is(err, docker.ErrNotFound) {
				errs = append(errs, err)
				continue
			}
			removed = append(removed, strings.Join(s.Names, ","))
		}
	}
	return removed, errors.Join(errs...)
}

// Main runs a real-game package's tests between two sweeps, and sweeps
// again every few seconds from a minute before the -timeout panic, which
// would skip the sweep after the run.
func Main(m *testing.M, keys ...string) {
	flag.Parse()
	repo, err := repoRoot()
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
	sweep("before")
	if f := flag.Lookup("test.timeout"); f != nil {
		if limit, ok := f.Value.(flag.Getter).Get().(time.Duration); ok && limit > 2*time.Minute {
			time.AfterFunc(limit-time.Minute, func() {
				for {
					sweep("at the end of")
					time.Sleep(5 * time.Second)
				}
			})
		}
	}
	code := m.Run()
	sweep("after")
	os.Exit(code)
}

func repoRoot() (string, error) {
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
