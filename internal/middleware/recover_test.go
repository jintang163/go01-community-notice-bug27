package middleware

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"go01-community-notice/internal/respond"
)

// panicHandler 写出状态码与部分成功 JSON 后 panic，模拟 bug 描述场景。
func panicHandler(w http.ResponseWriter, r *http.Request) {
	// 写头部与部分成功正文——旧实现会把这些直接落到底层 writer。
	respond.JSON(w, http.StatusOK, map[string]string{"partial": "ok"})
	// 正文已"开始写出"后 panic。
	panic("boom")
}

func TestRecoverPanicAfterWriteReturnsAtomic500(t *testing.T) {
	wrapped := Recover()(http.HandlerFunc(panicHandler))
	req := httptest.NewRequest(http.MethodGet, "/api/anything", nil)
	rec := httptest.NewRecorder()

	wrapped.ServeHTTP(rec, req)

	// 必须是 500，而非残留的 200。
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected status %d, got %d (body=%q)", http.StatusInternalServerError, rec.Code, rec.Body.String())
	}

	// Content-Type 必须是 JSON。
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("expected application/json Content-Type, got %q", ct)
	}

	// 正文必须是合法的单个错误对象，而非成功片段+错误对象的拼接。
	var errResp struct {
		Code    string `json:"code"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("response body is not valid JSON: %v (body=%q)", err, rec.Body.String())
	}
	if errResp.Code != "internal_error" {
		t.Fatalf("expected code internal_error, got %q (body=%q)", errResp.Code, rec.Body.String())
	}

	// 确保没有残留的成功片段：正文不应包含 "partial"。
	if strings.Contains(rec.Body.String(), "partial") {
		t.Fatalf("response leaked partial success body: %q", rec.Body.String())
	}
}

func TestRecoverNoPanicPassesThrough(t *testing.T) {
	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusCreated, map[string]string{"ok": "1"})
	})
	wrapped := Recover()(h)
	req := httptest.NewRequest(http.MethodPost, "/api/x", nil)
	rec := httptest.NewRecorder()

	wrapped.ServeHTTP(rec, req)

	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 to pass through, got %d", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Fatalf("expected Content-Type preserved, got %q", ct)
	}
	var m map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		t.Fatalf("expected valid JSON body, got err=%v body=%q", err, rec.Body.String())
	}
	if m["ok"] != "1" {
		t.Fatalf("expected body ok=1, got %q", rec.Body.String())
	}
}

// TestRecoverWithLogger 验证 Recover 的缓冲不破坏 Logger 的统计：
// Logger 仍能记录到正确的状态码与字节数（即使底层 writer 被缓冲到正常返回才落盘）。
func TestRecoverWithLogger(t *testing.T) {
	var logged bool
	logf := func(format string, args ...any) {
		logged = true
		// 格式: "%s %s %d %dB %s" → method, path, status, bytes, elapsed
		// 断言状态码为 201（成功路径），证明 Logger 读到了缓冲阶段记录的值。
		if len(args) < 3 {
			t.Fatalf("logger args too few: %v", args)
		}
		if status, ok := args[2].(int); !ok || status != http.StatusCreated {
			t.Errorf("logger recorded status %v, want %d", args[2], http.StatusCreated)
		}
	}

	h := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		respond.JSON(w, http.StatusCreated, map[string]string{"ok": "1"})
	})
	// 组合顺序与 server.New 一致：Recover 外、Logger 内。
	wrapped := Chain(Recover(), Logger(logf))(h)
	req := httptest.NewRequest(http.MethodPost, "/api/x", nil)
	rec := httptest.NewRecorder()

	wrapped.ServeHTTP(rec, req)

	if !logged {
		t.Fatal("logger was not invoked")
	}
	if rec.Code != http.StatusCreated {
		t.Fatalf("expected 201 flushed to client, got %d", rec.Code)
	}
}

// TestRecoverWithLoggerPanic 验证 panic 时 Logger 不会输出错误统计，
// 且客户端仍收到原子的 500。
func TestRecoverWithLoggerPanic(t *testing.T) {
	logf := func(format string, args ...any) {
		// Logger 位于 Recover 内层，panic 会在 Logger 记录前传播出去，
		// 故此处不应被调用。
		t.Errorf("logger should not be called on panic, got: "+format, args...)
	}

	wrapped := Chain(Recover(), Logger(logf))(http.HandlerFunc(panicHandler))
	req := httptest.NewRequest(http.MethodGet, "/api/anything", nil)
	rec := httptest.NewRecorder()

	wrapped.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500, got %d (body=%q)", rec.Code, rec.Body.String())
	}
	var errResp struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &errResp); err != nil {
		t.Fatalf("expected valid JSON error, got err=%v body=%q", err, rec.Body.String())
	}
	if errResp.Code != "internal_error" {
		t.Fatalf("expected code internal_error, got %q", errResp.Code)
	}
}
