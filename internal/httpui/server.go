// Package httpui serves the same validation/registration workflow as HTML and JSON.
package httpui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"log"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"gaussian/internal/config"
	"gaussian/internal/input"
	"gaussian/internal/jobs"
)

type Store interface {
	Save(context.Context, *jobs.Draft, []byte) error
	Get(context.Context, string) (jobs.Draft, error)
	Submit(context.Context, jobs.Confirmation, string, int) (string, bool, error)
	Job(context.Context, string) (jobs.Receipt, error)
	Cancel(context.Context, string) (string, error)
	ListJobs(context.Context, string, *string, int) ([]jobs.ListEntry, error)
	Points(context.Context, string) ([]jobs.ScanPoint, error)
	Point(context.Context, string, int) (jobs.ScanPoint, error)
}
type Server struct {
	settings config.Worker
	store    Store
	maxBytes int64
	lifetime time.Duration
	template *template.Template
}

//go:embed *.gohtml assets
var files embed.FS

func New(store Store, limit int64, lifetime time.Duration, settings config.Worker) http.Handler {
	pages := template.New("pages").Funcs(template.FuncMap{"formatIR": formatIR, "jobStage": jobStageLabel, "jobState": jobStateLabel})
	s := &Server{settings, store, limit, lifetime, template.Must(pages.ParseFS(files, "*.gohtml"))}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", s.home)
	static, err := fs.Sub(files, "assets")
	if err != nil {
		panic(err)
	}
	mux.Handle("GET /assets/", http.StripPrefix("/assets/", http.FileServerFS(static)))
	mux.HandleFunc("GET /api/v1/jobs/{id}/points", s.scanData)
	mux.HandleFunc("GET /api/v1/jobs/{id}/{format}", func(w http.ResponseWriter, r *http.Request) {
		if r.PathValue("format") != "scan.csv" {
			http.NotFound(w, r)
			return
		}
		s.scanData(w, r)
	})
	mux.HandleFunc("GET /api/v1/jobs/{id}/points/{index}/{format}", func(w http.ResponseWriter, r *http.Request) {
		switch r.PathValue("format") {
		case "structure", "structure.xyz":
			s.pointStructure(w, r)
		default:
			http.NotFound(w, r)
		}
	})
	for _, prefix := range []string{"", "/api/v1"} {
		mux.HandleFunc("POST "+prefix+"/drafts", s.upload)
		mux.HandleFunc("GET "+prefix+"/drafts/{id}", s.preview)
		mux.HandleFunc("POST "+prefix+"/jobs", s.submit)
		mux.HandleFunc("GET "+prefix+"/jobs", s.jobList)
		mux.HandleFunc("GET "+prefix+"/jobs/{id}", s.job)
		mux.HandleFunc("POST "+prefix+"/jobs/{id}/cancel", s.cancelJob)
	}
	origin := http.NewCrossOriginProtection()
	origin.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.reject(w, r, http.StatusForbidden, "origin", errors.New("別のサイトからの送信は受け付けません"))
	}))
	protected := origin.Handler(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self'; img-src 'self' data:; form-action 'self'; frame-ancestors 'none'; base-uri 'none'")
		ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
		defer cancel()
		protected.ServeHTTP(w, r.WithContext(ctx))
	})
}

func formatIR(value *float64) string {
	if value == nil {
		return "未取得"
	}
	return fmt.Sprintf("%.4f", *value)
}

type view struct {
	CSRF, Key string
	MaxHours  int
	MaxBytes  int64
	Draft     *jobs.Draft
	Job       *jobs.Receipt
	Jobs      *jobListView
	Error     string
}

func (s *Server) render(w http.ResponseWriter, status int, name string, v view) {
	var buf bytes.Buffer
	if err := s.template.ExecuteTemplate(&buf, name, v); err != nil {
		log.Print("template error: ", err)
		http.Error(w, "表示できません", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = buf.WriteTo(w)
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		log.Print("response write failed")
	}
}
func api(r *http.Request) bool { return strings.HasPrefix(r.URL.Path, "/api/v1/") }
func csrf(w http.ResponseWriter, r *http.Request) string {
	if c, err := r.Cookie("gaussian_csrf"); err == nil && len(c.Value) == 64 {
		if _, err := hex.DecodeString(c.Value); err == nil {
			return c.Value
		}
	}
	var b [32]byte
	rand.Read(b[:])
	token := hex.EncodeToString(b[:])
	http.SetCookie(w, &http.Cookie{Name: "gaussian_csrf", Value: token, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode})
	return token
}
func validToken(r *http.Request, token string) bool {
	c, err := r.Cookie("gaussian_csrf")
	return err == nil && len(token) == 64 && subtle.ConstantTimeCompare([]byte(c.Value), []byte(token)) == 1
}
func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	s.render(w, 200, "upload", view{CSRF: csrf(w, r), MaxBytes: s.maxBytes})
}

type diagnostic struct {
	Code     string  `json:"code"`
	Severity string  `json:"severity"`
	Message  string  `json:"message"`
	Line     *int    `json:"line"`
	Keyword  *string `json:"keyword"`
}

func (s *Server) reject(w http.ResponseWriter, r *http.Request, status int, code string, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		status, code, err = 413, "too_large", errors.New("送信サイズが上限を超えています")
	}
	d := diagnostic{Code: code, Severity: "error", Message: err.Error()}
	var invalid *input.Diagnostic
	if errors.As(err, &invalid) {
		d.Line = &invalid.Line
		d.Message = invalid.Message
		if invalid.Keyword != "" {
			d.Keyword = &invalid.Keyword
		}
	}
	if api(r) {
		writeJSON(w, status, map[string]any{"diagnostics": []diagnostic{d}})
		return
	}
	s.render(w, status, "error", view{Error: err.Error()})
}
func (s *Server) storeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, jobs.ErrMissing):
		s.reject(w, r, 404, "not_found", errors.New("対象が見つかりません"))
	case errors.Is(err, jobs.ErrExpired):
		s.reject(w, r, 410, "expired", errors.New("下書きの期限が切れました。ファイルを再選択してください"))
	case errors.Is(err, jobs.ErrConflict):
		s.reject(w, r, 409, "conflict", errors.New("確認条件が一致しません。下書きを開き直してください"))
	case errors.Is(err, jobs.ErrScanHessianUpdate):
		s.reject(w, r, 422, "scan_hessian_update", errors.New("ヘッセ行列の更新方式はScanでのみ指定できます。標準（BFGS）か更新なし（NONE）を選んでください"))
	default:
		s.reject(w, r, 503, "storage_unavailable", errors.New("保存結果を確認できません。しばらくしてから同じ操作を再試行してください"))
	}
}

func (s *Server) upload(w http.ResponseWriter, r *http.Request) {
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "multipart/form-data" {
		s.reject(w, r, 415, "media_type", errors.New("multipart/form-data が必要です"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, s.maxBytes+64*1024)
	reader, err := r.MultipartReader()
	if err != nil {
		s.reject(w, r, 400, "multipart", err)
		return
	}
	var raw []byte
	var name, engine, token string
	seen := map[string]bool{}
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			s.reject(w, r, 400, "multipart", err)
			return
		}
		key := part.FormName()
		if seen[key] {
			s.reject(w, r, 400, "duplicate", errors.New("項目は1回だけ指定してください"))
			return
		}
		seen[key] = true
		switch key {
		case "file":
			name = path.Base(strings.ReplaceAll(part.FileName(), "\\", "/"))
			if part.FileName() == "" {
				s.reject(w, r, 400, "missing_file", errors.New("ファイルを選択してください"))
				return
			}
			if !utf8.ValidString(name) || strings.ContainsRune(name, 0) || !strings.EqualFold(path.Ext(name), ".gjf") {
				s.reject(w, r, 415, "extension", errors.New(".gjf ファイルを選択してください"))
				return
			}
			raw, err = io.ReadAll(io.LimitReader(part, s.maxBytes+1))
			if int64(len(raw)) > s.maxBytes {
				s.reject(w, r, 413, "too_large", errors.New("GJFファイルが上限を超えています"))
				return
			}
		case "engine", "csrf":
			if part.FileName() != "" || (key == "csrf" && api(r)) {
				s.reject(w, r, 400, "field", errors.New("不正なフォーム項目です"))
				return
			}
			var val []byte
			val, err = io.ReadAll(io.LimitReader(part, 129))
			if len(val) > 128 {
				s.reject(w, r, 400, "field", errors.New("フォーム項目が長すぎます"))
				return
			}
			if key == "engine" {
				engine = string(val)
			} else {
				token = string(val)
			}
		default:
			s.reject(w, r, 400, "field", errors.New("未対応のフォーム項目です"))
			return
		}
		if err != nil {
			s.reject(w, r, 400, "multipart", err)
			return
		}
	}
	if _, err = io.Copy(io.Discard, r.Body); err != nil {
		s.reject(w, r, 400, "multipart", err)
		return
	}
	if !api(r) && !validToken(r, token) {
		s.reject(w, r, 403, "csrf", errors.New("フォームを開き直してください"))
		return
	}
	if !seen["engine"] || len(raw) == 0 {
		s.reject(w, r, 400, "missing_input", errors.New("エンジンと空でないGJFが必要です"))
		return
	}
	if engine != "psi4" {
		s.reject(w, r, 422, "engine", errors.New("未対応のエンジンです"))
		return
	}
	parsed, err := input.ParseGJF(raw)
	if err != nil {
		s.reject(w, r, 422, "invalid_gjf", err)
		return
	}
	draft := jobs.NewDraft(name, raw, parsed, time.Now().UTC().Add(s.lifetime), s.settings.Resources, s.settings.DefaultHours, s.settings.Policy())
	if err = s.store.Save(r.Context(), &draft, raw); err != nil {
		s.storeError(w, r, err)
		return
	}
	if api(r) {
		w.Header().Set("Location", "/api/v1/drafts/"+draft.ID)
		writeJSON(w, 201, draft)
		return
	}
	http.Redirect(w, r, "/drafts/"+draft.ID, http.StatusSeeOther)
}
func (s *Server) preview(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !jobs.ValidID(id) {
		s.storeError(w, r, jobs.ErrMissing)
		return
	}
	d, err := s.store.Get(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	d.CanSubmit = d.JobID == nil && d.Policy == s.settings.Policy()
	if api(r) {
		writeJSON(w, 200, d)
		return
	}
	var key [16]byte
	rand.Read(key[:])
	key[6] = key[6]&0x0f | 0x40
	key[8] = key[8]&0x3f | 0x80
	s.render(w, 200, "draft", view{MaxHours: s.settings.MaxHours, Draft: &d, CSRF: csrf(w, r), Key: fmt.Sprintf("%x-%x-%x-%x-%x", key[:4], key[4:6], key[6:8], key[8:10], key[10:])})
}
func (s *Server) submit(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 16*1024)
	media, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	var c jobs.Confirmation
	if api(r) {
		if media != "application/json" {
			s.reject(w, r, 415, "media_type", errors.New("JSONが必要です"))
			return
		}
		dec := json.NewDecoder(r.Body)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&c); err != nil {
			s.reject(w, r, 400, "json", err)
			return
		}
		if err := dec.Decode(new(any)); err != io.EOF {
			s.reject(w, r, 400, "json", errors.New("JSONは1件だけ指定してください"))
			return
		}
	} else {
		if media != "application/x-www-form-urlencoded" {
			s.reject(w, r, 415, "media_type", errors.New("登録フォームが必要です"))
			return
		}
		if err := r.ParseForm(); err != nil {
			s.reject(w, r, 400, "form", err)
			return
		}
		f := r.PostForm
		allowed := map[string]bool{"csrf": true, "draft_id": true, "conditions_version": true,
			"idempotency_key": true, "revision": true, "cores": true, "engine_threads": true,
			"job_memory_mib": true, "engine_memory_mib": true, "time_limit_hours": true, "scan_hessian_update": true}
		for key, values := range f {
			if !allowed[key] || len(values) != 1 {
				s.reject(w, r, 400, "form", errors.New("登録フォームに未知または重複した項目があります"))
				return
			}
		}
		if !validToken(r, f.Get("csrf")) {
			s.reject(w, r, 403, "csrf", errors.New("フォームを開き直してください"))
			return
		}
		c.DraftID = f.Get("draft_id")
		c.Policy = f.Get("conditions_version")
		c.Key = f.Get("idempotency_key")
		c.ScanHessianUpdate = jobs.ScanHessianUpdate(f.Get("scan_hessian_update"))
		numbers := map[string]*int{"revision": &c.Revision, "cores": &c.Resources.Cores, "job_memory_mib": &c.Resources.MemoryMiB, "engine_memory_mib": &c.Resources.InternalMiB, "time_limit_hours": &c.Hours}
		if f.Has("engine_threads") {
			numbers["engine_threads"] = &c.Resources.EngineThreads
		}
		for key, dest := range numbers {
			n, err := strconv.Atoi(f.Get(key))
			if err != nil {
				s.reject(w, r, 400, "form", errors.New("登録条件が不足しています"))
				return
			}
			*dest = n
		}
	}
	if !jobs.ValidID(c.DraftID) || !jobs.ValidID(c.Key) || c.Hours < 1 || c.Hours > jobs.MaxHours {
		s.reject(w, r, 400, "confirmation", errors.New("登録IDまたは時間上限が不正です"))
		return
	}
	id, created, err := s.store.Submit(r.Context(), c, s.settings.Policy(), s.settings.MaxHours)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if api(r) {
		status := 200
		if created {
			status = 201
		}
		w.Header().Set("Location", "/api/v1/jobs/"+id)
		writeJSON(w, status, map[string]string{"job_id": id})
		return
	}
	http.Redirect(w, r, "/jobs/"+id, http.StatusSeeOther)
}
func (s *Server) job(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !jobs.ValidID(id) {
		s.storeError(w, r, jobs.ErrMissing)
		return
	}
	j, err := s.store.Job(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if api(r) {
		writeJSON(w, 200, j)
		return
	}
	v := view{Job: &j}
	if j.State == "queued" || j.State == "running" {
		v.CSRF = csrf(w, r)
	}
	s.render(w, 200, "job", v)
}

func (s *Server) cancelJob(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !jobs.ValidID(id) {
		s.storeError(w, r, jobs.ErrMissing)
		return
	}
	if !api(r) {
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if err := r.ParseForm(); err != nil {
			s.reject(w, r, http.StatusBadRequest, "form", err)
			return
		}
		if !validToken(r, r.PostForm.Get("csrf")) {
			s.reject(w, r, http.StatusForbidden, "csrf", errors.New("ジョブ詳細を開き直してください"))
			return
		}
	}
	state, err := s.store.Cancel(r.Context(), id)
	if err != nil {
		s.storeError(w, r, err)
		return
	}
	if api(r) {
		status := http.StatusOK
		if state == "cancelling" {
			status = http.StatusAccepted
		}
		writeJSON(w, status, map[string]string{"job_id": id, "state": state})
		return
	}
	http.Redirect(w, r, "/jobs/"+id, http.StatusSeeOther)
}
