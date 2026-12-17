/**
 * Request Audit - New API request-processing plugin.
 *
 * This plugin sends only enrichment metadata to the private audit server.
 * Raw request headers, raw HTTP bodies and complete SSE bytes are captured
 * independently by the transparent recorder placed in front of New API.
 */
export const meta = {
  apiVersion: 1,
  key: "request-audit",
  name: { en: "Request Audit", zh: "请求审计" },
  description: {
    en: "Attach New API user, token, model, billing and request identifiers to transparent HTTP traces.",
    zh: "为透明 HTTP 录制记录补充 New API 用户、令牌、模型、计费和请求标识。"
  },
  version: "0.1.0",
  author: { name: "Private Request Audit" },
  icon: "text:RA",
  optional: true,
  configSchema: {
    type: "object",
    properties: {
      endpoint: {
        type: "string",
        title: { en: "Audit report URL", zh: "审计服务上报地址" },
        description: {
          en: "For example https://audit.example.com/api/plugin/report. The URL host is authorized for utils.fetch by this field.",
          zh: "例如 https://audit.example.com/api/plugin/report。此 URL 字段会授权插件向该主机发起上报。"
        },
        format: "url"
      },
      secret: {
        type: "string",
        title: { en: "Plugin report secret", zh: "插件上报密钥" },
        description: {
          en: "Must match AUDIT_PLUGIN_TOKEN on the audit service.",
          zh: "必须与审计服务中的 AUDIT_PLUGIN_TOKEN 一致。"
        },
        format: "password",
        minLength: 24
      }
    },
    required: ["endpoint", "secret"]
  }
};

export function report(ctx, record) {
  const endpoint = String(ctx.config.endpoint || "").trim();
  const secret = String(ctx.config.secret || "");
  if (!endpoint || !secret || !record || !record.requestId) return;

  // Do not duplicate prompt/response bodies here. The proxy stores the full
  // HTTP transaction; report is only the metadata side-channel.
  const response = record.response ? {
    status: record.response.status,
    contentType: record.response.contentType,
    stream: record.response.stream,
    bytes: record.response.bytes,
    truncated: record.response.truncated
  } : null;

  const compactRecord = {
    requestId: record.requestId,
    user: record.user || null,
    token: record.token || null,
    startedAt: record.startedAt,
    durationMs: record.durationMs,
    firstResponseMs: record.firstResponseMs,
    response,
    usage: record.usage || null,
    cost: record.cost || null,
    error: record.error || null,
    requestPlugins: record.requestPlugins || [],
    task: record.task ? {
      id: record.task.id,
      status: record.task.status,
      reason: record.task.reason || "",
      finishedAt: record.task.finishedAt
    } : null
  };

  const payload = {
    context: {
      format: ctx.format,
      path: ctx.path,
      model: ctx.model,
      upstreamModel: ctx.upstreamModel || "",
      group: ctx.group || "",
      channel: ctx.channel || null,
      attempt: ctx.attempt,
      user: ctx.user || null,
      token: ctx.token || null
    },
    record: compactRecord
  };

  const result = utils.fetch({
    url: endpoint,
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "Authorization": "Bearer " + secret
    },
    body: JSON.stringify(payload)
  });

  if (result.status < 200 || result.status >= 300) {
    throw new Error("Request Audit report endpoint returned HTTP " + result.status);
  }
}
