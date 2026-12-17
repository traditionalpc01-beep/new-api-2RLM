# Plugin capability matrix (v0.2.0)

| New API hook/API | Included | Notes |
|---|---:|---|
| ingress | yes | Observation only; returns continue |
| request | yes | Observation only; returns continue |
| outbound | yes | Captures plugin-visible outbound request context |
| egress | yes | Captures plugin-visible egress request context |
| reply | yes | Captures plugin-visible output chunks; may generate many events |
| report | yes | Final report and stable requestId |
| utils.fetch | yes | Best-effort event delivery |
| utils.sha256 / uuid / unixNow | yes | Hashing and event metadata |
| utils.keywords | yes | Optional configured keyword matching |
| utils.attachments / media / mediaText | not included in this commit | Requires bounded attachment handling |

## Important limitations

- The plugin API does not expose the original client HTTP headers. req.headers is the plugin-stage request context, not a guaranteed copy of inbound HTTP headers.
- New API report response capture is bounded (currently 1 MiB in the implementation reviewed); this plugin cannot guarantee unlimited/full SSE archival.
- Stage hooks and reply callbacks do not all share a stable requestId. The final report requestId is the reliable correlation key.
- utils.fetch is synchronous in the plugin host and may add latency. Delivery is best-effort; failures are swallowed to avoid changing model request behavior.
- This plugin is observation-only. It does not call paramOverride, mask, stop, or rewrite request content.
- Never store real plugin secrets or user request data in Git.

## Legacy

The complete 0.1.0 transparent recorder source is archived in legacy/v0.1.0-full-proxy/ (cmd/server, internal/capture, internal/store, internal/web, the tests and the deployment examples). It is a historical snapshot that is no longer maintained; the plugin-first implementation at the repository root is the current version.
