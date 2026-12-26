import { describe, expect, test, vi } from "vitest";
import { classifyCommandResponse, computeRetryDelayMs, parseRetryAfterMs } from "./command-outcome";
import { HttpOfflineCommandSource, offlineAttachmentCommandRoute, offlineCommandRoute } from "./source";
import { canonicalJsonString, type OfflineCommandEnvelope } from "./write-queue";
import { loadOfflineWriteExamples } from "../../test/support/offline-write-fixtures";

const examples = loadOfflineWriteExamples();
const COLLECTION_ID = examples.ids.collectionId!;

function envelopeFrom(name: string): OfflineCommandEnvelope {
  const fixture = examples.commands[name] as Record<string, unknown>;
  const command = (fixture.command ?? fixture) as unknown;
  return structuredClone(command) as OfflineCommandEnvelope;
}

function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

describe("offline command HTTP transport", () => {
  test("posts the canonical command envelope to the explicit collection route without caching", async () => {
    const calls: Array<{ url: string; init: RequestInit | undefined }> = [];
    const fetchStub = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init });
      return jsonResponse(examples.results.entityUpdateNameApplied);
    });
    const source = new HttpOfflineCommandSource({
      fetch: fetchStub as unknown as typeof fetch,
      baseUrl: "https://atlas.example",
    });
    const envelope = envelopeFrom("entityUpdateName");
    const response = await source.sendCommand(COLLECTION_ID, envelope);
    expect(response.status).toBe(200);
    expect(calls).toHaveLength(1);
    expect(calls[0]!.url).toBe(offlineCommandRoute({ baseUrl: "https://atlas.example" }, COLLECTION_ID));
    expect(calls[0]!.url).toBe(`https://atlas.example/api/v1/offline/collections/${COLLECTION_ID}/commands`);
    const init = calls[0]!.init!;
    expect(init.method).toBe("POST");
    expect(init.credentials).toBe("same-origin");
    expect(init.cache).toBe("no-store");
    expect(init.headers).toMatchObject({
      Accept: "application/json",
      "Content-Type": "application/json",
    });
    expect(init.body).toBe(canonicalJsonString(envelope));
  });

  test("posts attachment.createFile as multipart command plus exact file bytes", async () => {
    const calls: Array<{ url: string; init: RequestInit | undefined }> = [];
    const fetchStub = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init });
      return jsonResponse(examples.results.attachmentCreateFileApplied);
    });
    const source = new HttpOfflineCommandSource({
      fetch: fetchStub as unknown as typeof fetch,
      baseUrl: "https://atlas.example",
    });
    const envelope = envelopeFrom("attachmentCreateFile");
    const fileFixture = examples.fileFixtures["offline-note.txt"]!;
    const bytes = Uint8Array.from(Buffer.from(fileFixture.contentBase64, "base64"));
    const file = new Blob([bytes], { type: fileFixture.mimeType });
    const response = await source.sendAttachmentCommand(COLLECTION_ID, envelope, file);
    expect(response.status).toBe(200);
    expect(calls[0]!.url).toBe(offlineAttachmentCommandRoute({ baseUrl: "https://atlas.example" }, COLLECTION_ID));
    const init = calls[0]!.init!;
    expect(init.method).toBe("POST");
    expect(init.credentials).toBe("same-origin");
    expect(init.cache).toBe("no-store");
    expect(init.headers).not.toHaveProperty("Content-Type");
    expect(init.body).toBeInstanceOf(FormData);
    const form = init.body as FormData;
    const commandPart = form.get("command");
    expect(commandPart).toBeInstanceOf(Blob);
    expect(await (commandPart as Blob).text()).toBe(canonicalJsonString(envelope));
    const filePart = form.get("file");
    expect(filePart).toBeInstanceOf(Blob);
    const uploaded = new Uint8Array(await (filePart as Blob).arrayBuffer());
    expect(uploaded).toEqual(bytes);
  });

  test("copies a restored File into an in-memory Blob before multipart upload", async () => {
    const calls: Array<{ url: string; init: RequestInit | undefined }> = [];
    const fetchStub = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      calls.push({ url: String(input), init });
      return jsonResponse(examples.results.attachmentCreateFileApplied);
    });
    const source = new HttpOfflineCommandSource({
      fetch: fetchStub as unknown as typeof fetch,
      baseUrl: "https://atlas.example",
    });
    const envelope = envelopeFrom("attachmentCreateFile");
    const fileFixture = examples.fileFixtures["offline-note.txt"]!;
    const bytes = Uint8Array.from(Buffer.from(fileFixture.contentBase64, "base64"));
    const file = new File([bytes], "offline-note.txt", { type: fileFixture.mimeType });
    const arrayBuffer = vi.spyOn(file, "arrayBuffer");
    await source.sendAttachmentCommand(COLLECTION_ID, envelope, file);
    expect(arrayBuffer).toHaveBeenCalledTimes(1);
    const form = calls[0]!.init!.body as FormData;
    const filePart = form.get("file") as Blob;
    expect(filePart).toBeInstanceOf(Blob);
    expect(filePart).not.toBe(file);
    expect(filePart.type).toBe(fileFixture.mimeType);
    expect(new Uint8Array(await filePart.arrayBuffer())).toEqual(bytes);
  });
});

describe("offline command response classification", () => {
  test("accepts applied, unchanged, conflict and unknown result envelopes from the shared fixture", async () => {
    const applied = examples.results.entityUpdateNameApplied!;
    const appliedOutcome = await classifyCommandResponse(jsonResponse(applied), applied.commandId);
    expect(appliedOutcome).toEqual({ kind: "result", result: applied });

    const conflict = examples.results.entityUpdateNameConflict!;
    const conflictOutcome = await classifyCommandResponse(jsonResponse(conflict, 409), conflict.commandId);
    expect(conflictOutcome).toEqual({ kind: "result", result: conflict });

    const unknown = examples.results.outcomeUnknownEpochClosed!;
    const unknownOutcome = await classifyCommandResponse(jsonResponse(unknown, 409), unknown.commandId);
    expect(unknownOutcome).toEqual({ kind: "result", result: unknown });

    const membership = examples.results.membershipChanged!;
    const membershipOutcome = await classifyCommandResponse(jsonResponse(membership, 409), membership.commandId);
    expect(membershipOutcome).toEqual({ kind: "result", result: membership });
  });

  test("classifies session, temporary, final, paused, throttled and temporary server failures", async () => {
    const commandId = examples.ids.commandUpdateName!;
    expect(await classifyCommandResponse(jsonResponse(examples.httpErrors.sessionUnverified, 401), commandId)).toEqual({
      kind: "session_unverified",
    });

    expect(
      await classifyCommandResponse(jsonResponse(examples.httpErrors.collectionSuspended, 403), commandId)
    ).toEqual({ kind: "temporary_refusal", code: "collection_suspended" });
    expect(
      await classifyCommandResponse(jsonResponse(examples.httpErrors.personalDataConsentRequired, 403), commandId)
    ).toEqual({ kind: "temporary_refusal", code: "personal_data_consent_required" });
    expect(
      await classifyCommandResponse(jsonResponse(examples.httpErrors.collectionAccessLost, 403), commandId)
    ).toEqual({ kind: "final_refusal", code: "collection_access_lost" });

    expect(await classifyCommandResponse(jsonResponse(examples.httpErrors.writePaused, 503), commandId)).toEqual({
      kind: "retryable",
      error: expect.objectContaining({ code: "write_paused", status: 503 }),
    });

    expect(
      await classifyCommandResponse(jsonResponse({ code: "rate_limited" }, 429, { "Retry-After": "7" }), commandId)
    ).toEqual({
      kind: "retryable",
      error: expect.objectContaining({ code: "rate_limited", status: 429, retryAfter: "7" }),
    });

    expect(await classifyCommandResponse(jsonResponse({ error: "boom" }, 502), commandId)).toEqual({
      kind: "retryable",
      error: expect.objectContaining({ code: "server_unavailable", status: 502 }),
    });
  });

  test("an unreadable 403 body stays retryable instead of becoming a final refusal", async () => {
    const commandId = examples.ids.commandUpdateName!;
    const broken = new Response(
      new ReadableStream<Uint8Array>({
        start(controller) {
          controller.error(new Error("connection lost"));
        },
      }),
      { status: 403, headers: { "Content-Type": "application/json" } }
    );
    const outcome = await classifyCommandResponse(broken, commandId);
    expect(outcome).toEqual({
      kind: "retryable",
      error: expect.objectContaining({ code: "unlisted_forbidden_outcome", status: 403 }),
    });
  });

  test("rejects invalid request codes and retries truncated or malformed successful responses", async () => {
    const commandId = examples.ids.commandUpdateName!;
    expect(await classifyCommandResponse(jsonResponse(examples.httpErrors.invalidRequest, 422), commandId)).toEqual({
      kind: "result",
      result: expect.objectContaining({
        commandId,
        status: "rejected",
        code: "invalid_request",
      }),
    });

    const truncated = new Response('{"contractVersion":1', {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
    expect(await classifyCommandResponse(truncated, commandId)).toEqual({
      kind: "retryable",
      error: expect.objectContaining({ code: "malformed_response", status: 200 }),
    });

    const wrongCommand = structuredClone(examples.results.entityUpdateNameApplied);
    expect(await classifyCommandResponse(jsonResponse(wrongCommand), "another-command")).toEqual({
      kind: "retryable",
      error: expect.objectContaining({ code: "malformed_response", status: 200 }),
    });
  });
});

describe("offline retry delay", () => {
  test("parses Retry-After seconds and HTTP dates and prefers them over exponential backoff", () => {
    const now = Date.parse("2026-12-21T12:00:00Z");
    expect(parseRetryAfterMs("5", now)).toBe(5_000);
    expect(parseRetryAfterMs("Mon, 21 Dec 2026 12:00:09 GMT", now)).toBe(9_000);
    expect(parseRetryAfterMs("invalid", now)).toBeNull();
    expect(parseRetryAfterMs(null, now)).toBeNull();
    expect(computeRetryDelayMs({ retryAfter: "4" }, 3, { baseDelayMs: 1000, maxDelayMs: 30_000 }, now)).toBe(4_000);
    expect(computeRetryDelayMs({ retryAfter: null }, 1, { baseDelayMs: 1000, maxDelayMs: 30_000 }, now)).toBe(1_000);
    expect(computeRetryDelayMs({ retryAfter: null }, 2, { baseDelayMs: 1000, maxDelayMs: 30_000 }, now)).toBe(2_000);
    expect(computeRetryDelayMs({ retryAfter: null }, 10, { baseDelayMs: 1000, maxDelayMs: 5_000 }, now)).toBe(5_000);
  });
});
