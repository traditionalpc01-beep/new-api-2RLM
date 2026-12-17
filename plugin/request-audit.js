/**
 * Request Audit 0.2.0
 * Observation-only New API plugin. Does not rewrite requests or mask replies.
 * See README.md for supported hooks and interface limitations.
 */
export const meta = {
  apiVersion: 1,
  key: "request-audit",
  name: { en: "Request Audit", zh: "请求审计" },
  description: { en: "Observe New API request processing and report metadata.", zh: "记录 New API 请求处理事件与最终报告。" },
  version: "0.2.0",
  author: { name: "Private Request Audit" },
  icon: "text:RA",
  optional: true,
  configSchema: {
    type: "object",
    properties: {
      endpoint: { type: "string", title: { en: "Audit event URL", zh: "审计服务地址" }, format: "url" },
      secret: { type: "string", title: { en: "Plugin secret", zh: "插件上报密钥" }, format: "password", minLength: 24 },
      captureStages: { type: "boolean", title: { en: "Capture request stages", zh: "记录请求处理阶段" }, default: true },
      captureReply: { type: "boolean", title: { en: "Capture reply chunks", zh: "记录回复片段" }, default: true },
      captureRequestBody: { type: "boolean", title: { en: "Include request bodies", zh: "记录请求 Body" }, default: true },
      keywordRules: { type: "string", title: { en: "Keyword rules", zh: "关键词规则" }, format: "keywords", default: "" }
    },
    required: ["endpoint", "secret"]
  }
};
function snapshot(ctx) {
  return { stage:ctx.stage||"", format:ctx.format||"", path:ctx.path||"", model:ctx.model||"", upstreamModel:ctx.upstreamModel||"", group:ctx.group||"", channel:ctx.channel||null, attempt:Number(ctx.attempt||0), user:ctx.user||null, token:ctx.token||null, instance:ctx.instance||null };
}
function send(ctx,type,data) {
  const endpoint=String(ctx.config.endpoint||"").trim(), secret=String(ctx.config.secret||"");
  if(!endpoint||!secret) return;
  const envelope={type,context:snapshot(ctx),data};
  let body=JSON.stringify(envelope);
  if(body.length>850*1024) {
    const d=data||{};
    envelope.data={requestId:d.requestId,startedAt:d.startedAt,durationMs:d.durationMs,usage:d.usage,cost:d.cost,truncated:true};
    body=JSON.stringify(envelope);
  }
  try { utils.fetch({url:endpoint,method:"POST",headers:{"Content-Type":"application/json","Authorization":"Bearer "+secret},body}); } catch (_) {}
}
function stage(ctx,name,req) {
  if(!ctx.config.captureStages) return;
  let hash="";
  try { if(req.body!==undefined) hash=utils.sha256(JSON.stringify(req.body),"hex"); } catch (_) {}
  let matches=[];
  try { if(ctx.config.keywordRules) matches=utils.keywords("keywordRules",JSON.stringify(req.body||""))||[]; } catch (_) {}
  send(ctx,name,{eventId:utils.uuid(),observedAt:utils.unixNow(),bodySha256:hash,body:ctx.config.captureRequestBody?req.body:undefined,form:Boolean(req.form),headers:req.headers,summary:req.summary,media:req.media,keywordMatches:matches});
}
export function ingress(ctx,req){stage(ctx,"ingress",req);return {action:"continue"};}
export function request(ctx,req){stage(ctx,"request",req);return {action:"continue"};}
export function outbound(ctx,req){stage(ctx,"outbound",req);return {action:"continue"};}
export function egress(ctx,req){stage(ctx,"egress",req);return {action:"continue"};}
export function reply(ctx,res){
  if(ctx.config.captureReply) send(ctx,"reply",{stream:Boolean(res.stream),outputs:(res.outputs||[]).map(o=>({index:o.index,offset:o.offset,final:Boolean(o.final),text:String(o.text||"")}))});
  return {action:"continue"};
}
export function report(ctx,record){send(ctx,"report",record);}
