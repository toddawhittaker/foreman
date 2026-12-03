package web

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// bigModZip is a mod zip with a stored filler entry of size bytes, so a
// download of it takes a while to drain.
func bigModZip(t *testing.T, name, version string, size int) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create(name + "_" + version + "/info.json")
	if err != nil {
		t.Fatal(err)
	}
	info, _ := json.Marshal(map[string]any{"name": name, "version": version, "factorio_version": "2.0"})
	_, _ = w.Write(info)
	fw, err := zw.CreateHeader(&zip.FileHeader{Name: name + "_" + version + "/filler.bin", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = fw.Write(make([]byte, size))
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// SPEC 9.16, 14.18: an archive that is not identified as a mod, even one
// with a canonical-looking name, is not on the page, not in Download all,
// and not served.
func TestPublicDownloadsOfferOnlyIdentifiedMods(t *testing.T) {
	p := newPublicRig(t, "alpha_1.0.0")
	write := func(file string, b []byte) {
		if err := os.WriteFile(filepath.Join(p.modsDir(p.id), file), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var diag bytes.Buffer
	zw := zip.NewWriter(&diag)
	w, _ := zw.Create("logs/factorio-current.log")
	_, _ = w.Write([]byte("private log"))
	_ = zw.Close()
	write("diagnostics.zip", diag.Bytes())
	write("beta_1.0.0.zip", []byte("not a zip at all"))

	page := p.anon(PathPublicMods)
	if page.StatusCode != http.StatusOK {
		t.Fatalf("page: %d", page.StatusCode)
	}
	for _, file := range []string{"diagnostics", "beta_1.0.0"} {
		if strings.Contains(page.body, file) {
			t.Errorf("the page lists %s", file)
		}
		if rep := p.anon(PublicModFilePath(p.id, file+".zip")); rep.StatusCode != http.StatusNotFound {
			t.Errorf("%s.zip: %d, want 404", file, rep.StatusCode)
		}
	}
	all := p.anon(PublicModsAllPath(p.id))
	got := zipNames(t, []byte(all.body))
	if len(got) != 1 || got["alpha_1.0.0.zip"] == nil {
		t.Errorf("Download all holds %d files, want only alpha_1.0.0.zip", len(got))
	}
}
