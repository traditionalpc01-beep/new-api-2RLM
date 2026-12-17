# Request Audit（私人版）

> **历史归档（0.1.0）。** 本目录保存 0.1.0 透明代理版的完整源码，仅作历史参考，不再维护；当前维护的插件优先方案位于仓库根目录。本版的代理模式环境变量与监听端口（代理 `:7861` + 管理 `:7862`）与 0.2.0 插件版不同，不要套用 0.2.0 的部署配置。

**New API 上传插件 + 独立透明 HTTP 录制代理 + 私人审计界面。**

目标是在不修改、不重新编译 New API 的前提下，记录经过网关的 HTTP 请求头、原始请求 Body、完整可捕获响应 Body / SSE 字节，并通过 New API 的 `report` 插件钩子补充用户、Token、模型、渠道、用量、费用和请求 ID。详情页支持查看、复制以及使用新凭证重新提交历史请求。

> 当前交付是可运行的第一版（0.1.0）。它是独立服务，不是 New API 原生管理后台菜单。UI 通过独立域名访问；New API 侧只上传 `plugin/request-audit.js`。

## 1. 架构

```text
API client (Cursor / Claude Code / SDK / etc.)
       |
       | 仍然使用原来的 API 域名
       v
Nginx TLS termination
       |
       v
Request Audit proxy :7861  ---- byte-stream forwarding ----> New API
       |                                                   |
       | capture request headers/body                     | normal auth / route / bill
       | capture response headers/body/SSE                |
       |                                                   | X-Oneapi-Request-Id
       |                                                   v
       |                                           request-audit.js report hook
       |                                                   |
       +---------------------- encrypted store <-----------+ metadata webhook :7862
                                  |
                                  v
                         Request Audit UI :7862
                         list / raw detail / SSE / replay
```

关联方式：New API 当前使用 `X-Oneapi-Request-Id` 响应头；插件 `ReportRecord.requestId` 使用同一个 New API request ID。录制代理读取响应头，插件异步 POST 元数据，服务端按 request ID 关联。

**重要：** 插件上报走异步 report 队列，队列拥塞或插件上报失败时，原始代理记录仍然保留，但该条 trace 可能没有用户 / Token / 费用元数据。透明代理记录不依赖 report 成功。

## 2. 特性与限制

### 已实现

- 透明反向代理：请求 Body 不需要预读，随上游传输时旁路捕获；响应 Body 随客户端输出时旁路捕获。
- 保存请求 Header、响应 Header、原始 Body 字节、HTTP 状态、响应 Content-Type、耗时、客户端连接 IP。
- 原样保留应用层 SSE 数据字节；代理使用即时 flush，避免 Nginx/Go 缓冲造成流式体验明显变差。
- `X-Oneapi-Request-Id` 和插件 `ReportRecord.requestId` 自动关联。
- AES-256-GCM 加密完整 trace payload 和插件元数据文件；索引文件只保留查询所需的非 Body 字段。原始 URL（包括可能含 Key 的 query string）只在加密 payload 中保存，索引路径会移除常见凭证参数。
- 管理界面：请求列表、按模型/路径/ID 搜索、状态筛选、原始 Header / Body、响应内容、SSE 原始事件、插件元数据。
- 历史重提交：必须输入新的 API 凭证；重提交仍经过本地录制代理，新 trace 通过 `replay_of_id` 关联原记录；SSE 响应实时流回浏览器。
- 单独的管理员 Token 和插件上报 Token。
- 默认只把端口映射到宿主机 `127.0.0.1`。

### 0.1.0 边界

1. **这是 HTTP 应用层捕获，不是 TCP/TLS 线级抓包。** 请求 / 响应 Body 是 Go HTTP 层读取的实际应用数据，不含 TLS record、HTTP chunk framing 等传输层封装。对 JSON 和 SSE 审计足够；如果要逐字节重建 TCP wire，需要 eBPF/pcap 类工具。
2. **SSE 支持；WebSocket 帧暂不做完整归档。** Responses WebSocket 请求可以由反向代理转发，但本版本不捕获双向 WebSocket frame 内容。
3. **Body 有采集上限。** 默认每个方向 64 MiB；超过上限仍继续转发，但记录标记 `request_truncated` 或 `response_truncated`。可通过 `AUDIT_MAX_BODY_BYTES` 调整，范围 1 KiB–512 MiB。
4. **并发内存保护。** 默认最多 4 个请求同时进行完整捕获。超过并发上限的请求仍正常转发，但生成 `capture_skipped=true` 的索引记录；不会拖垮网关。
5. **第一版不做自动保留期清理。** 请监控 `data/` 目录容量并定期备份 / 清理。自动保留策略可以作为后续迭代。
6. **重提交范围：** 目前只允许 `POST` / `PUT` 的 `/v1/` 和 `/v1beta/` 路径；重提交时只复用明确允许的协议头，绝不自动复用旧 Authorization / Cookie / API Key。需要输入新的 `Authorization`、`x-api-key` 或 `api-key`。
7. 部分供应商需要特殊请求头、multipart 文件或客户端特定 header。第一版复制 `Content-Type`、`Accept`、Anthropic / OpenAI Beta 及部分 SDK 识别头；重提交前可编辑 Body。更复杂的请求回放需要单独增加 header allow-list / 文件回放逻辑。

## 3. 文件结构

```text
request-audit/
├── cmd/server/                 # Go 服务入口
├── internal/capture/           # 透明反向代理 + 请求/响应捕获
├── internal/store/             # JSONL 索引、AES-GCM 加密 payload
├── internal/web/               # 管理 API + 内嵌 UI
│   └── assets/index.html
├── plugin/request-audit.js     # 上传到 New API 的 JS 插件
├── deploy/nginx.conf.example   # Nginx 接入示例
├── scripts/gen-secrets.sh      # 生成密钥
├── Dockerfile
├── compose.yaml
└── .env.example
```

数据目录：

```text
data/
├── index.jsonl                # 不含原始 Body / 凭证的查询索引
├── payloads/<trace-id>.bin     # AES-256-GCM(trace JSON + gzip)
└── reports/<sha256(request-id)>.bin  # AES-256-GCM(plugin report + gzip)
```

## 4. 部署

### 4.1 准备配置

```bash
./scripts/gen-secrets.sh
```

脚本会交互询问 New API 内部地址，并生成：

- `AUDIT_ADMIN_TOKEN`：管理页面 API 凭证。
- `AUDIT_PLUGIN_TOKEN`：New API 插件上报凭证。
- `AUDIT_ENCRYPTION_KEY`：AES-256-GCM 密钥。

**密钥必须单独备份。** 丢失 `AUDIT_ENCRYPTION_KEY` 后，已经写入磁盘的 trace / report payload 无法解密。`.env` 权限为 `0600`，不要提交 Git。

`AUDIT_UPSTREAM_URL` 必须指向真实 New API 实例内部地址，例如：

- 同一 Docker 网络：`http://new-api:3000`（可使用 `deploy/compose.external-network.example.yaml` 把录制服务加入 New API 所在网络）
- 宿主机已发布端口：`http://host.docker.internal:3000`（Compose 已配置 host-gateway 映射）
- 远程服务：`https://new-api.internal.example.com`

不要指向最终会被你改为转发到 Request Audit 的公开 API 域名，否则会造成代理环路。

### 4.2 启动

```bash
mkdir -p data
sudo chown 10001:10001 data  # 容器以非 root UID 10001 写入持久化目录

docker compose -f compose.yaml up -d --build
docker compose -f compose.yaml logs -f request-audit
```

健康检查：

```bash
curl http://127.0.0.1:7862/healthz
curl http://127.0.0.1:7861/healthz
```

浏览器访问 `https://audit.example.com/`，输入 `.env` 中的 `AUDIT_ADMIN_TOKEN`。

### 4.3 Nginx 接入

参考 `deploy/nginx.conf.example`：

- 原 New API API 域名（如 `api.example.com`）继续给客户端使用，但 Nginx `proxy_pass` 改为 `http://127.0.0.1:7861`。
- 新增单独审计域名（如 `audit.example.com`），Nginx 转发到 `http://127.0.0.1:7862`。
- SSE 路径务必设置 `proxy_buffering off`、`proxy_request_buffering off` 和足够长的 `proxy_read_timeout`。

先在测试域名验证转发，再调整生产 API 域名。

### 4.4 上传 New API 插件

1. 打开 New API → 请求处理插件 → 上传插件。
2. 选择本项目 `plugin/request-audit.js`。
3. 上传后创建插件实例并启用。
4. 作用范围选择 **全局请求**，确保普通模型请求会触发 `report`。
5. 配置插件参数：
   - `Audit report URL`：`https://audit.example.com/api/plugin/report`
   - `Plugin report secret`：`.env` 中的 `AUDIT_PLUGIN_TOKEN`
6. 保存并启用实例。

插件的 `endpoint` 是 URL 类型配置字段；New API 的 `utils.fetch` 允许访问实例配置中 URL 字段指定的主机。插件只上报元数据，不重复传输 Prompt / Response / SSE 正文。

> 如果 New API 运行在独立网络或独立机器，确保它能通过 HTTPS 访问 `audit.example.com`。不要为了方便把 `7862` 裸端口暴露到公网。

### 4.5 测试链路

先用客户端向原 API 域名发起一次普通 JSON 请求和一次 `stream=true` 请求，然后在 Request Audit 刷新列表。检查：

- Request Header 中是否包含客户端原始 Authorization（后台展示时请谨慎）。
- Request Body 是否保留原始 JSON。
- Response Header 中是否有 `X-Oneapi-Request-Id`。
- Response Body / SSE 是否完整且没有截断提示。
- Plugin Metadata 是否出现 user / token / model / usage / cost。
- Replay 时填入新 API 凭证，提交后能否出现新记录，并且 `replay_of_id` 指向原记录。

## 5. Nginx 示例的接入注意事项

`deploy/nginx.conf.example` 是 server block 示例，不是可以不加检查直接覆盖现有生产配置的完整文件。把对应 location/server 配置合并到现有 TLS / 证书 / 访问控制配置中。

强烈建议：

- 审计域名额外加 VPN / IP allow-list / Basic Auth 等访问限制。
- Request Audit 后台管理员 Token 不与插件 Token 共用。
- `.env`、`data/`、备份文件限制为服务账户可读。
- 备份加密密钥与加密数据分开保存。
- 如不希望磁盘保存 API 凭证，下一版可增加捕获时的敏感 Header 双层加密 / 管理员按需解封策略；当前设计已经对整个 payload 加密，但授权管理员仍可在详情页读取完整 Header。

## 6. API 概览

管理员 API（均需 `Authorization: Bearer <AUDIT_ADMIN_TOKEN>`）：

- `GET /api/traces?limit=100&q=claude&status=200`
- `GET /api/traces/{trace_id}`
- `POST /api/traces/{trace_id}/replay`

插件上报 API（需 `Authorization: Bearer <AUDIT_PLUGIN_TOKEN>`）：

- `POST /api/plugin/report`

重提交请求示例：

```json
{
  "header_name": "Authorization",
  "header_value": "Bearer NEW_API_TOKEN",
  "body": null
}
```

`body: null` 使用历史原始 Body；传入 JSON 对象则使用覆盖后的 Body。重提交会真实请求上游模型，产生新费用。

## 7. 开发与验证

本项目使用 Go 标准库，无额外 Go module 依赖：

```bash
gofmt -w ./cmd ./internal
go test ./...
go build ./cmd/server
```

生产使用建议固定自己的 Git commit 和 Docker image tag，升级前备份 `.env` 与 `data/`。
