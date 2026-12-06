#!/usr/bin/env node
// decision-mcp: MCP stdio server for the decision mode of llama-server (POST /v1/decision).
//
// The model does not generate the answer token by token: every field of a finite schema (enum, boolean,
// bounded integer/number) is scored in one batched pass and comes back with probability, margin and entropy.
//
//   decide        text contexts
//   decide_image  images (files below the allowed roots, http(s) or data: URLs) plus optional text
//
// No dependencies (Node >= 18). Configuration via arguments (or env):
//   --url   DECISION_URL    base URL of llama-server         (default http://172.17.0.1:8085)
//   --model DECISION_MODEL  model alias sent with requests   (default: server default)
//   --roots DECISION_ROOTS  comma-separated folders images may be read from (default: /workspace and cwd)
//   --timeout-ms DECISION_TIMEOUT_MS                         (default 300000)
// An API key, if the server needs one, comes only from the env DECISION_API_KEY.

import { readFileSync, realpathSync, statSync } from "node:fs";
import path from "node:path";
import readline from "node:readline";

const PROTOCOL = "2025-06-18";
const MAX_IMAGE_BYTES = 10 * 1024 * 1024;
const MIME = { ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".webp": "image/webp",
               ".gif": "image/gif", ".bmp": "image/bmp" };

function arg(name, envName, def) {
  const i = process.argv.indexOf(`--${name}`);
  if (i > 0 && i + 1 < process.argv.length) return process.argv[i + 1];
  return process.env[envName] ?? def;
}

const BASE_URL = arg("url", "DECISION_URL", "http://172.17.0.1:8085").replace(/\/+$/, "");
const MODEL = arg("model", "DECISION_MODEL", "");
const TIMEOUT_MS = Number(arg("timeout-ms", "DECISION_TIMEOUT_MS", "300000"));
const ROOTS = arg("roots", "DECISION_ROOTS", ["/workspace", process.cwd()].join(","))
  .split(",").map((r) => r.trim()).filter(Boolean)
  .map((r) => { try { return realpathSync(r); } catch { return null; } })
  .filter(Boolean);

const SCHEMA_HELP =
  "Schema: an object mapping field name to a field spec. Field types: " +
  "{\"type\":\"enum\",\"choices\":[...]}, {\"type\":\"boolean\"}, " +
  "{\"type\":\"integer\",\"minimum\":0,\"maximum\":10}, {\"type\":\"number\",\"minimum\":0,\"maximum\":1,\"step\":0.1}. " +
  "Give every field a \"description\" phrased as the question to answer. Add \"nullable\":true or an " +
  "\"unknown\" choice when the input may not answer it. A JSON Schema object with \"properties\" also works.";

const COMMON_PROPS = {
  schema: { type: "object", description: SCHEMA_HELP },
  instructions: { type: "string", description: "Task description shown before the questions." },
  min_probability: { type: "number", description: "Mark a field as abstained when its probability is below this (0-1)." },
  min_margin: { type: "number", description: "Mark a field as abstained when top-1 minus top-2 probability is below this." },
  return_probs: { type: "boolean", description: "Also list every allowed value with its probability." },
};

const TOOLS = [
  {
    name: "decide",
    title: "Decision (text)",
    description:
      "Classify or rate text with fixed answer options and get a confidence per field. The answer is never " +
      "generated freely: each field's allowed values are scored, so the result always matches the schema. " +
      "Use it for categories, yes/no checks, ratings and priorities, also for many texts at once. " +
      "Read probability/margin: low values mean the model is unsure.",
    inputSchema: {
      type: "object",
      properties: {
        ...COMMON_PROPS,
        contexts: { type: "array", items: { type: "string" }, description: "Texts to decide on (1-256), each answered separately." },
        text: { type: "string", description: "A single text (alternative to contexts)." },
      },
      required: ["schema"],
    },
  },
  {
    name: "decide_image",
    title: "Decision (vision)",
    description:
      "Answer fixed-option questions about one or more images with a confidence per field, without " +
      "generating a description first. Images: file paths (relative to the working directory or absolute " +
      "below /workspace), http(s) URLs or data: URLs. It cannot read free text (OCR) out of an image.",
    inputSchema: {
      type: "object",
      properties: {
        ...COMMON_PROPS,
        images: { type: "array", items: { type: "string" }, description: "Images that form one context (all answered together)." },
        text: { type: "string", description: "Optional text that belongs to the images." },
        separate: { type: "boolean", description: "true: answer every image on its own (one result per image)." },
      },
      required: ["schema", "images"],
    },
  },
];

function imageURL(ref) {
  if (/^(https?:|data:)/i.test(ref)) return ref;
  const p = ref.startsWith("file://") ? ref.slice(7) : ref;
  let real;
  try { real = realpathSync(path.resolve(process.cwd(), p)); } catch { throw new Error(`image not found: ${ref}`); }
  if (!ROOTS.some((r) => real === r || real.startsWith(r + path.sep))) {
    throw new Error(`image outside the allowed folders (${ROOTS.join(", ")}): ${ref}`);
  }
  const mime = MIME[path.extname(real).toLowerCase()];
  if (!mime) throw new Error(`unsupported image type: ${ref} (png, jpg, webp, gif, bmp)`);
  const size = statSync(real).size;
  if (size > MAX_IMAGE_BYTES) throw new Error(`image larger than 10 MB: ${ref}`);
  return `data:${mime};base64,${readFileSync(real).toString("base64")}`;
}

function buildRequest(name, a) {
  if (!a.schema || typeof a.schema !== "object") throw new Error("schema (object) is required");
  const req = { schema: a.schema };
  if (MODEL) req.model = MODEL;
  if (a.instructions) req.instructions = a.instructions;
  if (a.return_probs) req.return_probs = true;
  if (a.min_probability != null || a.min_margin != null) {
    req.abstain = {};
    if (a.min_probability != null) req.abstain.min_probability = a.min_probability;
    if (a.min_margin != null) req.abstain.min_margin = a.min_margin;
  }
  if (name === "decide") {
    const contexts = Array.isArray(a.contexts) && a.contexts.length ? a.contexts : (a.text != null ? [a.text] : []);
    if (!contexts.length) throw new Error("contexts or text is required");
    req.contexts = contexts.map(String);
  } else {
    if (!Array.isArray(a.images) || !a.images.length) throw new Error("images is required");
    const parts = a.images.map((ref) => ({ type: "image_url", image_url: { url: imageURL(String(ref)) } }));
    const text = a.text ? [{ type: "text", text: String(a.text) }] : [];
    req.contexts = a.separate ? parts.map((p) => [p, ...text]) : [[...parts, ...text]];
  }
  return req;
}

function summarize(resp, labels) {
  const results = (resp.results ?? []).map((r, i) => {
    const fields = {};
    for (const [k, f] of Object.entries(r.fields ?? {})) {
      const o = { value: f.value, probability: round(f.probability) };
      if (f.margin != null) o.margin = round(f.margin);
      if (f.entropy != null) o.entropy = round(f.entropy);
      if (f.abstain) o.abstain = true;
      if (f.probs) o.probs = f.probs.map((v) => ({ value: v.value, probability: round(v.probability) }));
      if (f.text != null) o.text = f.text;
      fields[k] = o;
    }
    const out = { decision: r.decision, fields };
    if (labels) out.input = labels[i];
    if (r.abstained?.length) out.abstained = r.abstained;
    if (r.error) out.error = r.error;
    return out;
  });
  return { results, total_ms: round(resp.timings?.total_ms, 1) };
}

function round(x, d = 4) {
  return typeof x === "number" ? Number(x.toFixed(d)) : x;
}

async function callTool(name, a) {
  if (!TOOLS.some((t) => t.name === name)) throw new Error(`unknown tool: ${name}`);
  const req = buildRequest(name, a ?? {});
  const headers = { "Content-Type": "application/json" };
  if (process.env.DECISION_API_KEY) headers.Authorization = `Bearer ${process.env.DECISION_API_KEY}`;
  const res = await fetch(`${BASE_URL}/v1/decision`, {
    method: "POST", headers, body: JSON.stringify(req), signal: AbortSignal.timeout(TIMEOUT_MS),
  });
  const body = await res.text();
  let json;
  try { json = JSON.parse(body); } catch { json = null; }
  if (!res.ok) throw new Error(`decision server ${res.status}: ${json?.error?.message ?? body.slice(0, 500)}`);
  const labels = name === "decide_image" && a.separate ? a.images : null;
  return summarize(json, labels);
}

function send(msg) {
  process.stdout.write(JSON.stringify(msg) + "\n");
}

async function handle(msg) {
  const { id, method, params } = msg;
  const reply = (result) => id !== undefined && send({ jsonrpc: "2.0", id, result });
  const fail = (code, message) => id !== undefined && send({ jsonrpc: "2.0", id, error: { code, message } });
  switch (method) {
    case "initialize":
      return reply({
        protocolVersion: params?.protocolVersion ?? PROTOCOL,
        capabilities: { tools: {} },
        serverInfo: { name: "decision-mcp", version: "1.0.0" },
        instructions:
          "Fixed-option decisions with confidence via llama-server /v1/decision. Prefer these tools over " +
          "free-text answers when the result is a category, yes/no, a rating or a count.",
      });
    case "ping":
      return reply({});
    case "tools/list":
      return reply({ tools: TOOLS });
    case "tools/call":
      try {
        const out = await callTool(params?.name, params?.arguments);
        return reply({ content: [{ type: "text", text: JSON.stringify(out) }], structuredContent: out });
      } catch (e) {
        return reply({ content: [{ type: "text", text: String(e?.message ?? e) }], isError: true });
      }
    default:
      if (method?.startsWith("notifications/")) return;
      return fail(-32601, `method not found: ${method}`);
  }
}

const rl = readline.createInterface({ input: process.stdin, crlfDelay: Infinity });
rl.on("line", (line) => {
  if (!line.trim()) return;
  let msg;
  try { msg = JSON.parse(line); } catch { return send({ jsonrpc: "2.0", id: null, error: { code: -32700, message: "parse error" } }); }
  handle(msg).catch((e) => send({ jsonrpc: "2.0", id: msg.id ?? null, error: { code: -32603, message: String(e) } }));
});
