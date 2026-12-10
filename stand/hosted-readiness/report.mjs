#!/usr/bin/env node
// Assemble the readiness report from the step results and the load profile.
import fs from "node:fs";
import path from "node:path";

const [runtime, profile] = process.argv.slice(2);
const stepsDir = path.join(runtime, "steps");
const steps = fs
  .readdirSync(stepsDir)
  .filter(name => name.endsWith(".json"))
  .map(name => JSON.parse(fs.readFileSync(path.join(stepsDir, name), "utf8")))
  .sort((a, b) => a.name.localeCompare(b.name));

let load = null;
try {
  load = JSON.parse(fs.readFileSync(path.join(runtime, "load.json"), "utf8"));
} catch {
  load = null;
}

const failed = steps.filter(step => step.status !== "passed");
const criteria = [
  {
    id: "1",
    title: "Identity, collections, search, photo, invitations, revocation, isolation and lifecycle",
    steps: ["identity", "core", "restore"],
    note:
      "The identity scenario covers sign-in, logout, IdP revocation, an open tab, addressed invitations and cross-collection isolation. " +
      "The core scenario covers first and additional collections, search, a stored photo, growth limits and closure/deletion. " +
      "The restore rehearsal covers revoked and deleted access after recovery.",
  },
  {
    id: "2",
    title: "Commercial HTTPS delivery, retries and old paths",
    steps: ["core"],
    note:
      "The core scenario delivers through the public HTTPS service route: record, exact replay, stale revision, same-revision conflict, " +
      "failed delivery followed by a fresh revision, a user token that cannot deliver, and the retired per-collection activity route. " +
      "The core records and applies a delivery before acknowledging it; one-minute application and the five-minute producer alert are " +
      "producer obligations measured by the external tooling, not by the core.",
  },
  {
    id: "3",
    title: "Pilot load profile and observed p95",
    steps: ["load", "queue"],
    note:
      "Measured against the pilot profile while another collection uploads attachments and builds an export. " +
      "Focused queue tests cover the one-unfinished-export rule, waiting-queue saturation, parallel admission and worker recovery.",
  },
  {
    id: "4",
    title: "Restore, exact Corresponding Source and self-host regression",
    steps: ["restore", "source", "self-host"],
    note:
      "The restore rehearsal is opt-in for local runs because it restarts the stack. The source step checks the live offer and can verify " +
      "a release archive. Self-host regression is the existing backend and frontend suites.",
  },
];

const statusOf = name => steps.find(step => step.name === name)?.status ?? "not run";
const required = ["identity", "core", "load", "queue", "source"];
const optional = ["restore", "self-host"];
const missingRequired = required.filter(name => statusOf(name) !== "passed");
const missingOptional = optional.filter(name => statusOf(name) !== "passed");
const ready = failed.length === 0 && (!load || load.passed) && missingRequired.length === 0;
const complete = ready && missingOptional.length === 0;
const overall = !ready
  ? "not passed"
  : complete
    ? "passed"
    : `passed for executed checks; not run: ${missingOptional.join(", ")}`;

const lines = [];
lines.push(`# SaaS readiness run (${profile} profile)`);
lines.push("");
lines.push(`Generated: ${new Date().toISOString()}`);
lines.push("");
lines.push(`Overall: **${overall}**`);
lines.push("");
lines.push("| Check | Result |");
lines.push("| --- | --- |");
for (const step of steps) {
  lines.push(`| ${step.name} | ${step.status} |`);
}
if (load) {
  lines.push("");
  lines.push("## Load profile");
  lines.push("");
  lines.push(
    `Identities ${load.users}, households ${load.households}, items ${load.seededItems}, ` +
      `original attachments ${load.seededAttachmentMiB} MiB, concurrency ${load.concurrency}, elapsed ${load.durationSeconds.toFixed(1)} s.`
  );
  lines.push("");
  lines.push("| Operation | p50 ms | p95 ms | max ms |");
  lines.push("| --- | --- | --- | --- |");
  for (const name of ["list", "search", "save"]) {
    const op = load.operations[name];
    lines.push(`| ${name} | ${op.p50Ms} | ${op.p95Ms} | ${op.maxMs} |`);
  }
  lines.push("");
  lines.push(`Target p95 <= ${load.thresholdMillis} ms: **${load.passed ? "met" : "missed"}**.`);
  lines.push(
    `Background: ${load.background.uploads} uploads (${load.background.uploadErrors} errors), ` +
      `${load.background.exports} exports accepted, ${load.background.exportBusy} collection-busy and ` +
      `${load.background.queueFull} queue-full responses.`
  );
}
lines.push("");
lines.push("## Acceptance criteria");
lines.push("");
for (const criterion of criteria) {
  const results = criterion.steps.map(name => `${name}: ${statusOf(name)}`).join(", ");
  lines.push(`### ${criterion.id}. ${criterion.title}`);
  lines.push("");
  lines.push(`Steps: ${results}`);
  lines.push("");
  lines.push(criterion.note);
  lines.push("");
}

fs.writeFileSync(path.join(runtime, "readiness.md"), lines.join("\n"));
fs.writeFileSync(
  path.join(runtime, "readiness.json"),
  JSON.stringify({ profile, ready, complete, steps, load, criteria }, null, 2) + "\n"
);

if (!ready) {
  console.error("Readiness run did not pass.");
  process.exit(1);
}
