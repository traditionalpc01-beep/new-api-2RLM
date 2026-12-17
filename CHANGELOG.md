# Changelog

## Unreleased

- Restored the complete 0.1.0 source under `legacy/v0.1.0-full-proxy/`: `cmd/server`, `internal/store`, `internal/web`, the Go tests, the original README and the deployment examples.

## 0.2.0 — Plugin-first simplified release

- Added New API JS hooks: ingress, request, outbound, egress, reply and report.
- Added attachment metadata, optional document text extraction and configurable keyword matching.
- Added an encrypted plugin-event store and event viewer.
- Added report-based request resubmission using fresh credentials.
- Kept the full transparent HTTP recorder from 0.1.0 under `legacy/v0.1.0-full-proxy/`.
- Documented hook limitations and request ID association constraints.

## 0.1.0 — Full transparent proxy

- Transparent HTTP recorder for raw headers, request/response bodies and SSE.
- AES-256-GCM payload storage, request index, report correlation, viewer and replay.
