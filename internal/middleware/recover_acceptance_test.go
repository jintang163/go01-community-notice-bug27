package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"go01-community-notice/internal/model"
)

func TestRecoverReturnsAtomicErrorResponse(t *testing.T) {
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"processing"}`))
		panic("notice response failed after headers were committed")
	})

	handler := Recover()(next)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://community.local/api/notices/n_1", nil)

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("panic response status = %d, want %d; body=%q", rec.Code, http.StatusInternalServerError, rec.Body.String())
	}
	var body model.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("panic response must be one valid JSON error object: %v; body=%q", err, rec.Body.String())
	}
	if body.Code != "internal_error" {
		t.Fatalf("panic response code = %q, want internal_error", body.Code)
	}
}