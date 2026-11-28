// Vidu's asynchronous image API, served through the host image protocol.
// https://platform.vidu.com/docs/api-reference/image-generation
export const meta = {
  apiVersion: 1,
  key: "vidu-image",
  name: "Vidu Images",
  description: { en: "Vidu image generation and editing", zh: "Vidu 图片生成与编辑" },
  version: "1.0.0",
  author: { name: "lijinhai255" },
  channelTypes: [52],
  models: ["viduq2", "viduq1"],
  fetchMode: "per_task",
  upstreams: ["vendor", "new_api"],
  usageSchema: { image_count: { type: "number", unit: "count", description: { en: "Image generation unit price", zh: "图片生成单价" } } },
  routes: [
    { method: "POST", path: "/ent/v2/reference2image", type: "submit", decode: "createTask", render: "taskCreated" },
    { method: "GET", path: "/ent/v2/tasks/:task_id/creations", type: "query", render: "taskStatus" },
  ],
  protocols: ["openai_image"],
};

function imageRequest(ctx) {
  const body = ctx.body || {};
  let value, images;
  if (body.kind === "json") {
    value = body.value;
    if (!value || typeof value !== "object" || Array.isArray(value)) throw new Error("request body must be an object");
    images = value.images === undefined ? [] : value.images;
    if (!Array.isArray(images)) throw new Error("images must be an array");
  } else if (body.kind === "multipart") {
    value = {};
    for (const key of Object.keys(body.fields || {})) value[key] = body.fields[key][0];
    images = (body.files || [])
      .filter((file) => /^(image|image\[\]|image\[\d+\])$/.test(file.field))
      .map((file) => ({ __fileRef: file.ref, encoding: "dataUrl", maxBytes: 10 * 1024 * 1024 }));
  } else throw new Error("JSON or multipart body required");
  const model = String(ctx.model || value.model || "").trim();
  if (!model) throw new Error("model is required");
  if (value.n !== undefined && Number(value.n) !== 1) throw new Error("Vidu generates one image per request; n must be 1");
  if (images.length > 7) throw new Error("at most 7 reference images are supported");
  for (const image of images)
    if (!(image && typeof image === "object" && image.__fileRef) && (typeof image !== "string" || !image.trim())) throw new Error("invalid reference image");
  const prompt = typeof value.prompt === "string" ? value.prompt.trim() : "";
  if (!prompt && !images.length) throw new Error("prompt or reference image is required");
  if (model === "viduq1" && !images.length) throw new Error("viduq1 requires a reference image");
  if (value.callback_url !== undefined) throw new Error("callback_url is not supported; query the task instead");
  const request = { model: model, prompt: prompt, images: images };
  for (const key of ["aspect_ratio", "seed", "watermark", "wm_position", "payload"]) if (value[key] !== undefined) request[key] = value[key];
  return { kind: "submit", model: model, action: "image_generation", requestBody: request };
}

function root(ctx) {
  return ctx.baseUrl + (ctx.upstream && ctx.upstream.kind === "new_api" ? "/vidu-image" : "") + "/ent/v2";
}
function headers(ctx) {
  return {
    "Content-Type": "application/json",
    Accept: "application/json",
    Authorization: (ctx.upstream && ctx.upstream.kind === "new_api" ? "Bearer " : "Token ") + ctx.apiKey,
  };
}
function resultImages(data) {
  return data && Array.isArray(data.creations) ? data.creations.filter((image) => image && typeof image.url === "string" && image.url.trim()) : [];
}
export const native = {
  createTask: imageRequest,
  taskCreated: (_ctx, task) => Object.assign({}, task.data || {}, { task_id: task.task_id }),
  taskStatus: (_ctx, task) => {
    const result = Object.assign({}, task.data || {}, { id: task.task_id, state: task.status === "FAILURE" ? "failed" : (task.data || {}).state });
    delete result.task_id;
    return result;
  },
  error: (_ctx, error) => ({ code: error.code, message: error.message }),
};
export const protocols = {
  openai_image: {
    decodeRequest: imageRequest,
    render: (_ctx, task) => ({ data: resultImages(task.data).map((image) => ({ url: image.url })) }),
  },
};
export function buildSubmitRequest(ctx) {
  const model = ctx.upstreamModel || ctx.model;
  if (!["viduq2", "viduq1"].includes(model)) throw new Error("unsupported Vidu image model");
  const body = Object.assign({}, ctx.requestBody, { model: model });
  if (model === "viduq1" && !body.images.length) throw new Error("viduq1 requires a reference image");
  return { url: root(ctx) + "/reference2image", method: "POST", headers: headers(ctx), body: body };
}
export function parseSubmitResponse(_ctx, response) {
  const body = response.body || {};
  if (!body.task_id || body.state === "failed") throw new Error("Vidu image submission failed");
  return { taskId: String(body.task_id), taskData: body };
}
export function buildQueryRequest(ctx) {
  return { url: root(ctx) + "/tasks/" + encodeURIComponent(ctx.taskId) + "/creations", method: "GET", headers: headers(ctx) };
}
export function parseTaskResult(_ctx, body) {
  const status = { created: "SUBMITTED", queueing: "SUBMITTED", processing: "IN_PROGRESS", success: "SUCCESS", failed: "FAILURE" }[body.state];
  if (!status) return { status: "UNKNOWN" };
  if (status === "SUCCESS" && !resultImages(body).length) return { status: "FAILURE", reason: "Vidu returned no image" };
  return {
    status: status,
    reason: status === "FAILURE" ? String(body.err_code || "Vidu image generation failed") : "",
    url: resultImages(body).length ? resultImages(body)[0].url : undefined,
  };
}
export function extractUsage() {
  return { image_count: 1 };
}
export function extractUsageOnComplete(_ctx, _result, body) {
  const count = resultImages(body).length;
  return count > 0 && count <= 128 ? { image_count: count } : null;
}
export function listArtifacts(ctx) {
  return ctx.status === "SUCCESS" ? resultImages(ctx.data).map((_image, index) => ({ key: "image_" + index, type: "image" })) : [];
}
export function buildContentRequest(ctx) {
  const match = /^image_(\d+)$/.exec(ctx.artifactKey);
  const image = match && resultImages(ctx.data)[Number(match[1])];
  if (!image) throw new Error("artifact_not_found");
  return { url: image.url, method: ctx.clientRequest.method, credentialless: true };
}
