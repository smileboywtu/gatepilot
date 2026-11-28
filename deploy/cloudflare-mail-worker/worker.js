/**
 * Copyright 2026 GatePilot Contributors
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

/**
 * GatePilot Cloudflare Email Routing Worker
 *
 * Supports two delivery modes (can be used independently or together):
 *   1. KV Pull Mode:
 *      - Bind a Cloudflare KV namespace named `MAIL_KV`.
 *      - GatePilot polls `GET /messages?to=<recipient>` with `Authorization: Bearer <GATEPILOT_SECRET>`.
 *   2. Webhook Push Mode:
 *      - Set `GATEPILOT_WEBHOOK_URL` (e.g. `https://your-gatepilot-host/api/v1/webhooks/mail`).
 *      - Incoming emails are forwarded via HTTP POST with `Authorization: Bearer <GATEPILOT_SECRET>`.
 *
 * Environment bindings:
 *   - MAIL_KV (optional KVNamespace): temporary storage for pull mode (10 min TTL).
 *   - GATEPILOT_WEBHOOK_URL (optional secret/var): webhook endpoint for push mode.
 *   - GATEPILOT_SECRET (recommended secret): Bearer token protecting HTTP endpoints and webhooks.
 *   - MAIL_TTL_SECONDS (optional var): KV retention in seconds (default: 600).
 */

const DEFAULT_TTL_SECONDS = 600;
const MAX_MESSAGES_PER_RECIPIENT = 20;

export default {
  /**
   * Cloudflare Email Routing handler.
   * Triggered whenever a catch-all email arrives for your configured domain.
   */
  async email(message, env, ctx) {
    const rawText = await new Response(message.raw).text();
    const parsed = parseRawEmail(rawText);

    const recipient = normalizeAddress(message.to || parsed.to);
    const sender = normalizeAddress(message.from || parsed.from);
    const subject = message.headers?.get("subject") || parsed.subject || "";

    const record = {
      id: `cf_${crypto.randomUUID().replace(/-/g, "").slice(0, 16)}`,
      to: recipient,
      from: sender,
      subject,
      body: parsed.body,
      received_at: new Date().toISOString(),
    };

    const tasks = [];

    if (env.MAIL_KV && recipient) {
      tasks.push(storeInKV(env, recipient, record));
    }

    if (env.GATEPILOT_WEBHOOK_URL) {
      tasks.push(pushToWebhook(env, record));
    }

    if (tasks.length > 0) {
      ctx.waitUntil(Promise.allSettled(tasks));
    }
  },

  /**
   * HTTP handler for health checks and KV pull mode queries.
   */
  async fetch(request, env) {
    const url = new URL(request.url);

    if (env.GATEPILOT_SECRET && !verifyBearer(request.headers.get("Authorization"), env.GATEPILOT_SECRET)) {
      return jsonResponse({ error: "unauthorized" }, 401);
    }

    if (request.method === "GET" && url.pathname === "/health") {
      return jsonResponse({
        status: "ok",
        service: "gatepilot-cloudflare-mail-worker",
        kv_bound: Boolean(env.MAIL_KV),
        webhook_configured: Boolean(env.GATEPILOT_WEBHOOK_URL),
        timestamp: new Date().toISOString(),
      });
    }

    if (url.pathname === "/messages") {
      if (!env.MAIL_KV) {
        return jsonResponse({ error: "MAIL_KV binding is not configured" }, 503);
      }

      const to = normalizeAddress(url.searchParams.get("to") || "");
      if (!to) {
        return jsonResponse({ error: "query parameter 'to' is required" }, 400);
      }

      const key = kvKey(to);

      if (request.method === "GET") {
        const stored = await env.MAIL_KV.get(key, { type: "json" });
        const messages = Array.isArray(stored) ? stored : [];
        if (url.searchParams.get("consume") === "true" && messages.length > 0) {
          await env.MAIL_KV.delete(key);
        }
        return jsonResponse({ to, messages });
      }

      if (request.method === "DELETE") {
        await env.MAIL_KV.delete(key);
        return jsonResponse({ status: "deleted", to });
      }

      return jsonResponse({ error: "method not allowed" }, 405);
    }

    return jsonResponse({ error: "not found" }, 404);
  },
};

async function storeInKV(env, recipient, record) {
  const key = kvKey(recipient);
  const ttl = Number.parseInt(env.MAIL_TTL_SECONDS || "", 10) || DEFAULT_TTL_SECONDS;
  const existing = await env.MAIL_KV.get(key, { type: "json" });
  const list = Array.isArray(existing) ? existing : [];
  list.push(record);
  const trimmed = list.slice(-MAX_MESSAGES_PER_RECIPIENT);
  await env.MAIL_KV.put(key, JSON.stringify(trimmed), { expirationTtl: Math.max(60, ttl) });
}

async function pushToWebhook(env, record) {
  const headers = {
    "Content-Type": "application/json",
  };
  if (env.GATEPILOT_SECRET) {
    headers["Authorization"] = `Bearer ${env.GATEPILOT_SECRET}`;
  }
  const resp = await fetch(env.GATEPILOT_WEBHOOK_URL, {
    method: "POST",
    headers,
    body: JSON.stringify(record),
  });
  if (!resp.ok) {
    throw new Error(`webhook push failed with status ${resp.status}`);
  }
}

function kvKey(recipient) {
  return `inbox:${recipient}`;
}

function normalizeAddress(addr) {
  if (!addr) return "";
  let s = String(addr).trim();
  const lt = s.lastIndexOf("<");
  if (lt !== -1) {
    const gt = s.indexOf(">", lt + 1);
    if (gt !== -1) {
      s = s.slice(lt + 1, gt);
    }
  }
  return s.trim().toLowerCase();
}

function verifyBearer(authHeader, expectedSecret) {
  if (!authHeader || !expectedSecret) return false;
  const parts = authHeader.trim().split(/\s+/);
  if (parts.length !== 2 || parts[0].toLowerCase() !== "bearer") {
    return false;
  }
  return timingSafeEqual(parts[1], expectedSecret);
}

function timingSafeEqual(a, b) {
  const enc = new TextEncoder();
  const ab = enc.encode(a);
  const bb = enc.encode(b);
  if (ab.length !== bb.length) return false;
  let diff = 0;
  for (let i = 0; i < ab.length; i++) {
    diff |= ab[i] ^ bb[i];
  }
  return diff === 0;
}

function parseRawEmail(raw) {
  const splitIdx = raw.indexOf("\r\n\r\n");
  const altIdx = raw.indexOf("\n\n");
  let headerBlock = "";
  let body = raw;

  if (splitIdx !== -1 && (altIdx === -1 || splitIdx < altIdx)) {
    headerBlock = raw.slice(0, splitIdx);
    body = raw.slice(splitIdx + 4);
  } else if (altIdx !== -1) {
    headerBlock = raw.slice(0, altIdx);
    body = raw.slice(altIdx + 2);
  }

  const headers = {};
  const unfolded = headerBlock.replace(/\r?\n[ \t]+/g, " ");
  for (const line of unfolded.split(/\r?\n/)) {
    const idx = line.indexOf(":");
    if (idx === -1) continue;
    const name = line.slice(0, idx).trim().toLowerCase();
    const value = line.slice(idx + 1).trim();
    headers[name] = value;
  }

  return {
    to: headers["to"] || "",
    from: headers["from"] || "",
    subject: headers["subject"] || "",
    body: body.trim(),
  };
}

function jsonResponse(payload, status = 200) {
  return new Response(JSON.stringify(payload), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}
