package modportal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/toddawhittaker/foreman/internal/modportal/modportaltest"
)

// hexEscape writes every byte of s as %XX in lower case: a spelling of the
// query that neither the literal nor url.QueryEscape matches.
func hexEscape(s string) string {
	var b strings.Builder
	for i := range len(s) {
		fmt.Fprintf(&b, "%%%02x", s[i])
	}
	return b.String()
}

// mustNoUpstream fails when text holds the account, the address or the
// query of the request (SPEC 14.8, 14.10).
func mustNoUpstream(t *testing.T, where, text string) {
	t.Helper()
	for _, bad := range []string{
		modportaltest.Token, modportaltest.Username, hexEscape(modportaltest.Token), hexEscape(modportaltest.Username),
		url.QueryEscape(modportaltest.Token), "token", "username", "/download/", "127.0.0.1", "evil",
	} {
		if strings.Contains(text, bad) {
			t.Errorf("%s: %q holds %q", where, text, bad)
		}
	}
}

// A portal reply can carry the request's query back in a malformed
// redirect, under any escaping. No error, and no warning built from one,
// may repeat it.
func TestDownloadErrorsCarryNoUpstreamText(t *testing.T) {
	reflected := "token=" + hexEscape(modportaltest.Token) + "&username=" + hexEscape(modportaltest.Username)
	for name, h := range map[string]http.HandlerFunc{
		"malformed location": func(w http.ResponseWriter, r *http.Request) {
			w.Header()["Location"] = []string{":evil/?" + reflected}
			w.WriteHeader(http.StatusFound)
		},
		"location with a control character": func(w http.ResponseWriter, r *http.Request) {
			w.Header()["Location"] = []string{"http://evil.example/\x7f?" + reflected + "&raw=" + r.URL.RawQuery}
			w.WriteHeader(http.StatusFound)
		},
		"redirect refused": func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "http://evil.example/x?"+reflected, http.StatusFound)
		},
		"status text": func(w http.ResponseWriter, r *http.Request) {
			hj, _ := w.(http.Hijacker)
			conn, buf, err := hj.Hijack()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			_, _ = buf.WriteString("HTTP/1.1 5x0 " + reflected + "\r\n\r\n")
			_ = buf.Flush()
		},
		"cut short": func(w http.ResponseWriter, r *http.Request) {
			hj, _ := w.(http.Hijacker)
			conn, buf, err := hj.Hijack()
			if err != nil {
				return
			}
			defer func() { _ = conn.Close() }()
			_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Length: 1000\r\n\r\n" + reflected)
			_ = buf.Flush()
			if tc, ok := conn.(*net.TCPConn); ok {
				_ = tc.SetLinger(0)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			c := handlerClient(t, h)
			r := Release{Version: "1.0.0", FileName: "m_1.0.0.zip", DownloadURL: "/download/m/abc", SHA1: "x"}
			err := download(c, r, tempFile(t))
			if err == nil {
				t.Fatal("expected an error")
			}
			if errors.Is(err, ErrChecksum) {
				t.Fatalf("got %v", err)
			}
			mustNoUpstream(t, "error", err.Error())
			var logged bytes.Buffer
			slog.New(slog.NewTextHandler(&logged, nil)).Warn("download a mod", "reason", err.Error())
			mustNoUpstream(t, "warning", logged.String())
		})
	}
}

// A refused release names no portal text: the file name and address come
// from the portal and could carry anything.
func TestRefusedReleaseNamesNoPortalText(t *testing.T) {
	c := NewForTest("http://127.0.0.1:1")
	for _, r := range []Release{
		{Version: "1.0.0", FileName: "evil_token=x_2.0.0.zip", DownloadURL: "/download/m/abc", SHA1: "x"},
		{Version: "1.0.0", FileName: "m_1.0.0.zip", DownloadURL: "http://evil.example/download/?token=x", SHA1: "x"},
	} {
		err := download(c, r, tempFile(t))
		if err == nil {
			t.Fatalf("%+v was accepted", r)
		}
		mustNoUpstream(t, "refusal", err.Error())
	}
}

func TestRequestErrorKeepsItsCategories(t *testing.T) {
	for _, tc := range []struct {
		in   error
		want error
	}{
		{&url.Error{Op: "Get", URL: "x", Err: errLoginRedirect}, ErrUnauthorized},
		{&url.Error{Op: "Get", URL: "x", Err: context.DeadlineExceeded}, ErrUnreachable},
		{&url.Error{Op: "Get", URL: "x", Err: context.Canceled}, context.Canceled},
		{&url.Error{Op: "Get", URL: "x", Err: errTooManyRedirects}, errTooManyRedirects},
		{&url.Error{Op: "Get", URL: "x", Err: errRedirectRefused}, errRedirectRefused},
		{errors.New("token=secret"), ErrUnreachable},
	} {
		err := requestError(tc.in)
		if !errors.Is(err, tc.want) || !errors.Is(err, ErrUnreachable) && !errors.Is(tc.want, ErrUnauthorized) {
			t.Errorf("%v: got %v", tc.in, err)
		}
		if strings.Contains(err.Error(), "secret") || strings.Contains(err.Error(), "x\"") {
			t.Errorf("%v: got %v", tc.in, err)
		}
	}
}
