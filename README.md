# Request Audit

面向 New API 的独立请求审计服务。项目采用 **New API JS 插件 + 独立 Go 接收服务** 的方式，不修改 New API 本体。

## 版本规划

- **0.2.0（当前主线）**：插件优先方案。通过 New API 的 Hook 上报可获得的请求阶段与 Report 元数据，服务端加密保存事件，并提供基础查询界面。
- **0.1.0（历史方案）**：透明 HTTP 代理方案。完整源码（透明录制代理、加密存储、管理界面、测试）与部署说明归档于 `legacy/v0.1.0-full-proxy/`，构建与部署步骤见该目录下的 README。

> 注意：0.1.0 仅作历史归档，不再维护。它的代理模式环境变量与监听端口（代理 `7861` + 管理 `7862`）与 0.2.0 不同，两版的部署配置不要混用。正式的 v0.1.0 tag 待构建验证通过后再创建。

## 0.2.0 能力范围

- 支持 New API 插件的 ingress、request、outbound、egress、reply、report 等 Hook 事件（具体可用字段以 New API 插件运行时为准）。
- 插件通过独立 Plugin Token 上报事件；管理 API 使用独立 Admin Token。
- 事件数据使用 AES-256-GCM 加密后落盘。
- 基础事件列表、事件详情与基于新凭证的请求重放接口。
- Docker Compose 部署，默认仅绑定本机回环地址。

### 已知边界

- JS 插件无法读取完整原始客户端 HTTP Headers；不能替代透明代理进行原始 HTTP 报文归档。
- report 的响应数据存在接口层大小限制；不能承诺无限长度 SSE 完整归档。
- 不同 Hook 阶段和 reply 不保证具有统一 requestId。
- WebSocket 双向帧不在当前版本完整采集范围内。
- 插件上报应采用 best-effort 方式，不应阻断 New API 正常请求。

## 快速开始

```bash
cp .env.example .env
# 根据部署环境设置独立的 Admin Token、Plugin Token、32 字节 Base64 加密密钥和 New API 内网地址
docker compose up -d --build
```

访问 `http://127.0.0.1:7862/`。管理 API 使用 `Authorization: Bearer <AUDIT_ADMIN_TOKEN>`；插件上报使用 `Authorization: Bearer <AUDIT_PLUGIN_TOKEN>`。

生成 32 字节 Base64 加密密钥示例：

```bash
openssl rand -base64 32
```

## 本地开发

```bash
go test ./...
go vet ./...
go build ./cmd/server
node --check plugin/request-audit.js
```

## 安全

- 不要提交真实 `.env`、API Key、生产请求内容或审计数据。
- 备份加密数据时，必须单独备份 `AUDIT_ENCRYPTION_KEY`；丢失密钥后历史事件无法解密。
- 管理界面应额外放在 VPN、IP 白名单或受控反向代理之后。
- 重放请求会真实调用上游模型并可能产生费用；务必输入新的凭证，不要复用历史凭证。

## License

MIT
