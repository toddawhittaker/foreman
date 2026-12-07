package web

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"fmt"
	"io/fs"
	"net/http"
	"path"
	"strings"
	"time"
)

// faviconFile is the static file answered at PathFavicon.
const faviconFile = "icons/favicon.ico"

// Everything the pages load ships inside the binary (SPEC 3.7).
//
//go:embed static
var staticFS embed.FS

type staticFile struct {
	body        []byte
	contentType string
	hash        string
}

// Only these types are served, so SHA256SUMS and anything else stays private.
var staticTypes = map[string]string{
	".css":   "text/css; charset=utf-8",
	".js":    "text/javascript; charset=utf-8",
	".png":   "image/png",
	".ico":   "image/x-icon",
	".woff2": "font/woff2",
	".svg":   "image/svg+xml",
	".webp":  "image/webp",
}

// flags are the languages' flag pictures under static/flags, by language
// (DESIGN 6, "User menu"). They stand beside the language's own name, so
// they are decorative.
var flags = map[string]string{
	"en":      "flags/gb.svg",
	"de":      "flags/de.svg",
	"ru":      "flags/ru.svg",
	"zh-Hans": "flags/cn.svg",
	"fr":      "flags/fr.svg",
	"es":      "flags/es.svg",
	"pl":      "flags/pl.svg",
	"cs":      "flags/cz.svg",
}

// flagURL is the static URL of a language's flag, by its tag.
func (r *Renderer) flagURL(tag string) (string, error) {
	f, ok := flags[tag]
	if !ok {
		return "", fmt.Errorf("no flag for language %q", tag)
	}
	return r.staticURL(f)
}

// loadStatic reads every file under static. The stylesheet's parts under
// static/css are served only joined, as foreman.css.
func (r *Renderer) loadStatic() error {
	add := func(name string, body []byte, ct string) {
		sum := sha256.Sum256(body)
		r.static[name] = staticFile{body: body, contentType: ct, hash: hex.EncodeToString(sum[:])[:16]}
	}
	err := fs.WalkDir(staticFS, "static", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if p == "static/css" {
				return fs.SkipDir
			}
			return nil
		}
		ct, ok := staticTypes[path.Ext(p)]
		if !ok {
			return nil
		}
		body, err := staticFS.ReadFile(p)
		if err != nil {
			return err
		}
		add(strings.TrimPrefix(p, "static/"), body, ct)
		return nil
	})
	if err != nil {
		return err
	}
	css, err := stylesheet()
	if err != nil {
		return err
	}
	add(stylesheetName, css, staticTypes[".css"])
	return nil
}

// staticURL adds the file's content hash, so a new binary with a changed
// file gets a new URL while unchanged files stay cached.
func (r *Renderer) staticURL(name string) (string, error) {
	f, ok := r.static[name]
	if !ok {
		return "", fmt.Errorf("no static file %q", name)
	}
	return PathStatic + name + "?v=" + f.hash, nil
}

// publicStaticURL is staticURL under PathPublicStatic, for the public page
// (SPEC 9.16).
func (r *Renderer) publicStaticURL(name string) (string, error) {
	u, err := r.staticURL(name)
	return PathPublicStatic + strings.TrimPrefix(u, PathStatic), err
}

// publicFlagURL is flagURL under PathPublicStatic.
func (r *Renderer) publicFlagURL(tag string) (string, error) {
	f, ok := flags[tag]
	if !ok {
		return "", fmt.Errorf("no flag for language %q", tag)
	}
	return r.publicStaticURL(f)
}

// PublicStatic serves the files of Static under PathPublicStatic.
func (r *Renderer) PublicStatic() http.HandlerFunc {
	return func(w http.ResponseWriter, req *http.Request) {
		r.serveStatic(w, req, strings.TrimPrefix(req.URL.Path, PathPublicStatic), true)
	}
}

// Static serves the embedded CSS, JavaScript and icons under PathStatic. A
// request carrying the current content hash is cached for a year; any other
// is revalidated.
func (r *Renderer) Static() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.serveStatic(w, req, strings.TrimPrefix(req.URL.Path, PathStatic), false)
	})
}

// Favicon answers the request browsers make at the site root, whatever the
// page's own icon links say.
func (r *Renderer) Favicon() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.serveStatic(w, req, faviconFile, false)
	})
}

// serveStatic answers with one embedded file. public is for the public
// page's copy: it is always revalidated, and an SVG's policy keeps the frame
// refusal of every public answer (SPEC 14.18).
func (r *Renderer) serveStatic(w http.ResponseWriter, req *http.Request, name string, public bool) {
	f, ok := r.static[name]
	if !ok {
		http.NotFound(w, req)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	if f.contentType == staticTypes[".svg"] {
		// A picture opened on its own runs nothing (the flags hold no script).
		csp := "default-src 'none'; style-src 'unsafe-inline'; sandbox"
		if public {
			csp += "; frame-ancestors 'none'"
		}
		h.Set("Content-Security-Policy", csp)
	}
	h.Set("ETag", `"`+f.hash+`"`)
	if req.URL.Query().Get("v") == f.hash && !public {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-cache")
	}
	http.ServeContent(w, req, name, time.Time{}, bytes.NewReader(f.body))
}
