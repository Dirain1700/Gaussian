package httpui

import (
	"bytes"
	"context"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"gaussian/internal/config"
	"gaussian/internal/jobs"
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
		{"condition", "/api/v1/drafts", "a.GJF", strings.Replace(good, "opt", "freq=readfc", 1), false, 422, `"line":1,"keyword":"freq=readfc"`},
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

type resultStore struct {
	Store
	job jobs.Receipt
}

func (s resultStore) Job(context.Context, string) (jobs.Receipt, error) {
	return s.job, nil
}

func TestFrequencyPageDistinguishesUnavailableAndZeroIR(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	zero := 0.0
	store := resultStore{job: jobs.Receipt{ID: id, Stage: "freq", State: "succeeded", Outcome: &jobs.Outcome{
		Frequency: &jobs.Frequency{Imaginary: 1, Modes: []jobs.Mode{{Wavenumber: -100}, {Wavenumber: 800, IR: &zero}}},
	}}}
	r := httptest.NewRequest("GET", "/jobs/"+id, nil)
	w := httptest.NewRecorder()
	New(store, 128, 0, config.Worker{}).ServeHTTP(w, r)
	html := w.Body.String()
	if w.Code != 200 || !strings.Contains(html, "虚振動が 1 個") ||
		!strings.Contains(html, "<td>-100.0000</td><td>未取得</td>") ||
		!strings.Contains(html, "<td>800.0000</td><td>0.0000</td>") {
		t.Fatalf("%d: %s", w.Code, html)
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

type cancellationStore struct {
	resultStore
	requestedID string
}

func (s *cancellationStore) Cancel(_ context.Context, id string) (string, error) {
	s.requestedID = id
	switch s.job.State {
	case "queued":
		s.job.State = "cancelled"
	case "running":
		s.job.State = "cancelling"
	}
	return s.job.State, nil
}

func TestCancelJobFromDetail(t *testing.T) {
	const id = "00000000-0000-4000-8000-000000000001"
	jobURL := "/jobs/" + id
	target := jobURL + "/cancel"
	for _, tc := range []struct{ before, after, label string }{
		{"queued", "cancelled", "中止済み"},
		{"running", "cancelling", "中止処理中"},
	} {
		t.Run(tc.before, func(t *testing.T) {
			store := &cancellationStore{resultStore: resultStore{job: jobs.Receipt{ID: id, State: tc.before}}}
			handler := New(store, 128, 0, config.Worker{})
			page := httptest.NewRecorder()
			handler.ServeHTTP(page, httptest.NewRequest(http.MethodGet, jobURL, nil))
			cookies := page.Result().Cookies()
			if page.Code != http.StatusOK || len(cookies) != 1 ||
				!strings.Contains(page.Body.String(), `action="`+target+`" method="post"`) ||
				!strings.Contains(page.Body.String(), `name="csrf" value="`+cookies[0].Value+`"`) {
				t.Fatalf("missing cancellation form: %d %s", page.Code, page.Body)
			}

			post := func(token string) *httptest.ResponseRecorder {
				form := url.Values{"csrf": {token}}
				req := httptest.NewRequest(http.MethodPost, target, strings.NewReader(form.Encode()))
				req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
				req.AddCookie(cookies[0])
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				return w
			}
			if w := post("invalid"); w.Code != http.StatusForbidden || store.requestedID != "" {
				t.Fatalf("unverified cancellation reached store: %d", w.Code)
			}
			w := post(cookies[0].Value)
			if w.Code != http.StatusSeeOther || w.Header().Get("Location") != jobURL ||
				store.requestedID != id || store.job.State != tc.after {
				t.Fatalf("cancellation not accepted: %d %s", w.Code, w.Body)
			}
			page = httptest.NewRecorder()
			handler.ServeHTTP(page, httptest.NewRequest(http.MethodGet, jobURL, nil))
			if !strings.Contains(page.Body.String(), tc.label) || strings.Contains(page.Body.String(), target) {
				t.Fatalf("unexpected cancellation status: %s", page.Body)
			}
		})
	}
}
