package web

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"request-audit/internal/store"
	"request-audit/internal/web/assets"
)

type Config struct {
	Store *store.Store
	AdminToken string
	PluginToken string
	ReplayProxyURL string
}
type Server struct { cfg Config; mux *http.ServeMux }
type pluginEventRequest struct { Type string `json:"type"`; Context json.RawMessage `json:"context"`; Data json.RawMessage `json:"data"` }
type replayRequest struct { HeaderName string `json:"header_name"`; HeaderValue string `json:"header_value"`; Body json.RawMessage `json:"body"` }

func New(cfg Config) http.Handler {
	s:=&Server{cfg:cfg,mux:http.NewServeMux()}
	s.mux.HandleFunc("GET /healthz",func(w http.ResponseWriter,r *http.Request){writeJSON(w,200,map[string]string{"status":"ok"})})
	s.mux.HandleFunc("POST /api/plugin/event",s.pluginEvent)
	s.mux.HandleFunc("POST /api/plugin/report",s.pluginReport)
	s.mux.HandleFunc("GET /api/events",s.admin(s.listEvents))
	s.mux.HandleFunc("GET /api/events/{id}",s.admin(s.getEvent))
	s.mux.HandleFunc("POST /api/events/{id}/replay",s.admin(s.replayEvent))
	s.mux.HandleFunc("GET /",func(w http.ResponseWriter,r *http.Request){ b,e:=assets.Files.ReadFile("index.html"); if e!=nil {http.Error(w,"UI unavailable",500);return}; w.Header().Set("Content-Type","text/html; charset=utf-8"); w.Header().Set("Cache-Control","no-store"); _,_=w.Write(b) })
	return http.HandlerFunc(func(w http.ResponseWriter,r *http.Request){w.Header().Set("X-Content-Type-Options","nosniff");w.Header().Set("Referrer-Policy","no-referrer");s.mux.ServeHTTP(w,r)})
}
func (s *Server) admin(next http.HandlerFunc) http.HandlerFunc { return func(w http.ResponseWriter,r *http.Request){if !bearerEqual(r.Header.Get("Authorization"),s.cfg.AdminToken){writeJSON(w,401,map[string]string{"error":"unauthorized"});return};next(w,r)} }
func (s *Server) pluginEvent(w http.ResponseWriter,r *http.Request) {
	if !bearerEqual(r.Header.Get("Authorization"),s.cfg.PluginToken){writeJSON(w,401,map[string]string{"error":"unauthorized"});return}
	r.Body=http.MaxBytesReader(w,r.Body,1<<20);defer r.Body.Close()
	var in pluginEventRequest
	if err:=json.NewDecoder(r.Body).Decode(&in);err!=nil||strings.TrimSpace(in.Type)==""{writeJSON(w,400,map[string]string{"error":"invalid event payload"});return}
	var ctx map[string]any; _=json.Unmarshal(in.Context,&ctx)
	var data map[string]any; _=json.Unmarshal(in.Data,&data)
	event:=store.PluginEvent{Type:in.Type,Context:in.Context,Data:in.Data,ReceivedAt:time.Now().UTC()}
	if ctx!=nil {event.Model,_=ctx["model"].(string);event.Path,_=ctx["path"].(string);event.Username,_=ctx["username"].(string);event.TokenName,_=ctx["tokenName"].(string)}
	if data!=nil {event.RequestID,_=data["requestId"].(string)}
	saved,err:=s.cfg.Store.SavePluginEvent(event);if err!=nil{log.Printf("save plugin event failed: %v",err);writeJSON(w,500,map[string]string{"error":"could not persist event"});return}
	writeJSON(w,202,map[string]any{"accepted":true,"eventId":saved.ID})
}
func (s *Server) pluginReport(w http.ResponseWriter,r *http.Request) {
	if !bearerEqual(r.Header.Get("Authorization"),s.cfg.PluginToken){writeJSON(w,401,map[string]string{"error":"unauthorized"});return}
	r.Body=http.MaxBytesReader(w,r.Body,1<<20);defer r.Body.Close()
	var in struct{Context json.RawMessage `json:"context"`;Record json.RawMessage `json:"record"`}
	if err:=json.NewDecoder(r.Body).Decode(&in);err!=nil{writeJSON(w,400,map[string]string{"error":"invalid JSON or payload exceeds 1 MiB"});return}
	var rec map[string]any;if json.Unmarshal(in.Record,&rec)!=nil{writeJSON(w,400,map[string]string{"error":"record is required"});return}
	id,_:=rec["requestId"].(string);if strings.TrimSpace(id)==""{writeJSON(w,400,map[string]string{"error":"record.requestId is required"});return}
	if err:=s.cfg.Store.SaveReport(store.ReportEnvelope{RequestID:id,Context:in.Context,Record:in.Record,ReceivedAt:time.Now().UTC()});err!=nil{writeJSON(w,500,map[string]string{"error":"could not persist report"});return}
	writeJSON(w,202,map[string]any{"accepted":true,"requestId":id})
}
func (s *Server) listEvents(w http.ResponseWriter,r *http.Request) {
	limit:=100;items,err:=s.cfg.Store.ListPluginEvents(limit,r.URL.Query().Get("type"),r.URL.Query().Get("q"));if err!=nil{writeJSON(w,500,map[string]string{"error":"could not list events"});return}
	writeJSON(w,200,map[string]any{"events":items,"count":len(items)})
}
func (s *Server) getEvent(w http.ResponseWriter,r *http.Request) {
	e,err:=s.cfg.Store.GetPluginEvent(r.PathValue("id"));if err!=nil{http.NotFound(w,r);return};writeJSON(w,200,map[string]any{"event":e})
}
func (s *Server) replayEvent(w http.ResponseWriter,r *http.Request) {
	e,err:=s.cfg.Store.GetPluginEvent(r.PathValue("id"));if err!=nil{http.NotFound(w,r);return}
	r.Body=http.MaxBytesReader(w,r.Body,4<<20);defer r.Body.Close()
	var in replayRequest;if err:=json.NewDecoder(r.Body).Decode(&in);err!=nil{writeJSON(w,400,map[string]string{"error":"invalid replay options"});return}
	if in.HeaderName!="Authorization"&&!strings.EqualFold(in.HeaderName,"x-api-key")&&!strings.EqualFold(in.HeaderName,"api-key")&&!strings.EqualFold(in.HeaderName,"x-goog-api-key"){writeJSON(w,400,map[string]string{"error":"unsupported credential header"});return}
	if strings.TrimSpace(in.HeaderValue)==""{writeJSON(w,400,map[string]string{"error":"enter a fresh API credential before resubmitting"});return}
	var data struct{Request struct{Body json.RawMessage `json:"body"`} `json:"request"`}
	if err:=json.Unmarshal(e.Data,&data);err!=nil||len(data.Request.Body)==0{writeJSON(w,400,map[string]string{"error":"recorded request body is unavailable"});return}
	body:=data.Request.Body;if len(in.Body)>0&&string(in.Body)!="null"{var v any;if json.Unmarshal(in.Body,&v)!=nil{writeJSON(w,400,map[string]string{"error":"body override must be valid JSON"});return};body=in.Body}
	var ctx struct{Path string `json:"path"`};_=json.Unmarshal(e.Context,&ctx)
	if !strings.HasPrefix(ctx.Path,"/v1/")&&!strings.HasPrefix(ctx.Path,"/v1beta/"){writeJSON(w,400,map[string]string{"error":"replay path must be a versioned model API path"});return}
	base,err:=url.Parse(s.cfg.ReplayProxyURL);if err!=nil||base.Host==""{writeJSON(w,500,map[string]string{"error":"replay target is not configured"});return}
	target:=*base;target.Path=strings.TrimRight(base.Path,"/")+ctx.Path
	req,err:=http.NewRequestWithContext(r.Context(),http.MethodPost,target.String(),bytes.NewReader(body));if err!=nil{writeJSON(w,500,map[string]string{"error":"could not build replay request"});return}
	req.Header.Set("Content-Type","application/json");req.Header.Set("Accept","text/event-stream, application/json");req.Header.Set(in.HeaderName,in.HeaderValue)
	resp,err:=(&http.Client{Timeout:0}).Do(req);if err!=nil{writeJSON(w,502,map[string]string{"error":"replay request failed: "+err.Error()});return};defer resp.Body.Close()
	for k,vs:=range resp.Header{for _,v:=range vs{if !strings.EqualFold(k,"Connection")&&!strings.EqualFold(k,"Transfer-Encoding"){w.Header().Add(k,v)}}}
	w.Header().Set("Cache-Control","no-store");w.Header().Set("X-Request-Audit-Replay-Of",e.ID);w.WriteHeader(resp.StatusCode);_,_=io.Copy(w,resp.Body)
}
func bearerEqual(header,token string)bool{p:=strings.SplitN(strings.TrimSpace(header)," ",2);if len(p)!=2||!strings.EqualFold(p[0],"Bearer"){return false};a,b:=[]byte(strings.TrimSpace(p[1])),[]byte(token);return len(a)==len(b)&&subtle.ConstantTimeCompare(a,b)==1}
func writeJSON(w http.ResponseWriter,status int,v any){w.Header().Set("Content-Type","application/json; charset=utf-8");w.Header().Set("Cache-Control","no-store");w.WriteHeader(status);_=json.NewEncoder(w).Encode(v)}
