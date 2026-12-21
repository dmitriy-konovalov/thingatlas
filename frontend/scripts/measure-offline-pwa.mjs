#!/usr/bin/env node
// Measures first save, additional original-file selection and foreground
// refresh of an offline collection copy against a disposable backend.
//
// Prerequisites: built backend serving the PWA, Playwright Chromium installed.
// Run from frontend/:
//   node scripts/measure-offline-pwa.mjs
// Environment:
//   MEASURE_BASE_URL=http://127.0.0.1:7747
//   MEASURE_RUNS=3
//   MEASURE_OUTPUT=.runtime/offline-pwa-measurements.json
//
// The script seeds two collections through the backend API and drives the real
// /offline screen through a local throttling proxy. The network profile shapes
// only /api/v1/offline responses; the PWA shell is already loaded before the
// measured actions. Request bytes are the response Content-Length values.

import { createServer } from "node:http";
import { writeFile, mkdir } from "node:fs/promises";
import { dirname } from "node:path";
import zlib from "node:zlib";
import { chromium, devices } from "@playwright/test";

const backendUrl = (process.env.MEASURE_BASE_URL ?? "http://127.0.0.1:7747").replace(/\/$/, "");
const runs = Number(process.env.MEASURE_RUNS ?? "3");
const outputPath = process.env.MEASURE_OUTPUT ?? "";
const apiBase = `${backendUrl}/api/v1`;

const profiles = {
  typical: {
    items: 200,
    locations: 20,
    tags: 10,
    photos: 20,
    documents: 10,
  },
  large: {
    items: 2000,
    locations: 100,
    tags: 50,
    photos: 50,
    documents: 50,
  },
};

const networkProfile = {
  name: "Fast 4G (latency + download shaping on /api/v1/offline)",
  latencyMs: 40,
  downloadMbps: 9,
  uploadMbps: 1.5,
  cpuSlowdown: 4,
  device: "Pixel 7 (Playwright emulation)",
  shapedRoutes: ["/api/v1/offline/collections/{id}/snapshot", "/api/v1/offline/collections/{id}/files/{fileId}"],
};

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));

function log(message) {
  console.error(`[measure] ${message}`);
}

function crc32(buf) {
  let c = -1;
  for (let i = 0; i < buf.length; i += 1) {
    c ^= buf[i];
    for (let k = 0; k < 8; k += 1) c = (c >>> 1) ^ (0xedb88320 & -(c & 1));
  }
  return (c ^ -1) >>> 0;
}

function pngChunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length);
  const t = Buffer.from(type);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(Buffer.concat([t, data])));
  return Buffer.concat([len, t, data, crc]);
}

function makePng(width = 320, height = 240, seed = 42) {
  const raw = Buffer.alloc((width * 3 + 1) * height);
  let s = seed >>> 0;
  const rnd = () => {
    s = (s * 1664525 + 1013904223) >>> 0;
    return s >>> 24;
  };
  for (let y = 0; y < height; y += 1) {
    const off = y * (width * 3 + 1);
    raw[off] = 0;
    for (let x = 0; x < width; x += 1) {
      const p = off + 1 + x * 3;
      raw[p] = (x * 255 / width + rnd() * 0.4) | 0;
      raw[p + 1] = (y * 255 / height + rnd() * 0.4) | 0;
      raw[p + 2] = ((x + y) * 255 / (width + height) + rnd() * 0.4) | 0;
    }
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8;
  ihdr[9] = 2;
  return Buffer.concat([
    Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]),
    pngChunk("IHDR", ihdr),
    pngChunk("IDAT", zlib.deflateSync(raw, { level: 6 })),
    pngChunk("IEND", Buffer.alloc(0)),
  ]);
}

function makeDocument(size = 32 * 1024) {
  const buffer = Buffer.alloc(size);
  for (let i = 0; i < size; i += 1) buffer[i] = 0x20 + (i % 90);
  return buffer;
}

async function api(token, tenant, method, path, body, form) {
  const headers = { Authorization: token };
  if (tenant) headers["X-Tenant"] = tenant;
  let payload;
  if (form) {
    payload = form;
  } else if (body !== undefined) {
    headers["Content-Type"] = "application/json";
    payload = JSON.stringify(body);
  }
  const response = await fetch(`${apiBase}${path}`, { method, headers, body: payload });
  const text = await response.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = text;
    }
  }
  if (!response.ok) {
    throw new Error(`${method} ${path} -> ${response.status}: ${text.slice(0, 400)}`);
  }
  return data;
}

async function seedCollection(token, name, profile) {
  log(`seeding ${name}: ${profile.items} items, ${profile.locations} locations, ${profile.tags} tags, ${profile.photos} photos, ${profile.documents} documents`);
  const group = await api(token, "", "POST", "/groups", { name });
  const groupId = group.id;
  const types = await api(token, groupId, "GET", "/entity-types");
  const itemType = types.find(type => !type.isLocation);
  const locationType = types.find(type => type.isLocation);
  if (!itemType || !locationType) throw new Error("default entity types are missing");

  const tags = [];
  for (let i = 0; i < profile.tags; i += 1) {
    const tag = await api(token, groupId, "POST", "/tags", {
      name: `Tag ${String(i + 1).padStart(3, "0")}`,
      description: "",
      color: "",
      icon: "",
    });
    tags.push(tag.id);
  }

  const locations = [];
  const roots = Math.min(10, Math.max(1, Math.round(profile.locations / 5)));
  for (let i = 0; i < profile.locations; i += 1) {
    const parentId = i < roots ? null : locations[(i - roots) % roots].id;
    const location = await api(token, groupId, "POST", "/entities", {
      name: `Location ${String(i + 1).padStart(3, "0")}`,
      description: "",
      entityTypeId: locationType.id,
      quantity: 1,
      tagIds: [],
      ...(parentId ? { parentId } : {}),
    });
    locations.push(location);
  }

  const items = [];
  for (let i = 0; i < profile.items; i += 1) {
    const tagIds = [tags[i % tags.length]];
    if (tags.length > 1) tagIds.push(tags[(i * 7 + 3) % tags.length]);
    const item = await api(token, groupId, "POST", "/entities", {
      name: `Item ${String(i + 1).padStart(4, "0")}`,
      description: `Measurement item ${i + 1}`,
      entityTypeId: itemType.id,
      quantity: 1 + (i % 3),
      tagIds: [...new Set(tagIds)],
      parentId: locations[i % locations.length].id,
    });
    items.push(item);
    if (i > 0 && i % 500 === 0) log(`  created ${i}/${profile.items} items`);
  }

  const photoBuffer = makePng();
  const documentBuffer = makeDocument();
  for (let i = 0; i < profile.photos; i += 1) {
    const form = new FormData();
    form.append("file", new Blob([photoBuffer], { type: "image/png" }), "photo.png");
    form.append("name", `photo-${String(i + 1).padStart(3, "0")}.png`);
    form.append("type", "photo");
    form.append("primary", "true");
    await api(token, groupId, "POST", `/entities/${items[i].id}/attachments`, undefined, form);
    // Wait for each thumbnail before uploading the next photo so the SQLite
    // background thumbnail worker does not build a concurrent write backlog.
    let ready = false;
    for (let attempt = 0; attempt < 60; attempt += 1) {
      const probe = await api(token, groupId, "GET", `/offline/collections/${groupId}/snapshot`);
      const count = probe.entities.reduce(
        (total, entity) => total + entity.attachments.filter(entry => entry.kind === "thumbnail").length,
        0
      );
      if (count >= i + 1) {
        ready = true;
        break;
      }
      await sleep(250);
    }
    if (!ready) throw new Error(`thumbnail ${i + 1} did not finish for ${name}`);
  }
  for (let i = 0; i < profile.documents; i += 1) {
    const form = new FormData();
    form.append("file", new Blob([documentBuffer], { type: "text/plain" }), "note.txt");
    form.append("name", `note-${String(i + 1).padStart(3, "0")}.txt`);
    form.append("type", "attachment");
    form.append("primary", "false");
    await api(
      token,
      groupId,
      "POST",
      `/entities/${items[profile.photos + i].id}/attachments`,
      undefined,
      form
    );
  }

  const snapshot = await api(token, groupId, "GET", `/offline/collections/${groupId}/snapshot`);
  const thumbnailCount = snapshot.entities.reduce(
    (count, entity) => count + entity.attachments.filter(entry => entry.kind === "thumbnail").length,
    0
  );
  if (thumbnailCount < profile.photos) {
    throw new Error(`thumbnails incomplete for ${name}: ${thumbnailCount}/${profile.photos}`);
  }

  const attachments = snapshot.entities.flatMap(entity => entity.attachments);
  const thumbnails = attachments.filter(entry => entry.kind === "thumbnail");
  const originals = attachments.filter(entry => entry.kind === "original");
  const photoOriginals = originals.filter(entry => entry.type === "photo");
  const documentOriginals = originals.filter(entry => entry.type === "attachment");
  const sum = entries => entries.reduce((total, entry) => total + (entry.sizeBytes || 0), 0);
  log(`seeded ${name} (${groupId})`);
  return {
    groupId,
    entityCount: snapshot.entities.length,
    tagCount: snapshot.tags.length,
    snapshotBytes: Buffer.byteLength(JSON.stringify(snapshot)),
    attachmentCounts: {
      photos: photoOriginals.length,
      thumbnails: thumbnails.length,
      documents: documentOriginals.length,
    },
    attachmentBytes: {
      photoOriginals: sum(photoOriginals),
      thumbnails: sum(thumbnails),
      documents: sum(documentOriginals),
      allFiles: sum(attachments),
    },
    expected: {
      snapshotRequests: 1,
      defaultFileRequests: thumbnails.length,
      photoOriginals: photoOriginals.length,
      documentOriginals: documentOriginals.length,
    },
  };
}

function startThrottleProxy(targetBaseUrl) {
  const target = new URL(targetBaseUrl);
  const downloadBytesPerMs = (networkProfile.downloadMbps * 1024 * 1024) / 8 / 1000;
  const chunkIntervalMs = 20;
  const chunkBytes = Math.max(1, Math.floor(downloadBytesPerMs * chunkIntervalMs));

  async function writeShaped(res, body, statusCode, headers) {
    res.writeHead(statusCode, headers);
    await sleep(networkProfile.latencyMs);
    let offset = 0;
    while (offset < body.length) {
      const end = Math.min(body.length, offset + chunkBytes);
      const ok = res.write(body.subarray(offset, end));
      offset = end;
      if (offset >= body.length) break;
      await sleep(chunkIntervalMs);
      if (!ok) {
        await new Promise(resolve => res.once("drain", resolve));
      }
    }
    res.end();
  }

  const server = createServer((req, res) => {
    const shaped = req.url.startsWith("/api/v1/offline/");
    const upstream = (() => {
      try {
        return import("node:http").then(http => http.request({
          hostname: target.hostname,
          port: target.port || 80,
          path: req.url,
          method: req.method,
          headers: { ...req.headers, host: target.host },
        }));
      } catch (error) {
        return Promise.reject(error);
      }
    })();

    let settled = false;
    upstream
      .then(request => {
        request.on("response", upstreamRes => {
          if (!shaped) {
            res.writeHead(upstreamRes.statusCode || 502, upstreamRes.headers);
            upstreamRes.pipe(res);
            settled = true;
            return;
          }
          const chunks = [];
          upstreamRes.on("data", chunk => chunks.push(chunk));
          upstreamRes.on("end", () => {
            void writeShaped(
              res,
              Buffer.concat(chunks),
              upstreamRes.statusCode || 502,
              upstreamRes.headers
            );
            settled = true;
          });
        });
        request.on("error", () => {
          if (settled) return;
          res.writeHead(502, { "Content-Type": "text/plain" });
          res.end("bad gateway");
        });
        req.pipe(request);
      })
      .catch(() => {
        if (settled) return;
        res.writeHead(502, { "Content-Type": "text/plain" });
        res.end("bad gateway");
      });
  });

  return new Promise((resolve, reject) => {
    server.once("error", reject);
    server.listen(0, "127.0.0.1", () => {
      const address = server.address();
      resolve({
        origin: `http://127.0.0.1:${address.port}`,
        close: () => new Promise(done => server.close(() => done())),
      });
    });
  });
}

function median(values) {
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
}

function summarize(samples) {
  const durations = samples.map(sample => sample.durationMs);
  const requestCounts = samples.map(sample => sample.requests);
  const bodyBytes = samples.map(sample => sample.bodyBytes);
  return {
    runs: samples.length,
    durationMs: { median: median(durations), min: Math.min(...durations), max: Math.max(...durations), samples: durations },
    requests: { median: median(requestCounts), samples: requestCounts },
    bodyBytes: { median: median(bodyBytes), samples: bodyBytes },
    requestsDetail: samples[0].detail,
  };
}

async function measureCollection(browser, login, collection, origin) {
  const context = await browser.newContext({
    ...devices["Pixel 7"],
    locale: "ru-RU",
    serviceWorkers: "block",
  });
  const page = await context.newPage();

  const loginResponse = await context.request.post(`${origin}/api/v1/users/login`, {
    data: { username: login.email, password: login.password, stayLoggedIn: true },
  });
  if (!loginResponse.ok()) throw new Error(`browser login failed: ${loginResponse.status()}`);

  await page.addInitScript(({ collectionId }) => {
    localStorage.setItem(
      "homebox/preferences/location",
      JSON.stringify({ collectionId, language: "ru" })
    );
  }, { collectionId: collection.groupId });

  let phase = null;
  const entryByRequest = new WeakMap();
  page.on("request", request => {
    if (!phase) return;
    const url = new URL(request.url());
    if (!url.pathname.startsWith("/api/v1/offline/")) return;
    const entry = {
      method: request.method(),
      path: url.pathname,
      status: 0,
      bodyBytes: 0,
    };
    entryByRequest.set(request, entry);
    phase.requests.push(entry);
  });
  page.on("response", response => {
    const entry = entryByRequest.get(response.request());
    if (!entry) return;
    entry.status = response.status();
    const length = response.headers()["content-length"];
    entry.bodyBytes = length ? Number(length) : 0;
  });
  page.on("requestfailed", request => {
    if (new URL(request.url()).pathname.startsWith("/api/v1/offline/")) {
      log(`offline request failed: ${request.url()} ${request.failure()?.errorText}`);
    }
  });

  const cdp = await context.newCDPSession(page);
  await cdp.send("Emulation.setCPUThrottlingRate", { rate: networkProfile.cpuSlowdown });

  await page.goto(`${origin}/offline`, { waitUntil: "domcontentloaded" });
  const card = page.getByTestId(`offline-collection-${collection.groupId}`);
  await card.getByTestId("offline-save-collection").waitFor({ timeout: 30000 });
  await page.waitForTimeout(500);

  function startPhase() {
    phase = { requests: [], startedAt: performance.now() };
    return phase;
  }

  function finishPhase(active) {
    const finished = {
      durationMs: Math.round(performance.now() - active.startedAt),
      requests: active.requests.length,
      bodyBytes: active.requests.reduce((total, entry) => total + entry.bodyBytes, 0),
      detail: active.requests.map(entry => ({
        method: entry.method,
        path: entry.path,
        status: entry.status,
        bodyBytes: entry.bodyBytes,
      })),
    };
    phase = null;
    return finished;
  }

  async function waitForRequests(expectedTotal, timeout = 180000) {
    const deadline = Date.now() + timeout;
    while (Date.now() < deadline) {
      if (phase && phase.requests.length >= expectedTotal && phase.requests.every(entry => entry.status !== 0)) {
        return;
      }
      await sleep(25);
    }
    throw new Error(`expected ${expectedTotal} offline requests, got ${phase?.requests.length ?? 0}`);
  }

  async function waitForFilesReady(timeout = 180000) {
    await card
      .getByTestId("offline-collection-status")
      .filter({ hasText: "Онлайн" })
      .waitFor({ timeout });
    await card
      .getByTestId("offline-files-readiness")
      .filter({ hasText: "Файлы готовы" })
      .waitFor({ timeout });
  }

  async function waitChecked(locator, timeout = 30000) {
    const testId = await locator.getAttribute("data-testid");
    await page.waitForFunction(
      id => document.querySelector(`[data-testid="${id}"]`)?.getAttribute("aria-checked") === "true",
      testId,
      { timeout, polling: 50 }
    );
  }

  const results = { firstSave: [], additionalOriginals: [], refresh: [] };

  for (let run = 0; run < runs; run += 1) {
    log(`${collection.name}: run ${run + 1}/${runs}`);
    const remove = card.getByTestId("offline-remove-collection");
    if (await remove.isVisible().catch(() => false)) {
      await remove.click();
      await card.getByTestId("offline-save-collection").waitFor({ timeout: 30000 });
    }

    const savePhase = startPhase();
    await card.getByTestId("offline-save-collection").click();
    await waitForRequests(collection.expected.snapshotRequests + collection.expected.defaultFileRequests);
    await waitForFilesReady();
    results.firstSave.push(finishPhase(savePhase));

    const originalsPhase = startPhase();
    let requested = 0;
    if (collection.expected.photoOriginals > 0) {
      const photoType = card.locator('[data-testid^="offline-type-"][data-testid$="-photo"]').first();
      await photoType.click();
      await waitChecked(photoType);
      requested += collection.expected.photoOriginals;
      await waitForRequests(requested);
      await waitForFilesReady();
    }
    if (collection.expected.documentOriginals > 0) {
      const attachmentType = card
        .locator('[data-testid^="offline-type-"][data-testid$="-attachment"]')
        .first();
      await attachmentType.click();
      await waitChecked(attachmentType);
      requested += collection.expected.documentOriginals;
      await waitForRequests(requested);
      await waitForFilesReady();
    }
    results.additionalOriginals.push(finishPhase(originalsPhase));

    const refreshPhase = startPhase();
    await card.getByTestId("offline-refresh-collection").click();
    await waitForRequests(collection.expected.snapshotRequests);
    await waitForFilesReady();
    results.refresh.push(finishPhase(refreshPhase));

    log(
      `${collection.name}: save ${results.firstSave.at(-1).durationMs}ms, originals ${results.additionalOriginals.at(-1).durationMs}ms, refresh ${results.refresh.at(-1).durationMs}ms`
    );
  }

  await context.close();
  return {
    collection: collection.name,
    groupId: collection.groupId,
    totals: {
      entities: collection.entityCount,
      tags: collection.tagCount,
      snapshotBytes: collection.snapshotBytes,
      attachmentCounts: collection.attachmentCounts,
      attachmentBytes: collection.attachmentBytes,
    },
    firstSave: summarize(results.firstSave),
    additionalOriginals: summarize(results.additionalOriginals),
    refresh: summarize(results.refresh),
  };
}

async function main() {
  const stamp = Date.now();
  const email = `offline-measure-${stamp}@example.com`;
  const password = "Measure-Pass-123!";
  log(`registering ${email} at ${backendUrl}`);
  await api("", "", "POST", "/users/register", { email, password, name: "Offline Measure", token: "" });
  const login = await api("", "", "POST", "/users/login", { username: email, password, stayLoggedIn: true });
  const token = login.token;

  const seeded = [];
  for (const [name, profile] of Object.entries(profiles)) {
    const collection = await seedCollection(token, `Offline ${name}`, profile);
    seeded.push({ name, ...collection });
  }

  const proxy = await startThrottleProxy(backendUrl);
  const browser = await chromium.launch();
  try {
    const measurements = [];
    for (const collection of seeded) {
      measurements.push(await measureCollection(browser, { email, password }, collection, proxy.origin));
    }
    const report = {
      generatedAt: new Date().toISOString(),
      backendUrl,
      proxyOrigin: proxy.origin,
      build: process.env.MEASURE_BUILD ?? null,
      networkProfile,
      runs,
      measurements,
    };
    const serialized = JSON.stringify(report, null, 2);
    if (outputPath) {
      await mkdir(dirname(outputPath), { recursive: true });
      await writeFile(outputPath, `${serialized}\n`);
      log(`wrote ${outputPath}`);
    }
    console.log(serialized);
  } finally {
    await browser.close();
    await proxy.close();
  }
}

main().catch(error => {
  console.error(error);
  process.exit(1);
});
