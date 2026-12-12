package httpui

import (
	"bytes"
	"gaussian/internal/config"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A nil store makes it a test failure if rejected input ever reaches persistence.
func TestRejectedUpload(t *testing.T) {
	const good = "# opt b3lyp/6-31g(d)\n\nHydrogen\n\n0 1\nH 0 0 0\nH 0 0 .74\n"
	for _, tc := range []struct {
		name, url, file, content string
		twice                    bool
		code                     int
		detail                   string
	}{
		{"duplicate", "/api/v1/drafts", "a.gjf", good, true, 400, "duplicate"},
		{"size", "/api/v1/drafts", "a.gjf", strings.Repeat("x", 129), false, 413, "too_large"},
		{"empty", "/api/v1/drafts", "a.gjf", "", false, 400, "missing_input"},
		{"extension", "/api/v1/drafts", "a.txt", good, false, 415, "extension"},
		{"condition", "/api/v1/drafts", "a.GJF", strings.Replace(good, "opt", "freq", 1), false, 422, `"line":1,"keyword":"freq"`},
		{"csrf", "/drafts", "a.gjf", good, false, 403, "フォーム"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			m := multipart.NewWriter(&buf)
			if err := m.WriteField("engine", "psi4"); err != nil {
				t.Fatal(err)
			}
			n := 1
			if tc.twice {
				n++
			}
			for range n {
				p, err := m.CreateFormFile("file", tc.file)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := p.Write([]byte(tc.content)); err != nil {
					t.Fatal(err)
				}
			}
			if err := m.Close(); err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodPost, tc.url, &buf)
			r.Header.Set("Content-Type", m.FormDataContentType())
			w := httptest.NewRecorder()
			New(nil, 128, 0, config.Worker{}).ServeHTTP(w, r)
			if w.Code != tc.code || !strings.Contains(w.Body.String(), tc.detail) {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestCrossOriginAPIRejectedAsJSON(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/api/v1/drafts", nil)
	r.Header.Set("Sec-Fetch-Site", "cross-site")
	r.Header.Set("Origin", "https://other.example")
	w := httptest.NewRecorder()
	New(nil, 128, 0, config.Worker{}).ServeHTTP(w, r)
	if w.Code != http.StatusForbidden || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("got %d %s: %s", w.Code, w.Header().Get("Content-Type"), w.Body.String())
	}
}

func TestDuplicateRegistrationFieldRejected(t *testing.T) {
	r := httptest.NewRequest(http.MethodPost, "/jobs", strings.NewReader("draft_id=one&draft_id=two"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	New(nil, 128, 0, config.Worker{}).ServeHTTP(w, r)
	if w.Code != http.StatusBadRequest {
		t.Fatalf("duplicate field reached registration: %d %s", w.Code, w.Body.String())
	}
}
