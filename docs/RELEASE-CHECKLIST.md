# Release checklist

## 0.2.0 plugin-first

- [x] Go storage and HTTP service compile.
- [x] Go unit and HTTP handler tests pass locally.
- [x] `go vet ./...` passes locally.
- [x] Plugin JavaScript syntax check passes with Node 22.
- [x] GitHub Actions CI passes on the current main branch.
- [ ] Verify all source and test files are committed (the current GitHub snapshot is still being reconciled with the local working tree).
- [ ] Run Docker Compose build and startup test on a Docker-enabled host.
- [ ] Install the plugin in a disposable New API instance and verify each hook.
- [ ] Verify report size-limit behavior, SSE response behavior, and replay using a test credential.
- [ ] Create and publish the `v0.2.0` tag only after the above checks.

## 0.1.0 transparent proxy

- [x] Local legacy source tree exists under `legacy/v0.1.0-full-proxy/`.
- [x] Local legacy Go tests pass.
- [x] Commit every legacy source file to GitHub (`cmd/server`, `internal/store`, `internal/web`, the tests, the original README and the deployment examples were restored from the 0.1.0 source bundle).
- [ ] Run legacy Go build/vet/test and the Docker build and proxy/SSE integration tests on a Docker-enabled host.
- [ ] Tag the legacy snapshot as `v0.1.0` after remote source verification.

## Operational safety

- Never commit `.env`, API credentials, production payloads, or encryption keys.
- Back up the AES-256 key separately from encrypted audit data.
- Replay requests make real upstream calls and may incur charges.
- Put the admin UI behind a VPN, IP allowlist, or authenticated reverse proxy.
