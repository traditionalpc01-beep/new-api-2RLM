package web

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"request-audit/internal/store"
	"request-audit/internal/web/assets"
)

type Config struct {
	Store          *store.Store
	AdminToken     string
	PluginToken    string
	ReplayProxyURL string
}

type Server struct {
	cfg Config
	mux *http.ServeMux
}

type pluginReportRequest struct {
	Context json.RawMessage `json:"context"`
	Record  json.RawMessage `json:"record"`
}

type traceListItem struct {
	store.Index
	Username         string  `json:"username,omitempty"`
	TokenName        string  `json:"token_name,omitempty"`
	UpstreamModel    string  `json:"upstream_model,omitempty"`
	ChannelID        int     `json:"channel_id,omitempty"`
	PromptTokens     int64   `json:"prompt_tokens,omitempty"`
	CompletionTokens int64   `json:"completion_tokens,omitempty"`
	Quota            int64   `json:"quota,omitempty"`
	CostUSD          float64 `json:"cost_usd,omitempty"`
	ReportReceived   bool    `json:"report_received"`
}

type pluginContextSummary struct {
	Model         string `json:"model"`
	UpstreamModel string `json:"upstreamModel"`
	User          *struct {
		Username string `json:"username"`
	} `json:"user"`
	Token *struct {
		Name string `json:"name"`
	} `json:"token"`
	Channel *struct {
		ID int `json:"id"`
	} `json:"channel"`
}
type pluginRecordSummary struct {
	User *struct {
		Username string `json:"username"`
	} `json:"user"`
	Token *struct {
		Name string `json:"name"`
	} `json:"token"`
	Usage *struct {
		PromptTokens     int64 `json:"promptTokens"`
		CompletionTokens int64 `json:"completionTokens"`
	} `json:"usage"`
	Cost *struct {
		Quota int64   `json:"quota"`
		USD   float64 `json:"usd"`
	} `json:"cost"`
}

type replayRequest struct {
	HeaderName  string          `json:"header_name"`
	HeaderValue string          `json:"header_value"`
	Body        json.RawMessage `json:"body"`
}

func New(cfg Config) http.Handler {
	s := &Server{cfg: cfg, mux: http.NewServeMux()}
	s.routes()
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, map[string]string{"status": "ok"}) })
	s.mux.HandleFunc("POST /api/plugin/report", s.pluginReport)
	s.mux.HandleFunc("GET /api/traces", s.admin(s.listTraces))
	s.mux.HandleFunc("GET /api/traces/{id}", s.admin(s.getTrace))
	s.mux.HandleFunc("POST /api/traces/{id}/replay", s.admin(s.replay))
	s.mux.HandleFunc("GET /", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		data, err := assets.Files.ReadFile("index.html")
		if err != nil {
			http.Error(w, "UI unavailable", 500)
			return
		}
		_, _ = w.Write(data)
	})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) admin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !bearerEqual(r.Header.Get("Authorization"), s.cfg.AdminToken) {
			writeJSON(w, 401, map[string]string{"error": "unauthorized"})
			return
		}
		next(w, r)
	}
}

func (s *Server) pluginReport(w http.ResponseWriter, r *http.Request) {
	if !bearerEqual(r.Header.Get("Authorization"), s.cfg.PluginToken) {
		writeJSON(w, 401, map[string]string{"error": "unauthorized"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	defer r.Body.Close()
	var input pluginReportRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid JSON or payload exceeds 1 MiB"})
		return
	}
	var record map[string]any
	if len(input.Record) == 0 || json.Unmarshal(input.Record, &record) != nil {
		writeJSON(w, 400, map[string]string{"error": "record is required"})
		return
	}
	requestID, _ := record["requestId"].(string)
	if strings.TrimSpace(requestID) == "" {
		writeJSON(w, 400, map[string]string{"error": "record.requestId is required"})
		return
	}
	envelope := store.ReportEnvelope{RequestID: requestID, Context: input.Context, Record: input.Record, ReceivedAt: time.Now().UTC()}
	if err := s.cfg.Store.SaveReport(envelope); err != nil {
		log.Printf("save plugin report %s failed: %v", requestID, err)
		writeJSON(w, 500, map[string]string{"error": "could not persist plugin report"})
		return
	}
	writeJSON(w, 202, map[string]any{"accepted": true, "requestId": requestID})
}

func (s *Server) listTraces(w http.ResponseWriter, r *http.Request) {
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	if limit == 0 {
		limit = 100
	}
	status, _ := strconv.Atoi(r.URL.Query().Get("status"))
	items := s.cfg.Store.List(limit, r.URL.Query().Get("q"), status)
	result := make([]traceListItem, 0, len(items))
	for _, index := range items {
		item := traceListItem{Index: index}
		if index.RequestID != "" {
			if report, err := s.cfg.Store.GetReport(index.RequestID); err == nil && report != nil {
				item.ReportReceived = true
				var ctx pluginContextSummary
				var rec pluginRecordSummary
				_ = json.Unmarshal(report.Context, &ctx)
				_ = json.Unmarshal(report.Record, &rec)
				if item.Model == "" {
					item.Model = ctx.Model
				}
				item.UpstreamModel = ctx.UpstreamModel
				if ctx.Channel != nil {
					item.ChannelID = ctx.Channel.ID
				}
				if ctx.User != nil {
					item.Username = ctx.User.Username
				}
				if ctx.Token != nil {
					item.TokenName = ctx.Token.Name
				}
				if rec.User != nil && item.Username == "" {
					item.Username = rec.User.Username
				}
				if rec.Token != nil && item.TokenName == "" {
					item.TokenName = rec.Token.Name
				}
				if rec.Usage != nil {
					item.PromptTokens = rec.Usage.PromptTokens
					item.CompletionTokens = rec.Usage.CompletionTokens
				}
				if rec.Cost != nil {
					item.Quota = rec.Cost.Quota
					item.CostUSD = rec.Cost.USD
				}
			}
		}
		result = append(result, item)
	}
	writeJSON(w, 200, map[string]any{"traces": result, "count": len(result)})
}

func (s *Server) getTrace(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	idx, ok := s.cfg.Store.GetIndex(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	payload, err := s.cfg.Store.GetPayload(id)
	if err != nil {
		log.Printf("read trace %s failed: %v", id, err)
		http.Error(w, "trace payload unavailable", 500)
		return
	}
	requestText, requestUTF8 := store.BodyText(payload.Trace.RequestBody)
	responseText, responseUTF8 := store.BodyText(payload.Trace.ResponseBody)
	report, err := s.cfg.Store.GetReport(idx.RequestID)
	if err != nil {
		log.Printf("read report %s failed: %v", idx.RequestID, err)
	}
	writeJSON(w, 200, map[string]any{
		"trace":         idx,
		"request":       map[string]any{"headers": payload.Trace.RequestHeaders, "body": requestText, "body_is_utf8": requestUTF8, "body_base64": !requestUTF8, "bytes": idx.RequestBytes, "truncated": idx.RequestTruncated},
		"response":      map[string]any{"headers": payload.Trace.ResponseHeaders, "body": responseText, "body_is_utf8": responseUTF8, "body_base64": !responseUTF8, "bytes": idx.ResponseBytes, "truncated": idx.ResponseTruncated},
		"plugin_report": report,
	})
}

func (s *Server) replay(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	idx, ok := s.cfg.Store.GetIndex(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	if idx.CaptureSkipped {
		writeJSON(w, 409, map[string]string{"error": "this trace was not captured because the capture concurrency limit was reached"})
		return
	}
	payload, err := s.cfg.Store.GetPayload(id)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "could not read recorded request"})
		return
	}
	requestURI := payload.Trace.RequestURI
	if requestURI == "" {
		requestURI = idx.Path
	}
	savedURL, parseErr := url.ParseRequestURI(requestURI)
	if parseErr != nil || (!strings.HasPrefix(savedURL.Path, "/v1/") && !strings.HasPrefix(savedURL.Path, "/v1beta/")) {
		writeJSON(w, 400, map[string]string{"error": "replay is restricted to /v1/ and /v1beta/ API paths"})
		return
	}
	if idx.Method != "POST" && idx.Method != "PUT" {
		writeJSON(w, 400, map[string]string{"error": "only POST and PUT requests can be resubmitted"})
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4<<20)
	defer r.Body.Close()
	var input replayRequest
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		writeJSON(w, 400, map[string]string{"error": "invalid replay options"})
		return
	}
	if input.HeaderName != "Authorization" && !strings.EqualFold(input.HeaderName, "x-api-key") && !strings.EqualFold(input.HeaderName, "api-key") && !strings.EqualFold(input.HeaderName, "x-goog-api-key") {
		writeJSON(w, 400, map[string]string{"error": "header_name must be Authorization, x-api-key, x-goog-api-key or api-key"})
		return
	}
	if strings.TrimSpace(input.HeaderValue) == "" {
		writeJSON(w, 400, map[string]string{"error": "enter a fresh API credential before resubmitting"})
		return
	}
	body := payload.Trace.RequestBody
	if len(input.Body) > 0 && string(input.Body) != "null" {
		var decoded any
		if err := json.Unmarshal(input.Body, &decoded); err != nil {
			writeJSON(w, 400, map[string]string{"error": "body override must be valid JSON"})
			return
		}
		body = input.Body
	}

	base, err := url.Parse(s.cfg.ReplayProxyURL)
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "invalid replay proxy URL"})
		return
	}
	target := *base
	target.Path = strings.TrimRight(base.Path, "/") + savedURL.Path
	query := savedURL.Query()
	for name := range query {
		switch strings.ToLower(name) {
		case "key", "api_key", "access_token", "token", "authorization", "x-api-key", "sig", "signature":
			query.Del(name)
		}
	}
	target.RawQuery = query.Encode()
	req, err := http.NewRequestWithContext(r.Context(), idx.Method, target.String(), bytes.NewReader(body))
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": "could not build replay request"})
		return
	}
	for key, values := range payload.Trace.RequestHeaders {
		if isReplayHeaderAllowed(key) {
			for _, v := range values {
				req.Header.Add(key, v)
			}
		}
	}
	req.Header.Del("Authorization")
	req.Header.Del("X-Api-Key")
	req.Header.Del("Api-Key")
	req.Header.Del("X-Goog-Api-Key")
	req.Header.Set(input.HeaderName, input.HeaderValue)
	req.Header.Set("X-Request-Audit-Replay-Of", id)
	req.Header.Set("Content-Length", strconv.Itoa(len(body)))

	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.DisableCompression = true
	client := &http.Client{Transport: transport}
	resp, err := client.Do(req)
	if err != nil {
		writeJSON(w, 502, map[string]string{"error": "replay request failed: " + err.Error()})
		return
	}
	defer resp.Body.Close()
	for key, values := range resp.Header {
		if isResponseHeaderAllowed(key) {
			for _, v := range values {
				w.Header().Add(key, v)
			}
		}
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(resp.StatusCode)
	flushCopy(w, resp.Body)
}

func isReplayHeaderAllowed(name string) bool {
	switch strings.ToLower(name) {
	case "content-type", "content-encoding", "accept", "user-agent", "anthropic-version", "anthropic-beta", "openai-beta", "x-stainless-lang", "x-stainless-package-version", "x-stainless-os", "x-stainless-arch", "x-stainless-runtime", "x-stainless-runtime-version":
		return true
	default:
		return false
	}
}
func isResponseHeaderAllowed(name string) bool {
	switch strings.ToLower(name) {
	case "connection", "keep-alive", "proxy-authenticate", "proxy-authorization", "te", "trailers", "transfer-encoding", "upgrade":
		return false
	default:
		return true
	}
}
func flushCopy(w http.ResponseWriter, src io.Reader) {
	flusher, _ := w.(http.Flusher)
	buf := make([]byte, 32*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			if flusher != nil {
				flusher.Flush()
			}
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				log.Printf("replay response stream read: %v", err)
			}
			return
		}
	}
}
func bearerEqual(header, token string) bool {
	parts := strings.SplitN(strings.TrimSpace(header), " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return false
	}
	got := []byte(strings.TrimSpace(parts[1]))
	want := []byte(token)
	return len(got) == len(want) && subtle.ConstantTimeCompare(got, want) == 1
}
func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
