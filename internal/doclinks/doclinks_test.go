// Package doclinks holds one test: every link from README.md into a
// Markdown file under docs/ must point at a file that exists and, when it
// has a #anchor, at a heading that exists in that file. It has no other
// code, so it sits in its own package instead of in one that ships.
package doclinks

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode"
)

// A Markdown link is [text](target); an HTML link is href="target".
var linkPattern = regexp.MustCompile(`\]\(([^)\s]+)\)|href="([^"]+)"`)

// anchorsOf returns the anchor GitHub gives each heading in a Markdown
// document: lowercase, punctuation dropped, spaces turned into hyphens,
// and -1, -2 and so on added to a heading whose anchor was already taken.
// Lines inside fenced code blocks are not headings.
func anchorsOf(markdown string) map[string]bool {
	anchors := map[string]bool{}
	seen := map[string]int{}
	inFence := false
	for _, line := range strings.Split(markdown, "\n") {
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence || !strings.HasPrefix(line, "#") {
			continue
		}
		text := strings.TrimLeft(line, "#")
		if text == line || !strings.HasPrefix(text, " ") {
			continue
		}
		anchor := slug(text)
		if n := seen[anchor]; n > 0 {
			anchors[anchor+"-"+strconv.Itoa(n)] = true
		} else {
			anchors[anchor] = true
		}
		seen[anchor]++
	}
	return anchors
}

var inlineLink = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)

// slug turns heading text into a GitHub anchor.
func slug(heading string) string {
	heading = strings.TrimSpace(heading)
	heading = strings.TrimRight(heading, "# ")
	heading = inlineLink.ReplaceAllString(heading, "$1")
	var b strings.Builder
	for _, r := range strings.ToLower(heading) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}

func TestAnchorsFollowGitHubRules(t *testing.T) {
	doc := "# Title\n\n## Foreman's settings\n\n## 19. Upgrade Foreman\n\n" +
		"```sh\n# not a heading\n```\n\n### Users\n\n### Users\n\n## The `x` [link](a.md)\n"
	want := []string{"title", "foremans-settings", "19-upgrade-foreman", "users", "users-1", "the-x-link"}
	got := anchorsOf(doc)
	for _, a := range want {
		if !got[a] {
			t.Errorf("anchor %q missing from %v", a, got)
		}
	}
	if got["not-a-heading"] {
		t.Error("a line inside a code fence was read as a heading")
	}
}

func TestReadmeLinksIntoDocsResolve(t *testing.T) {
	// The repository root, read as an fs.FS: a link can only name a file
	// inside it, since fs paths refuse "..".
	root := os.DirFS(filepath.Join("..", ".."))
	readme, err := fs.ReadFile(root, "README.md")
	if err != nil {
		t.Fatal(err)
	}
	cache := map[string]map[string]bool{}
	checked := 0
	for _, m := range linkPattern.FindAllStringSubmatch(string(readme), -1) {
		link := m[1] + m[2]
		file, anchor, _ := strings.Cut(link, "#")
		if !strings.HasPrefix(file, "docs/") || !strings.HasSuffix(file, ".md") {
			continue
		}
		checked++
		anchors, ok := cache[file]
		if !ok {
			body, err := fs.ReadFile(root, file)
			if err != nil {
				t.Errorf("README.md link %q: %v", link, err)
				continue
			}
			anchors = anchorsOf(string(body))
			cache[file] = anchors
		}
		if anchor != "" && !anchors[anchor] {
			t.Errorf("README.md link %q: %s has no heading with the anchor #%s", link, file, anchor)
		}
	}
	if checked == 0 {
		t.Error("README.md has no links into docs/*.md; the link pattern is probably wrong")
	}
	t.Logf("checked %d links into docs/", checked)
}
