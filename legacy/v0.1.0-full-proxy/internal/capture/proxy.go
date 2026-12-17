package capture

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"request-audit/internal/store"
)

const replayHeader = "X-Request-Audit-Replay-Of"
const requestIDHeader = "X-Oneapi-Request-Id"

type Config struct {
	Upstream          *url.URL
	Store             *store.Store
	MaxBodyBytes      int64
	MaxActiveCaptures int
}

type Proxy struct {
	reverse *httputil.ReverseProxy
	store   *store.Store
	maxBody int64
	active  chan struct{}
}

type stateKey struct{}

type captureState struct {
	mu                  sync.Mutex
	started             time.Time
	requestHeaders      map[string][]string
	responseHeaders     map[string][]string
	requestBody         *limitedBuffer
	responseBody        *limitedBuffer
	status              int
	responseContentType string
	responseStream      bool
	requestID           string
	replayOf            string
	clientIP            string
	captureSkipped      bool
}

type limitedBuffer struct {
	buf       bytes.Buffer
	limit     int64
	total     int64
	truncated bool
}

func (b *limitedBuffer) add(p []byte) {
	b.total += int64(len(p))
	remaining := b.limit - int64(b.buf.Len())
	if remaining > 0 {
		n := int64(len(p))
		if n > remaining {
			n = remaining
		}
		_, _ = b.buf.Write(p[:n])
	}
	if int64(b.buf.Len()) < b.total {
		b.truncated = true
	}
}

func New(cfg Config) (*Proxy, error) {
	if cfg.Upstream == nil || cfg.Store == nil {
		return nil, http.ErrServerClosed
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = 64 << 20
	}
	if cfg.MaxActiveCaptures <= 0 {
		cfg.MaxActiveCaptures = 4
	}
	p := &Proxy{store: cfg.Store, maxBody: cfg.MaxBodyBytes, active: make(chan struct{}, cfg.MaxActiveCaptures)}
	rp := httputil.NewSingleHostReverseProxy(cfg.Upstream)
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true // Keep the captured HTTP entity bytes unchanged.
	rp.Transport = transport
	rp.FlushInterval = -1 // Flush every chunk so SSE remains live.
	rp.ModifyResponse = func(resp *http.Response) error {
		state, _ := resp.Request.Context().Value(stateKey{}).(*captureState)
		if state == nil {
			return nil
		}
		state.mu.Lock()
		state.status = resp.StatusCode
		state.responseHeaders = cloneHeader(resp.Header)
		state.responseContentType = resp.Header.Get("Content-Type")
		state.responseStream = strings.HasPrefix(strings.ToLower(state.responseContentType), "text/event-stream")
		state.requestID = resp.Header.Get(requestIDHeader)
		state.mu.Unlock()
		if resp.Body != nil && resp.Body != http.NoBody && state.responseBody != nil && !state.captureSkipped {
			resp.Body = &tapReadCloser{ReadCloser: resp.Body, write: func(data []byte) {
				state.mu.Lock()
				state.responseBody.add(data)
				state.mu.Unlock()
			}}
		}
		return nil
	}
	rp.ErrorHandler = func(w http.ResponseWriter, r *http.Request, err error) {
		state, _ := r.Context().Value(stateKey{}).(*captureState)
		if state != nil {
			state.mu.Lock()
			state.status = http.StatusBadGateway
			state.mu.Unlock()
		}
		log.Printf("upstream proxy error: %v", err)
		http.Error(w, "upstream gateway unavailable", http.StatusBadGateway)
	}
	p.reverse = rp
	return p, nil
}

func (p *Proxy) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/healthz" {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"status":"ok"}`)
		return
	}

	started := time.Now().UTC()
	state := &captureState{
		started:        started,
		requestHeaders: cloneHeader(r.Header),
		replayOf:       r.Header.Get(replayHeader),
		clientIP:       clientIP(r.RemoteAddr),
	}
	r.Header.Del(replayHeader) // Internal correlation metadata must not leak to New API.

	capturing := false
	select {
	case p.active <- struct{}{}:
		capturing = true
	default:
		state.captureSkipped = true
	}
	state.requestBody = &limitedBuffer{limit: p.maxBody}
	state.responseBody = &limitedBuffer{limit: p.maxBody}
	if capturing && r.Body != nil {
		r.Body = &tapReadCloser{ReadCloser: r.Body, write: func(data []byte) {
			state.mu.Lock()
			state.requestBody.add(data)
			state.mu.Unlock()
		}}
	}

	ctx := context.WithValue(r.Context(), stateKey{}, state)
	p.reverse.ServeHTTP(&captureWriter{ResponseWriter: w, state: state}, r.WithContext(ctx))

	p.persist(state, r)
	if capturing {
		<-p.active
	}
}

func (p *Proxy) persist(state *captureState, r *http.Request) {
	state.mu.Lock()
	defer state.mu.Unlock()
	finished := time.Now().UTC()
	if state.status == 0 {
		state.status = http.StatusBadGateway
	}
	if state.requestBody == nil {
		state.requestBody = &limitedBuffer{limit: 0}
	}
	if state.responseBody == nil {
		state.responseBody = &limitedBuffer{limit: 0}
	}
	if r.ContentLength > 0 && state.requestBody.total < r.ContentLength {
		state.requestBody.truncated = true
	}
	// WebSocket upgrade responses are forwarded by ReverseProxy's hijack path;
	// this version records the handshake but not subsequent bidirectional frames.
	if state.status == http.StatusSwitchingProtocols {
		state.responseBody.truncated = true
	}
	model := extractModel(state.requestBody.buf.Bytes())
	idx := store.Index{
		ID:                randomID(),
		RequestID:         state.requestID,
		ReplayOfID:        state.replayOf,
		StartedAt:         state.started,
		FinishedAt:        finished,
		Method:            r.Method,
		Path:              safeRequestURI(r.URL.RequestURI()),
		Model:             model,
		Status:            state.status,
		Stream:            state.responseStream,
		ContentType:       state.responseContentType,
		DurationMS:        finished.Sub(state.started).Milliseconds(),
		RequestBytes:      state.requestBody.total,
		ResponseBytes:     state.responseBody.total,
		RequestTruncated:  state.requestBody.truncated,
		ResponseTruncated: state.responseBody.truncated,
		CaptureSkipped:    state.captureSkipped,
		ClientIP:          state.clientIP,
	}
	payload := store.Payload{}
	payload.Trace.RequestURI = r.URL.RequestURI()
	payload.Trace.RequestHeaders = state.requestHeaders
	payload.Trace.RequestBody = append([]byte(nil), state.requestBody.buf.Bytes()...)
	payload.Trace.ResponseHeaders = state.responseHeaders
	payload.Trace.ResponseBody = append([]byte(nil), state.responseBody.buf.Bytes()...)
	if err := p.store.SaveTrace(idx, payload); err != nil {
		log.Printf("persist trace %s failed: %v", idx.ID, err)
	}
}

type captureWriter struct {
	http.ResponseWriter
	state *captureState
	wrote bool
}

func (w *captureWriter) WriteHeader(status int) {
	if !w.wrote {
		w.wrote = true
		w.state.mu.Lock()
		w.state.status = status
		w.state.responseHeaders = cloneHeader(w.ResponseWriter.Header())
		w.state.responseContentType = w.ResponseWriter.Header().Get("Content-Type")
		w.state.responseStream = strings.HasPrefix(strings.ToLower(w.state.responseContentType), "text/event-stream")
		w.state.mu.Unlock()
	}
	w.ResponseWriter.WriteHeader(status)
}

func (w *captureWriter) Write(data []byte) (int, error) {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(data)
}

func (w *captureWriter) Flush() {
	if !w.wrote {
		w.WriteHeader(http.StatusOK)
	}
	if flusher, ok := w.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

func (w *captureWriter) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	hijacker, ok := w.ResponseWriter.(http.Hijacker)
	if !ok {
		return nil, nil, errors.New("underlying ResponseWriter does not support Hijacker")
	}
	w.state.mu.Lock()
	w.state.status = http.StatusSwitchingProtocols
	w.state.responseHeaders = cloneHeader(w.ResponseWriter.Header())
	w.state.mu.Unlock()
	w.wrote = true
	return hijacker.Hijack()
}

func (w *captureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

type tapReadCloser struct {
	io.ReadCloser
	write func([]byte)
}

func (t *tapReadCloser) Read(p []byte) (int, error) {
	n, err := t.ReadCloser.Read(p)
	if n > 0 && t.write != nil {
		t.write(p[:n])
	}
	return n, err
}

func cloneHeader(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, v := range h {
		out[k] = append([]string(nil), v...)
	}
	return out
}

func clientIP(remote string) string {
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		return remote
	}
	return host
}

func randomID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return time.Now().UTC().Format("20060102150405.000000000")
	}
	return hex.EncodeToString(b[:])
}

// Keep credentials in query parameters only in the encrypted payload, never in the plaintext index.
func safeRequestURI(raw string) string {
	parsed, err := url.ParseRequestURI(raw)
	if err != nil {
		return "[invalid-request-uri]"
	}
	query := parsed.Query()
	for name := range query {
		switch strings.ToLower(name) {
		case "key", "api_key", "access_token", "token", "authorization", "x-api-key", "sig", "signature":
			query.Del(name)
		}
	}
	parsed.RawQuery = query.Encode()
	return parsed.RequestURI()
}

func extractModel(body []byte) string {
	var value map[string]any
	if json.Unmarshal(body, &value) != nil {
		return ""
	}
	if model, ok := value["model"].(string); ok {
		return model
	}
	return ""
}
