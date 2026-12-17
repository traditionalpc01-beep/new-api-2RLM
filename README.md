# Request Audit

私人 New API 请求审计项目。

## 版本

- **v0.2.0**：简洁插件版。通过 New API 请求处理插件的六类 Hook 采集可用事件，并发送到独立审计服务。
- **v0.1.0**：完整透明代理版，保留在 `legacy/v0.1.0-full-proxy/`。

## 当前仓库初始化

本仓库由用户提供的现有 GitHub 仓库初始化。项目发布文件将按版本提交；请勿将真实密钥、生产请求日志或 .env 文件提交到仓库。

## 安全说明

插件接口不暴露原始客户端 HTTP Headers；Report 响应受 New API 插件接口限制。需要完整原始 HTTP 头和完整 SSE 归档时，请使用历史透明代理方案。阶段 Hook / reply 不一定具有统一 requestId。

## License

MIT
