package httpui

import (
	"errors"
	"net/http"
	"net/url"

	"gaussian/internal/jobs"
)

const jobsPageSize = 20

type jobListView struct {
	Items                         []jobs.ListEntry
	States                        []string
	State, Latest, Older, Refresh string
}

type jobListResponse struct {
	Jobs       []jobs.ListEntry `json:"jobs"`
	NextBefore *string          `json:"next_before"`
}

func (s *Server) jobList(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	page := jobListView{
		States: []string{"", "queued", "running", "cancelling", "cancelled", "succeeded", "failed", "interrupted"},
		State:  query.Get("state"),
	}
	if page.State != "" && jobStateLabel(page.State) == "" {
		s.reject(w, r, http.StatusBadRequest, "job_state", errors.New("状態の指定が正しくありません"))
		return
	}

	var before *string
	cursor := query.Get("before")
	if cursor != "" {
		if !jobs.ValidID(cursor) {
			s.reject(w, r, http.StatusBadRequest, "job_cursor", errors.New("一覧のページ指定が正しくありません"))
			return
		}
		before = &cursor
		page.Latest = jobListURL(page.State, "")
	}
	items, err := s.store.ListJobs(r.Context(), page.State, before, jobsPageSize+1)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	var next *string
	if len(items) > jobsPageSize {
		items = items[:jobsPageSize]
		next = &items[len(items)-1].ID
		page.Older = jobListURL(page.State, *next)
	}
	if api(r) {
		if items == nil {
			items = []jobs.ListEntry{}
		}
		writeJSON(w, http.StatusOK, jobListResponse{Jobs: items, NextBefore: next})
		return
	}
	page.Items = items
	page.Refresh = jobListURL(page.State, cursor)
	s.render(w, http.StatusOK, "job-list", view{Jobs: &page})
}

func jobListURL(state, cursor string) string {
	query := url.Values{}
	if state != "" {
		query.Set("state", state)
	}
	if cursor != "" {
		query.Set("before", cursor)
	}
	return (&url.URL{Path: "/jobs", RawQuery: query.Encode()}).String()
}

func jobStateLabel(state string) string {
	switch state {
	case "queued":
		return "待機中"
	case "running":
		return "計算中"
	case "cancelling":
		return "中止処理中"
	case "cancelled":
		return "中止済み"
	case "succeeded":
		return "計算完了"
	case "failed":
		return "失敗"
	case "interrupted":
		return "中断"
	default:
		return ""
	}
}

func jobStageLabel(stage string) string {
	switch stage {
	case "single_point":
		return "単一点"
	case "opt":
		return "Opt"
	case "freq":
		return "Freq"
	case "opt_freq":
		return "Opt+Freq"
	case "scan":
		return "緩和Scan"
	default:
		return stage
	}
}
