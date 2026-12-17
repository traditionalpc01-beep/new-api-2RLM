/**
 * Request Audit 0.1.0 metadata reporter.
 * Raw HTTP payloads are captured by the transparent recorder, not this hook.
 */
export const meta = {
  apiVersion: 1,
  key: "request-audit",
  name: { en: "Request Audit", zh: "请求审计" },
  description: { en: "Attach New API metadata to transparent HTTP traces.", zh: "为透明 HTTP 录制补充 New API 元数据。" },
  version: "0.1.0",
  author: { name: "Private Request Audit" },
  icon: "text:RA",
  optional: true,
  configSchema: {
    type: "object",
    properties: {
      endpoint: { type: "string", title: { en: "Audit report URL", zh: "审计服务上报地址" }, format: "url" },
      secret: { type: "string", title: { en: "Plugin report secret", zh: "插件上报密钥" }, format: "password", minLength: 24 }
    },
    required: ["endpoint", "secret"]
  }
};
export function report(ctx, record) {
  const endpoint = String(ctx.config.endpoint || "").trim();
  const secret = String(ctx.config.secret || "");
  if (!endpoint || !secret || !record || !record.requestId) return;
  const payload = {
    context: { format: ctx.format, path: ctx.path, model: ctx.model, upstreamModel: ctx.upstreamModel || "", group: ctx.group || "", channel: ctx.channel || null, attempt: ctx.attempt, user: ctx.user || null, token: ctx.token || null },
    record: {
      requestId: record.requestId, user: record.user || null, token: record.token || null,
      startedAt: record.startedAt, durationMs: record.durationMs, firstResponseMs: record.firstResponseMs,
      response: record.response ? { status: record.response.status, contentType: record.response.contentType, stream: record.response.stream, bytes: record.response.bytes, truncated: record.response.truncated } : null,
      usage: record.usage || null, cost: record.cost || null, error: record.error || null,
      requestPlugins: record.requestPlugins || [], task: record.task || null
    }
  };
  const result = utils.fetch({ url:endpoint, method:"POST", headers:{"Content-Type":"application/json","Authorization":"Bearer "+secret}, body:JSON.stringify(payload) });
  if (result.status < 200 || result.status >= 300) throw new Error("Request Audit report endpoint returned HTTP "+result.status);
}
