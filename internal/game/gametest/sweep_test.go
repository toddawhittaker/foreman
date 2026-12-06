package gametest

import (
	"path/filepath"
	"testing"
)

func TestOwned(t *testing.T) {
	repo := filepath.FromSlash("/src/foreman")
	tmp := filepath.FromSlash("/tmp")
	const install, preview = "x.install", "x.preview"
	keys := []string{install, preview}
	cases := []struct {
		name   string
		labels map[string]string
		want   bool
	}{
		{"game package data folder", map[string]string{install: "/src/foreman/.cache/test-game/a1b2c3"}, true},
		{"preview of the game package", map[string]string{preview: "/src/foreman/.cache/test-game/a1b2c3"}, true},
		{"web package temp folder", map[string]string{install: "/tmp/TestRealGameAPI123456/001"}, true},
		{"subtest temp folder", map[string]string{preview: "/tmp/TestRealGameCliffs_v2.1987/001"}, true},
		{"a real install", map[string]string{install: "/srv/foreman/data"}, false},
		{"an install under the repository but not the test folder", map[string]string{install: "/src/foreman/.cache/home"}, false},
		{"a folder whose name only starts like the test folder", map[string]string{install: "/src/foreman/.cache/test-game-other/x"}, false},
		{"another checkout's test folder", map[string]string{install: "/src/other/.cache/test-game/a1b2c3"}, false},
		{"another test's temp folder", map[string]string{install: "/tmp/TestSomethingElse1/001"}, false},
		{"temp itself", map[string]string{install: "/tmp"}, false},
		{"outside temp", map[string]string{install: "/TestRealGameX/001"}, false},
		{"an unrelated label", map[string]string{"other": "/src/foreman/.cache/test-game/a1b2c3"}, false},
		{"no labels", nil, false},
	}
	for _, c := range cases {
		labels := map[string]string{}
		for k, v := range c.labels {
			labels[k] = filepath.FromSlash(v)
		}
		if got := Owned(labels, keys, repo, tmp); got != c.want {
			t.Errorf("%s: Owned(%v) = %v, want %v", c.name, c.labels, got, c.want)
		}
	}
}
