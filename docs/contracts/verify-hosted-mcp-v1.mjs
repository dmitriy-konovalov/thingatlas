#!/usr/bin/env node
// Verifies the hosted MCP v1 matrix against its pinned core revision and the
// current checkout. Uses only Node built-ins; run from the repository root.
import { execFileSync } from "node:child_process";
import { createHash } from "node:crypto";
import { readFileSync } from "node:fs";

const matrixPath = "docs/contracts/hosted-mcp-v1.matrix.json";
const matrix = JSON.parse(readFileSync(matrixPath, "utf8"));
const failures = [];

function fail(message) {
  failures.push(message);
}

function git(args) {
  return execFileSync("git", args, { encoding: "utf8" });
}

function sha256(data) {
  return "sha256:" + createHash("sha256").update(data).digest("hex");
}

function normalizePath(path) {
  return path.replace(/(\{[^}]+\}|\*)/g, "{}");
}

function sourceRouteTable(commit) {
  const path = "backend/app/api/middleware_app_keys.go";
  const source = git(["show", `${commit}:${path}`]);
  const marker = "appKeyRouteTable = []appKeyRoutePattern{";
  const start = source.indexOf(marker);
  if (start < 0) throw new Error("appKeyRouteTable not found in " + path);
  const rest = source.slice(start + marker.length);
  const end = rest.indexOf("\n\t}\n)");
  if (end < 0) throw new Error("appKeyRouteTable end not found in " + path);
  const block = rest.slice(0, end);
  const pattern =
    /appKeyRoute\(http\.Method(\w+),\s*"([^"]+)",\s*([^)]+)\)/g;
  const routes = [];
  for (const match of block.matchAll(pattern)) {
    const method = match[1].toUpperCase();
    const path = "/api/v1/" + match[2];
    const policy = match[3].trim();
    let access;
    let collectionScoped;
    let labelmaker;
    switch (policy) {
      case "appKeyRoutePolicy{}":
        access = "account";
        collectionScoped = false;
        labelmaker = false;
        break;
      case "appKeyReadRoute":
        access = "read";
        collectionScoped = true;
        labelmaker = false;
        break;
      case "appKeyWriteRoute":
        access = "write";
        collectionScoped = true;
        labelmaker = false;
        break;
      case "appKeyLabelRoute":
        access = "read";
        collectionScoped = true;
        labelmaker = true;
        break;
      default:
        throw new Error(`unknown app-key route policy: ${policy}`);
    }
    routes.push({ method, path, access, collectionScoped, labelmaker });
  }
  return { path, source, routes };
}

if (matrix.contract !== "hosted-mcp-v1" || matrix.version !== 1) {
  fail("unexpected contract name or version");
}
if (matrix.protocolVersion !== "2026-07-28") {
  fail("protocolVersion must be 2026-07-28");
}
if (!/^[0-9a-f]{40}$/.test(matrix.sourceRevision || "")) {
  fail("sourceRevision must be a full lowercase Git commit hash");
}

if (matrix.routeCount !== 58 || matrix.routes.length !== 58) {
  fail(`matrix must contain 58 routes, got routeCount=${matrix.routeCount} routes=${matrix.routes.length}`);
}
if (new Set(matrix.tools).size !== matrix.tools.length) {
  fail("tool names must be unique");
}

const expectedSourceFiles = [
  "backend/app/api/middleware_app_keys.go",
  "backend/app/api/middleware_app_keys_test.go",
  "backend/app/api/routes.go",
];
for (const path of expectedSourceFiles) {
  if (!matrix.sourceFiles || !matrix.sourceFiles[path]) {
    fail(`sourceFiles is missing ${path}`);
  }
}

let table;
try {
  table = sourceRouteTable(matrix.sourceRevision);
} catch (error) {
  fail(`cannot read source route table: ${error.message}`);
}

if (table) {
  for (const [path, expected] of Object.entries(matrix.sourceFiles || {})) {
    const pinned = sha256(git(["show", `${matrix.sourceRevision}:${path}`]));
    if (pinned !== expected) {
      fail(`${path} at sourceRevision has ${pinned}, matrix pins ${expected}`);
    }
    let current;
    try {
      current = sha256(readFileSync(path));
    } catch {
      fail(`cannot read current ${path}`);
      continue;
    }
    if (current !== expected) {
      fail(`${path} changed since sourceRevision; update the matrix and sourceRevision`);
    }
  }

  const sourceByKey = new Map();
  for (const route of table.routes) {
    const key = `${route.method} ${normalizePath(route.path)}`;
    if (sourceByKey.has(key)) fail(`duplicate source route ${key}`);
    sourceByKey.set(key, route);
  }
  if (table.routes.length !== matrix.routeCount) {
    fail(`source route table has ${table.routes.length} entries, matrix has ${matrix.routeCount}`);
  }

  const matrixByKey = new Map();
  for (const route of matrix.routes) {
    const key = `${route.method} ${normalizePath(route.path)}`;
    if (matrixByKey.has(key)) fail(`duplicate matrix route ${key}`);
    matrixByKey.set(key, route);
  }

  for (const [key, source] of sourceByKey) {
    const entry = matrixByKey.get(key);
    if (!entry) {
      fail(`source route missing from matrix: ${key}`);
      continue;
    }
    if (entry.access !== source.access) {
      fail(`${key}: access is ${entry.access}, source policy is ${source.access}`);
    }
    if (entry.xTenant !== source.collectionScoped) {
      fail(`${key}: xTenant must equal source collectionScoped=${source.collectionScoped}`);
    }
    if (entry.requiresOrdinaryAccess !== source.collectionScoped) {
      fail(`${key}: requiresOrdinaryAccess must equal source collectionScoped=${source.collectionScoped}`);
    }
    if (source.labelmaker !== entry.special.includes("labelImageOnly")) {
      fail(`${key}: labelmaker condition does not match source policy`);
    }
    if (source.labelmaker && !entry.special.includes("noPrint")) {
      fail(`${key}: labelmaker route must forbid print`);
    }
    if (entry.restoreWritesClosed !== (entry.mutates && entry.xTenant)) {
      fail(`${key}: restoreWritesClosed must be true exactly for mutating collection routes`);
    }
    if (entry.mutates && !["POST", "PUT", "PATCH", "DELETE"].includes(entry.method)) {
      fail(`${key}: mutates is true for a safe method`);
    }
  }
  for (const key of matrixByKey.keys()) {
    if (!sourceByKey.has(key)) fail(`matrix route not present in source table: ${key}`);
  }
  if (table.routes.length !== matrix.routeCount || matrixByKey.size !== matrix.routeCount) {
    fail("route counts differ after normalization");
  }
}

const routesByKey = new Map(
  matrix.routes.map((route) => [`${route.method} ${route.path}`, route]),
);
const required = [
  ["GET /api/v1/groups/all", ["publicRestUnchanged", "mcpProjection", "emptyListWhenNoAccess", "permissionErrorNotList"]],
  ["POST /api/v1/group/exports", ["readButMutates", "writeRestoreClosed", "exportQueue", "recheckBeforeBuildAndPublish"]],
  ["GET /api/v1/entities/{id}/attachments/{attachment_id}", ["fileRoute", "restoreFilesGate", "externalLinkNoFetch", "streamRecheck1s"]],
  ["POST /api/v1/entities/{id}/attachments/external", ["externalNoFetch", "noSSRF"]],
];
for (const [key, conditions] of required) {
  const entry = routesByKey.get(key);
  if (!entry) {
    fail(`required route missing: ${key}`);
    continue;
  }
  for (const condition of conditions) {
    if (!entry.special.includes(condition)) {
      fail(`${key}: missing special condition ${condition}`);
    }
  }
}

for (const entry of matrix.routes) {
  if (!entry.tool || typeof entry.tool !== "string") {
    fail(`${entry.method} ${entry.path}: missing tool name`);
  }
  if (!entry.responseType || !entry.mcpResult) {
    fail(`${entry.tool}: missing response type`);
  }
  if (!Number.isInteger(entry.successStatus)) {
    fail(`${entry.tool}: successStatus must be an integer`);
  }
  if (entry.mcpResult === "file" && !entry.fileRoute) {
    fail(`${entry.tool}: file result requires fileRoute`);
  }
  if (entry.mcpResult === "upload" && !entry.fileRoute) {
    fail(`${entry.tool}: upload result requires fileRoute`);
  }
  if (entry.mcpResult !== "file" && entry.mcpResult !== "upload" && entry.fileRoute) {
    fail(`${entry.tool}: fileRoute is only valid for file/upload tools`);
  }
}

if (failures.length) {
  console.error(`hosted MCP v1 matrix verification failed (${failures.length}):`);
  for (const failure of failures) console.error(" - " + failure);
  process.exit(1);
}
console.log(
  `hosted MCP v1 matrix verified: ${matrix.routeCount} routes match ${matrix.sourceRevision}`,
);
