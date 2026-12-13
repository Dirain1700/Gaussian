package httpui

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"gaussian/internal/config"
	"gaussian/internal/jobs"
)

type jobListStore struct {
	Store
	list func(string, *string, int) []jobs.ListEntry
}

func (s jobListStore) ListJobs(_ context.Context, state string, before *string, limit int) ([]jobs.ListEntry, error) {
	return s.list(state, before, limit), nil
}

func TestJobListShowsScanProgressAndPagesTheSelectedState(t *testing.T) {
	items := make([]jobs.ListEntry, jobsPageSize+1)
	for i := range items {
		items[i] = jobs.ListEntry{
			ID: fmt.Sprintf("00000000-0000-4000-8000-%012d", i+1), Filename: fmt.Sprintf("scan-%d.gjf", i+1),
			State: "interrupted", Stage: "scan", Created: time.Date(2026, 12, 13, 7, 12, 0, 0, time.UTC),
			ScanCompleted: 255, ScanTotal: 361, Cores: 2, EngineThreads: 4, MemoryMiB: 1024,
		}
	}
	items[0].Title = "<script>untrusted title</script>"
	s := New(jobListStore{list: func(state string, before *string, limit int) []jobs.ListEntry {
		if state != "interrupted" || before != nil || limit != jobsPageSize+1 {
			t.Fatalf("unexpected job list request: %q %v %d", state, before, limit)
		}
		return items
	}}, 128, 0, config.Worker{})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", "/jobs?state=interrupted", nil))
	body := w.Body.String()
	for _, want := range []string{
		`href="/jobs/00000000-0000-4000-8000-000000000001">scan-1.gjf</a>`,
		`value="interrupted" selected>中断</option>`, "&lt;script&gt;untrusted title&lt;/script&gt;",
		"255 / 361 点収束", "2 vCPU分 / 4 スレッド / 1024 MiB", "2026-12-13 07:12",
		`href="/jobs?before=00000000-0000-4000-8000-000000000020&amp;state=interrupted"`,
	} {
		if w.Code != http.StatusOK || !strings.Contains(body, want) {
			t.Fatalf("HTTP %d: missing %q in %s", w.Code, want, body)
		}
	}
	if strings.Contains(body, "scan-21.gjf") {
		t.Fatal("look-ahead row leaked into the current page")
	}
}

func TestJobListRejectsMalformedFiltersBeforeCallingStore(t *testing.T) {
	for _, target := range []string{"/jobs?before=invalid", "/api/v1/jobs?state=invalid"} {
		w := httptest.NewRecorder()
		New(nil, 128, 0, config.Worker{}).ServeHTTP(w, httptest.NewRequest("GET", target, nil))
		if w.Code != http.StatusBadRequest {
			t.Fatalf("%s: got %d, want 400", target, w.Code)
		}
	}
}
