package modportal

import "testing"

func TestModNewest(t *testing.T) {
	r := func(v, line, file string) Release { return Release{Version: v, FactorioVersion: line, FileName: file} }
	below := func(max string) func(string) bool { return func(v string) bool { return v < max } }
	tests := []struct {
		name     string
		releases []Release
		ok       func(string) bool
		want     string // FileName of the release, "" for nil
	}{
		{"empty", nil, nil, ""},
		{"oldest first", []Release{r("1.0.0", "2.0", "a"), r("1.2.0", "2.0", "b")}, nil, "b"},
		{"newest first", []Release{r("1.2.0", "2.0", "b"), r("1.0.0", "2.0", "a")}, nil, "b"},
		{"numeric, not text, order", []Release{r("1.10.0", "2.0", "b"), r("1.9.0", "2.0", "a")}, nil, "b"},
		{"other line skipped", []Release{r("1.0.0", "2.0", "a"), r("1.5.0", "2.1", "b")}, nil, "a"},
		{"ok skips the newest", []Release{r("1.0.0", "2.0", "a"), r("1.1.0", "2.1", "x"), r("1.2.0", "2.0", "b")}, below("1.2"), "a"},
		{"ok refuses all", []Release{r("1.0.0", "2.0", "a")}, below("0"), ""},
		{"one version twice: the later", []Release{r("1.0.0", "2.0", "a"), r("1.0.0", "2.0", "b")}, nil, "b"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := Mod{Releases: tc.releases}.Newest("2.0", tc.ok)
			switch {
			case tc.want == "" && got != nil:
				t.Errorf("got %+v, want nil", got)
			case tc.want != "" && (got == nil || got.FileName != tc.want):
				t.Errorf("got %+v, want %s", got, tc.want)
			}
		})
	}
}
