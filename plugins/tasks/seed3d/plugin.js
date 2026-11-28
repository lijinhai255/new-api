// Seed3D returns a ZIP archive; it must not be advertised as a video artifact.
// https://docs.volcengine.com/docs/ark/get-3d-generation-task-api
const MODEL = "doubao-seed3d-2-0-260328";
export const meta = {
  apiVersion: 1,
  key: "seed3d",
  name: "Seed3D",
  description: { en: "Doubao Seed3D generation with downloadable 3D archives", zh: "豆包 Seed3D 三维生成与文件下载" },
  version: "1.0.0",
  author: { name: "lijinhai255" },
  channelTypes: [45, 54],
  models: [MODEL],
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  // Deliberately isolated per-call pricing; no Seedance video price or token
  // estimate is applied to a 3D model. Administrators configure this model.
  usageSchema: { requests: { type: "number", unit: "count", description: { en: "3D generation unit price", zh: "三维生成单价" } } },
  routes: [
    { method: "POST", path: "/seed3d/v1/tasks", type: "submit", decode: "createTask", render: "taskCreated" },
    { method: "GET", path: "/seed3d/v1/tasks/:task_id", type: "query", render: "taskStatus" },
  ],
};
function decode(ctx) {
  if (!ctx.body || ctx.body.kind !== "json") throw new Error("JSON body required");
  const input = ctx.body.value;
  if (!input || typeof input !== "object" || Array.isArray(input)) throw new Error("request body must be an object");
  const model = typeof input.model === "string" ? input.model.trim() : "";
  if (!model) throw new Error("model is required");
  if (!Array.isArray(input.content) || input.content.length < 1 || input.content.length > 16) throw new Error("content must contain 1 to 16 input items");
  const body = { model: model, content: input.content };
  for (const key of ["seed", "fileformat", "subdivisionlevel"]) if (input[key] !== undefined) body[key] = input[key];
  if (input.callback_url !== undefined) throw new Error("callback_url is not supported; query the task instead");
  return { kind: "submit", model: model, action: "3d_generation", requestBody: body };
}
function gateway(ctx) {
  return !!(ctx.upstream && ctx.upstream.kind === "new_api");
}
function headers(ctx) {
  return { "Content-Type": "application/json", Accept: "application/json", Authorization: "Bearer " + ctx.apiKey };
}
function fileURL(data) {
  const url = data && data.content && data.content.file_url;
  return typeof url === "string" ? url.trim() : "";
}
export const native = {
  createTask: decode,
  taskCreated: (_ctx, task) => Object.assign({}, task.data || {}, { id: task.task_id }),
  taskStatus: (_ctx, task) => Object.assign({}, task.data || {}, { id: task.task_id, status: task.status === "FAILURE" ? "failed" : (task.data || {}).status }),
  error: (_ctx, error) => ({ error: { code: error.code, message: error.message } }),
};
export function buildSubmitRequest(ctx) {
  const model = ctx.upstreamModel || ctx.model;
  if (model !== MODEL) throw new Error("unsupported Seed3D model");
  return {
    url: ctx.baseUrl + (gateway(ctx) ? "/seed3d/v1/tasks" : "/api/v3/contents/generations/tasks"),
    method: "POST",
    headers: headers(ctx),
    body: Object.assign({}, ctx.requestBody, { model: model }),
  };
}
export function parseSubmitResponse(_ctx, response) {
  const body = response.body || {};
  if (!body.id || body.error) throw new Error("Seed3D submission failed");
  return { taskId: String(body.id), taskData: body };
}
export function buildQueryRequest(ctx) {
  return {
    url: ctx.baseUrl + (gateway(ctx) ? "/seed3d/v1/tasks/" : "/api/v3/contents/generations/tasks/") + encodeURIComponent(ctx.taskId),
    method: "GET",
    headers: headers(ctx),
  };
}
export function parseTaskResult(_ctx, body) {
  const status = { queued: "QUEUED", running: "IN_PROGRESS", succeeded: "SUCCESS", failed: "FAILURE", cancelled: "FAILURE" }[body.status];
  if (!status) return { status: "UNKNOWN" };
  if (status === "SUCCESS" && !fileURL(body)) return { status: "FAILURE", reason: "Seed3D returned no file" };
  return { status: status, url: fileURL(body) || undefined, reason: status === "FAILURE" ? "Seed3D generation failed or was cancelled" : "" };
}
export function extractUsage() {
  return { requests: 1 };
}
export function listArtifacts(ctx) {
  return ctx.status === "SUCCESS" && fileURL(ctx.data) ? [{ key: "file", type: "file", mimeType: "application/zip" }] : [];
}
export function buildContentRequest(ctx) {
  const url = fileURL(ctx.data);
  if (ctx.artifactKey !== "file" || !url) throw new Error("artifact_not_found");
  return { url: url, method: ctx.clientRequest.method, credentialless: true };
}
