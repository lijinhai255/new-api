// OmniHuman uses CVSubmitTask/CVGetResult, unlike Jimeng's video endpoints.
const MODEL = "jimeng_realman_avatar_picture_omni_v15";
export const meta = {
  apiVersion: 1,
  key: "jimeng-omnihuman",
  name: "OmniHuman 1.5",
  description: { en: "OmniHuman audio-driven portrait video generation", zh: "OmniHuman 音频驱动人像视频生成" },
  version: "1.0.0",
  author: { name: "lijinhai255" },
  channelTypes: [51],
  models: [MODEL],
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  // A separate model/provider price is required. No duration is guessed from
  // an untrusted audio URL and existing Jimeng per-second prices are untouched.
  usageSchema: { requests: { type: "number", unit: "count", description: { en: "Portrait video generation unit price", zh: "人像视频生成单价" } } },
  protocols: ["openai_video"],
  routes: [
    { method: "POST", path: "/jimeng-omnihuman/v1/videos", type: "submit", decode: "createTask", render: "taskCreated" },
    { method: "GET", path: "/jimeng-omnihuman/v1/videos/:task_id", type: "query", render: "taskStatus" },
  ],
};
function decode(ctx) {
  if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
  const input = ctx.body.value;
  if (!input || typeof input !== "object" || Array.isArray(input)) throw new Error("request body must be an object");
  const metadata = input.metadata || {};
  if (!metadata || typeof metadata !== "object" || Array.isArray(metadata)) throw new Error("metadata must be an object");
  const model = String(ctx.model || input.model || input.req_key || "").trim();
  if (!model) throw new Error("model is required");
  const body = {
    req_key: MODEL,
    image_url: input.image_url || input.image || input.input_reference || metadata.image_url,
    audio_url: input.audio_url || metadata.audio_url,
  };
  for (const key of ["image_url", "audio_url"])
    if (typeof body[key] !== "string" || !/^https?:\/\/[^\s]+$/i.test(body[key])) throw new Error(key + " must be a public HTTP URL");
  if (input.callback_url !== undefined || metadata.callback_url !== undefined) throw new Error("callback_url is not supported; query the task instead");
  for (const key of ["seed", "mask_url"]) if (input[key] !== undefined) body[key] = input[key];
  return { kind: "submit", model: model, action: "image_to_video", requestBody: body };
}
function isGateway(ctx) {
  return !!(ctx.upstream && ctx.upstream.kind === "new_api");
}
function modelFor(ctx) {
  const model = ctx.upstreamModel || ctx.model;
  if (model !== MODEL) throw new Error("unsupported OmniHuman model");
  return model;
}
function signedRequest(ctx, url, body) {
  const text = JSON.stringify(body);
  const headers = { "Content-Type": "application/json", Accept: "application/json" };
  if (isGateway(ctx)) headers.Authorization = "Bearer " + ctx.apiKey;
  else {
    const parts = String(ctx.apiKey || "").split("|");
    if (parts.length !== 2 || !parts[0].trim() || !parts[1].trim()) throw new Error("OmniHuman requires access_key|secret_key");
    const signed = utils.volcSignV4({
      Method: "POST",
      URL: url,
      Headers: { "Content-Type": "application/json" },
      Body: text,
      AccessKey: parts[0].trim(),
      SecretKey: parts[1].trim(),
      Region: "cn-north-1",
      Service: "cv",
    });
    Object.assign(headers, signed);
  }
  return { url: url, method: "POST", headers: headers, body: text };
}
export const native = {
  createTask: decode,
  taskCreated: (_ctx, task) => ({ code: 10000, data: { task_id: task.task_id } }),
  taskStatus: (_ctx, task) => {
    const output = Object.assign({}, task.data || {});
    output.data = Object.assign({}, output.data || {}, { task_id: task.task_id });
    if (task.status === "FAILURE") {
      output.code = 50000;
      output.message = task.fail_reason || "OmniHuman task failed";
      output.data.status = "failed";
    }
    return output;
  },
  error: (_ctx, error) => ({ code: error.httpStatus, message: error.message }),
};
export const protocols = { openai_video: { decodeRequest: decode, render: (_ctx, task) => task.data || {} } };
export function buildSubmitRequest(ctx) {
  const body = Object.assign({}, ctx.requestBody, { req_key: modelFor(ctx) });
  const url = ctx.baseUrl + (isGateway(ctx) ? "/jimeng-omnihuman/v1/videos" : "/?Action=CVSubmitTask&Version=2022-08-31");
  return signedRequest(ctx, url, body);
}
export function parseSubmitResponse(ctx, response) {
  const body = response.body || {};
  if (body.code !== 10000 || !body.data || !body.data.task_id) throw new Error("OmniHuman submission failed");
  return { taskId: String(body.data.task_id), taskData: body, state: { req_key: modelFor(ctx) } };
}
export function buildQueryRequest(ctx) {
  if (isGateway(ctx))
    return {
      url: ctx.baseUrl + "/jimeng-omnihuman/v1/videos/" + encodeURIComponent(ctx.taskId),
      method: "GET",
      headers: { Authorization: "Bearer " + ctx.apiKey, Accept: "application/json" },
    };
  return signedRequest(ctx, ctx.baseUrl + "/?Action=CVGetResult&Version=2022-08-31", { req_key: modelFor(ctx), task_id: ctx.taskId });
}
export function parseTaskResult(_ctx, body) {
  if (body.code !== 10000) return { status: "FAILURE", reason: "OmniHuman task failed" };
  const data = body.data || {};
  const status = { in_queue: "QUEUED", generating: "IN_PROGRESS", done: "SUCCESS", failed: "FAILURE", not_found: "FAILURE", expired: "FAILURE" }[data.status];
  if (!status) return { status: "UNKNOWN" };
  if (status === "SUCCESS" && !data.video_url) return { status: "FAILURE", reason: "OmniHuman returned no video" };
  return { status: status, url: data.video_url || undefined, reason: status === "FAILURE" ? "OmniHuman task failed or expired" : "" };
}
export function extractUsage() {
  return { requests: 1 };
}
export function listArtifacts(ctx) {
  return ctx.status === "SUCCESS" && ((ctx.data || {}).data || {}).video_url ? [{ key: "video", type: "video" }] : [];
}
export function buildContentRequest(ctx) {
  const url = ((ctx.data || {}).data || {}).video_url;
  if (ctx.artifactKey !== "video" || !url) throw new Error("artifact_not_found");
  return { url: url, method: ctx.clientRequest.method, credentialless: true };
}
