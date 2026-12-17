package main

import (
	"context"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"request-audit/internal/store"
	"request-audit/internal/web"
)

// Plugin-only mode has no transparent proxy. It receives New API hook events
// directly and sends history replays to the configured New API internal URL.
func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		println("request-audit 0.2.0 (plugin-only)")
		return
	}
	dataDir := env("AUDIT_DATA_DIR", "/data")
	adminToken := strings.TrimSpace(os.Getenv("AUDIT_ADMIN_TOKEN"))
	pluginToken := strings.TrimSpace(os.Getenv("AUDIT_PLUGIN_TOKEN"))
	replayURL := strings.TrimSpace(os.Getenv("AUDIT_NEW_API_URL"))
	if len(adminToken) < 24 || len(pluginToken) < 24 {
		log.Fatal("AUDIT_ADMIN_TOKEN and AUDIT_PLUGIN_TOKEN must each contain at least 24 characters")
	}
	if !validHTTPURL(replayURL) {
		log.Fatal("AUDIT_NEW_API_URL must be an absolute internal http(s) URL, for example http://new-api:3000")
	}
	key, err := base64.StdEncoding.DecodeString(strings.TrimSpace(os.Getenv("AUDIT_ENCRYPTION_KEY")))
	if err != nil || len(key) != 32 {
		log.Fatal("AUDIT_ENCRYPTION_KEY must be a base64-encoded 32-byte key")
	}
	if err := os.MkdirAll(dataDir, 0700); err != nil {
		log.Fatalf("create data directory: %v", err)
	}
	_ = os.Chmod(dataDir, 0700)
	st, err := store.New(dataDir, key)
	if err != nil {
		log.Fatalf("initialize storage: %v", err)
	}
	defer st.Close()

	handler := web.New(web.Config{
		Store:          st,
		AdminToken:     adminToken,
		PluginToken:    pluginToken,
		ReplayProxyURL: replayURL,
	})
	server := &http.Server{
		Addr:              env("AUDIT_ADMIN_LISTEN", ":7862"),
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() {
		log.Printf("Request Audit plugin-only server listening on %s; replay target %s", server.Addr, replayURL)
		errCh <- server.ListenAndServe()
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	select {
	case sig := <-stop:
		log.Printf("received %s, shutting down", sig)
	case err := <-errCh:
		if !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server stopped: %v", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	_ = server.Shutdown(ctx)
}

func validHTTPURL(value string) bool {
	parsed, err := url.Parse(value)
	return err == nil && parsed.Host != "" && (parsed.Scheme == "http" || parsed.Scheme == "https")
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
