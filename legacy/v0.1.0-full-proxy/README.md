# Request Audit 0.1.0 — Full transparent proxy

This directory preserves the original full-proxy design and its deployment examples. It is retained as a historical reference; the maintained plugin-first implementation lives at the repository root.

The 0.1.0 architecture placed a transparent HTTP recorder in front of New API to capture request/response headers, bodies and SSE, while the New API report hook supplied metadata. WebSocket frame archiving was not implemented. Captures were encrypted at rest with AES-256-GCM.

See the original deployment and limitation notes in this document's history and the files alongside it. Do not deploy this snapshot as the current 0.2.0 service: its proxy-mode environment variables and listener layout differ from the plugin-only version.

## Included legacy artifacts

- `plugin/request-audit.js`: report hook for user/token/model/usage/cost metadata.
- `compose.yaml`, `Dockerfile`: original two-listener deployment layout.
- `deploy/nginx.conf.example`: example Nginx routing for API and audit UI.
- `deploy/compose.external-network.example.yaml`: optional external Docker network.
- `scripts/gen-secrets.sh`: local secret generation helper.

The original proxy implementation is retained in the 0.1.0 release archive generated alongside this repository.