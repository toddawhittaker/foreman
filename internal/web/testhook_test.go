package web

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/world"
)

// The free-space hook makes every reading report its value, so the e2e
// tests reach the low-disk warning (SPEC 8.13), and restore puts the disk's
// own reading back.
func TestFreeBytesHook(t *testing.T) {
	env := func(v string) func(string) string {
		return func(k string) string {
			if k == testHookFreeBytes {
				return v
			}
			return ""
		}
	}
	dir := t.TempDir()
	restore, err := applyTestHooks(true, env("3000000000"))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := world.FreeBytes(dir); err != nil || n != 3_000_000_000 {
		t.Errorf("with the hook, free = %d, %v", n, err)
	}
	restore()
	if n, _ := world.FreeBytes(dir); n == 3_000_000_000 {
		t.Error("restore left the hook's reading")
	}

	if _, err := applyTestHooks(true, env("lots")); err == nil || !strings.Contains(err.Error(), testHookFreeBytes) {
		t.Errorf("a value that is not a number: %v", err)
	}
	if restore, err := applyTestHooks(true, env("")); err != nil {
		t.Errorf("no value: %v", err)
	} else {
		restore()
	}
}

// Off, the hooks read nothing and change nothing, whatever the environment
// holds; only a build with the e2ehooks tag turns them on.
func TestTestHooksOff(t *testing.T) {
	asked := false
	restore, err := applyTestHooks(false, func(string) string { asked = true; return "1" })
	restore()
	if err != nil || asked {
		t.Errorf("off, the hooks read the environment (err %v)", err)
	}
	if n, _ := world.FreeBytes(t.TempDir()); n == 1 {
		t.Error("off, the hook changed the free space")
	}
}

// The image is built without the e2ehooks tag, so the hooks are never in
// a production build.
func TestTheImageLeavesTheTestHooksOut(t *testing.T) {
	b, err := os.ReadFile("../../Dockerfile")
	if err != nil {
		t.Fatal(err)
	}
	builds := regexp.MustCompile(`(?s)go build.*?-o /out/foreman`).FindAllString(string(b), -1)
	if len(builds) != 1 {
		t.Fatalf("the Dockerfile has %d builds of Foreman, want 1", len(builds))
	}
	if strings.Contains(builds[0], "-tags") || strings.Contains(builds[0], "e2ehooks") {
		t.Errorf("the image's build sets tags: %s", builds[0])
	}
}
