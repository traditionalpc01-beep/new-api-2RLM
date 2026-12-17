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
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"request-audit/internal/capture"
	"request-audit/internal/store"
	"request-audit/internal/web"
)

type config struct {
	upstreamURL      *url.URL
	proxyListen      string
	adminListen      string
	dataDir          string
	adminToken       string
	pluginToken      string
	encryptionKey    []byte
	maxBodyBytes     int64
	maxActiveCapture int
	replayProxyURL   string
	readTimeout      time.Duration
}

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		println("request-audit 0.1.0")
		return
	}
	cfg, err := loadConfig()
	if err != nil {
		log.Fatal(err)
	}

	st, err := store.New(cfg.dataDir, cfg.encryptionKey)
	if err != nil {
		log.Fatalf("initialize storage: %v", err)
	}
	defer st.Close()

	proxyHandler, err := capture.New(capture.Config{
		Upstream:          cfg.upstreamURL,
		Store:             st,
		MaxBodyBytes:      cfg.maxBodyBytes,
		MaxActiveCaptures: cfg.maxActiveCapture,
	})
	if err != nil {
		log.Fatalf("initialize proxy: %v", err)
	}

	adminHandler := web.New(web.Config{
		Store:          st,
		AdminToken:     cfg.adminToken,
		PluginToken:    cfg.pluginToken,
		ReplayProxyURL: cfg.replayProxyURL,
	})

	proxyServer := &http.Server{
		Addr:              cfg.proxyListen,
		Handler:           proxyHandler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	adminServer := &http.Server{
		Addr:              cfg.adminListen,
		Handler:           adminHandler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       cfg.readTimeout,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 2)
	go func() {
		log.Printf("recording proxy listening on %s -> %s", cfg.proxyListen, cfg.upstreamURL)
		errCh <- proxyServer.ListenAndServe()
	}()
	go func() {
		log.Printf("audit UI/API listening on %s", cfg.adminListen)
		errCh <- adminServer.ListenAndServe()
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
	_ = proxyServer.Shutdown(ctx)
	_ = adminServer.Shutdown(ctx)
}

func loadConfig() (config, error) {
	var cfg config
	upstream := strings.TrimSpace(os.Getenv("AUDIT_UPSTREAM_URL"))
	if upstream == "" {
		return cfg, errors.New("AUDIT_UPSTREAM_URL is required, for example http://new-api:3000")
	}
	parsed, err := url.Parse(upstream)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return cfg, errors.New("AUDIT_UPSTREAM_URL must be an absolute http(s) URL")
	}
	cfg.upstreamURL = parsed
	cfg.proxyListen = env("AUDIT_PROXY_LISTEN", ":7861")
	cfg.adminListen = env("AUDIT_ADMIN_LISTEN", ":7862")
	cfg.dataDir = env("AUDIT_DATA_DIR", "/data")
	cfg.adminToken = strings.TrimSpace(os.Getenv("AUDIT_ADMIN_TOKEN"))
	cfg.pluginToken = strings.TrimSpace(os.Getenv("AUDIT_PLUGIN_TOKEN"))
	if len(cfg.adminToken) < 24 {
		return cfg, errors.New("AUDIT_ADMIN_TOKEN must contain at least 24 characters")
	}
	if len(cfg.pluginToken) < 24 {
		return cfg, errors.New("AUDIT_PLUGIN_TOKEN must contain at least 24 characters")
	}
	keyText := strings.TrimSpace(os.Getenv("AUDIT_ENCRYPTION_KEY"))
	cfg.encryptionKey, err = base64.StdEncoding.DecodeString(keyText)
	if err != nil || len(cfg.encryptionKey) != 32 {
		return cfg, errors.New("AUDIT_ENCRYPTION_KEY must be a base64-encoded 32-byte key; generate one with scripts/gen-secrets.sh")
	}
	cfg.maxBodyBytes = envInt64("AUDIT_MAX_BODY_BYTES", 64<<20)
	if cfg.maxBodyBytes < 1024 || cfg.maxBodyBytes > 512<<20 {
		return cfg, errors.New("AUDIT_MAX_BODY_BYTES must be between 1 KiB and 512 MiB")
	}
	cfg.maxActiveCapture = int(envInt64("AUDIT_MAX_ACTIVE_CAPTURES", 4))
	if cfg.maxActiveCapture < 1 || cfg.maxActiveCapture > 64 {
		return cfg, errors.New("AUDIT_MAX_ACTIVE_CAPTURES must be between 1 and 64")
	}
	cfg.replayProxyURL = env("AUDIT_REPLAY_PROXY_URL", "http://127.0.0.1:7861")
	cfg.readTimeout = 0 // Responses may be long-lived SSE streams.
	if err := os.MkdirAll(filepath.Join(cfg.dataDir, "payloads"), 0700); err != nil {
		return cfg, err
	}
	if err := os.MkdirAll(filepath.Join(cfg.dataDir, "reports"), 0700); err != nil {
		return cfg, err
	}
	if err := os.Chmod(cfg.dataDir, 0700); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envInt64(key string, fallback int64) int64 {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return fallback
	}
	return parsed
}
