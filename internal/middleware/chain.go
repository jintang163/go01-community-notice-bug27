package middleware

import (
	"bytes"
	"net/http"
	"time"

	"go01-community-notice/internal/respond"
)

// statusRecorder 捕获响应状态码与字节数，用于日志。
type statusRecorder struct {
	http.ResponseWriter
	status int
	bytes  int
}

func newStatusRecorder(w http.ResponseWriter) *statusRecorder {
	return &statusRecorder{ResponseWriter: w, status: http.StatusOK}
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	n, err := r.ResponseWriter.Write(b)
	r.bytes += n
	return n, err
}

// responseBuffer 缓存响应的状态码、头部与正文，直到 flush 才写入底层 writer。
//
// 用途：Recover 中间件用它包装 ResponseWriter，使处理器"看似"正常写入，
// 实际数据停留在内存。若处理器在写出部分 JSON 后 panic，可丢弃已缓存
// 的成功片段，由 Recover 向底层（尚未被触碰的）writer 写出干净的 500，
// 从而对外提供原子的错误响应——客户端不会看到 200 与半截正文的拼接。
type responseBuffer struct {
	w           http.ResponseWriter
	header      http.Header
	body        bytes.Buffer
	status      int
	wroteHeader bool // 是否已显式或隐式确定状态码。
	flushed     bool // 是否已 flush（防止重复写入）。
}

func newResponseBuffer(w http.ResponseWriter) *responseBuffer {
	return &responseBuffer{
		w:      w,
		header: make(http.Header),
		status: http.StatusOK,
	}
}

func (b *responseBuffer) Header() http.Header { return b.header }

func (b *responseBuffer) WriteHeader(code int) {
	if b.wroteHeader {
		// 与 net/http 一致：忽略后续 WriteHeader 调用。
		return
	}
	b.status = code
	b.wroteHeader = true
}

func (b *responseBuffer) Write(p []byte) (int, error) {
	if !b.wroteHeader {
		// 与 net/http 一致：首次 Write 隐式提交默认 200。
		b.wroteHeader = true
	}
	return b.body.Write(p)
}

// flush 把缓存的状态、头部、正文一次性写入底层 writer。
// 只应调用一次；调用前底层 writer 必须保持未提交状态。
func (b *responseBuffer) flush() error {
	if b.flushed {
		return nil
	}
	b.flushed = true
	dst := b.w.Header()
	for k, vs := range b.header {
		// 复制切片，避免与 buffer 共享底层引用。
		dst[k] = append([]string(nil), vs...)
	}
	b.w.WriteHeader(b.status)
	_, err := b.w.Write(b.body.Bytes())
	return err
}

// LogFunc 标准库 log.Printf 风格的日志函数类型。
type LogFunc func(format string, args ...any)

// Logger 请求日志中间件。记录方法、路径、状态码、耗时、字节数。
func Logger(logf LogFunc) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			rec := newStatusRecorder(w)
			next.ServeHTTP(rec, r)
			if logf != nil {
				logf("%s %s %d %dB %s", r.Method, r.URL.RequestURI(), rec.status, rec.bytes, time.Since(start))
			}
		})
	}
}

// Recover 捕获 panic，返回原子的 500 JSON 错误响应，避免进程崩溃。
//
// 为防止"响应头与部分 JSON 已写出后才 panic"导致状态码无法改写、
// 错误正文与成功片段拼接成无效 JSON，本中间件先以 responseBuffer 缓存
// 处理器的全部输出；处理器正常返回后才 flush 到底层 writer。若发生
// panic，则丢弃缓存的成功片段，直接向底层 writer 写出干净的 500 JSON，
// 客户端不会看到半截成功响应。
func Recover() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			buf := newResponseBuffer(w)
			defer func() {
				if rec := recover(); rec != nil {
					// buf 尚未 flush，底层 writer 未被触碰：丢弃成功片段，
					// 写出干净的 500 JSON。
					respond.Error(w, http.StatusInternalServerError, "internal_error", "服务器内部错误")
					return
				}
				// 正常返回：把缓存的状态/头部/正文提交到底层 writer。
				_ = buf.flush()
			}()
			next.ServeHTTP(buf, r)
		})
	}
}

// Chain 把多个中间件按从外到内的顺序串联。fns[0] 最外层。
func Chain(fns ...func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(h http.Handler) http.Handler {
		for i := len(fns) - 1; i >= 0; i-- {
			if fns[i] == nil {
				continue
			}
			h = fns[i](h)
		}
		return h
	}
}
