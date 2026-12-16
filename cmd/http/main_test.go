package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/mux"
	"github.com/zhu327/tfengine/internal/config"
)

func TestAuthMiddleware(t *testing.T) {
	nextCalled := false
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		nextCalled = true
		w.WriteHeader(http.StatusOK)
	})
	handler := authMiddleware("secret-token", next)

	t.Run("rejects missing token", func(t *testing.T) {
		nextCalled = false
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("status = %d, want 401", rec.Code)
		}
		if nextCalled {
			t.Error("next handler should not be called")
		}
	})

	t.Run("accepts bearer token", func(t *testing.T) {
		nextCalled = false
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
		req.Header.Set("Authorization", "Bearer secret-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("status = %d, want 200", rec.Code)
		}
		if !nextCalled {
			t.Error("next handler should be called")
		}
	})

	t.Run("accepts api key", func(t *testing.T) {
		nextCalled = false
		req := httptest.NewRequest(http.MethodGet, "/api/v1/tasks", nil)
		req.Header.Set("X-API-Key", "secret-token")
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !nextCalled {
			t.Errorf("status = %d, nextCalled = %v; want 200, true", rec.Code, nextCalled)
		}
	})

	t.Run("health is public", func(t *testing.T) {
		nextCalled = false
		req := httptest.NewRequest(http.MethodGet, "/health", nil)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || !nextCalled {
			t.Errorf("status = %d, nextCalled = %v; want 200, true", rec.Code, nextCalled)
		}
	})
}

func TestNestedFileRoutes(t *testing.T) {
	router := newRouter()
	tests := []struct {
		path     string
		wantFile string
	}{
		{"/api/v1/tasks/t1/files/sub/main.tf", "sub/main.tf"},
		{"/api/v1/tasks/t1/files/sub/main.tf/download", "sub/main.tf"},
	}
	for _, tt := range tests {
		req := httptest.NewRequest(http.MethodGet, tt.path, nil)
		var match mux.RouteMatch
		if !router.Match(req, &match) {
			t.Fatalf("route did not match %s", tt.path)
		}
		if got := match.Vars["file_name"]; got != tt.wantFile {
			t.Errorf("path %s matched file_name %q, want %q", tt.path, got, tt.wantFile)
		}
	}
}

func TestDecodeJSONBodyRejectsTrailingContent(t *testing.T) {
	var dst struct {
		A int `json:"a"`
	}
	for _, body := range []string{`{"a":1} {"a":2}`, `{"a":1} trailing`} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		rec := httptest.NewRecorder()
		if err := decodeJSONBody(rec, req, &dst); err == nil {
			t.Errorf("decodeJSONBody(%q) should reject trailing content", body)
		}
	}
}

func TestDecodeJSONBodyEnforcesLimitForTrailingWhitespace(t *testing.T) {
	var dst struct{}
	body := `{}` + strings.Repeat(" ", maxRequestBodyBytes+1)
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
	rec := httptest.NewRecorder()
	err := decodeJSONBody(rec, req, &dst)
	if err == nil {
		t.Fatal("decodeJSONBody() should reject oversized body")
	}
	if got := decodeErrorStatus(err); got != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", got)
	}
}

func TestIsQueueAvailableUsesConfiguredQueues(t *testing.T) {
	old := cfg
	defer func() { cfg = old }()
	cfg = &config.Config{Asynq: config.AsynqConfig{Queues: map[string]int{"default": 1}}}
	if !isQueueAvailable("default") {
		t.Error("configured default queue should be available")
	}
	if isQueueAvailable("low") {
		t.Error("unconfigured low queue should be rejected")
	}
}

func TestReadinessRouteIsPublic(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := authMiddleware("secret-token", next)
	req := httptest.NewRequest(http.MethodGet, "/ready", nil)
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Errorf("status = %d, want 200 for unauthenticated /ready", rec.Code)
	}
}

func TestParsePagination(t *testing.T) {
	tests := []struct {
		name       string
		target     string
		wantLimit  int
		wantOffset int
		wantErr    bool
	}{
		{"defaults", "/api/v1/tasks", 100, 0, false},
		{"explicit", "/api/v1/tasks?limit=10&offset=5", 10, 5, false},
		{"zero limit uses default", "/api/v1/tasks?limit=0", 100, 0, false},
		{"limit clamped", "/api/v1/tasks?limit=9999", 500, 0, false},
		{"negative limit", "/api/v1/tasks?limit=-1", 0, 0, true},
		{"non-numeric limit", "/api/v1/tasks?limit=abc", 0, 0, true},
		{"negative offset", "/api/v1/tasks?offset=-2", 0, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.target, nil)
			limit, offset, err := parsePagination(req)
			if (err != nil) != tt.wantErr {
				t.Fatalf("parsePagination() err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && (limit != tt.wantLimit || offset != tt.wantOffset) {
				t.Errorf("got (%d, %d), want (%d, %d)", limit, offset, tt.wantLimit, tt.wantOffset)
			}
		})
	}
}

func TestValidStatusAndFileType(t *testing.T) {
	if !validTaskStatus("running") || validTaskStatus("bogus") || validTaskStatus("") {
		t.Error("validTaskStatus mismatch")
	}
	if !validFileType("STATE") || validFileType("bogus") || validFileType("") {
		t.Error("validFileType mismatch")
	}
}

func TestDecodeErrorStatus(t *testing.T) {
	if got := decodeErrorStatus(&http.MaxBytesError{Limit: 10}); got != http.StatusRequestEntityTooLarge {
		t.Errorf("status = %d, want 413", got)
	}
	if got := decodeErrorStatus(assertErr{}); got != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", got)
	}
}

type assertErr struct{}

func (assertErr) Error() string { return "bad json" }
