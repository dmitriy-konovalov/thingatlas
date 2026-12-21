import { describe, expect, test, vi } from "vitest";
import {
  COLLECTION_A,
  ORIGINAL_ID,
  THUMBNAIL_ID,
  errorResponse,
  makeSnapshot,
} from "../../test/support/offline-fixtures";
import {
  classifyFileResponse,
  listOfflineAttachmentTypes,
  requiredOfflineFileIds,
  requiredOfflineFiles,
} from "./files";
import { HttpOfflineFileSource } from "./source";
import { validateSnapshot } from "./snapshot-validation";
import type { OfflineSnapshotAttachment } from "./types";

function fileResponse(body: BodyInit, headers: Record<string, string> = {}): Response {
  return new Response(body, {
    status: 200,
    headers: { "Content-Type": "image/jpeg", ...headers },
  });
}

function interruptedFileResponse(): Response {
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(new Uint8Array([1, 2, 3, 4]));
      controller.error(new Error("connection lost"));
    },
  });
  return new Response(stream, {
    status: 200,
    headers: { "Content-Type": "image/jpeg" },
  });
}

function attachment(overrides: Partial<OfflineSnapshotAttachment> = {}): OfflineSnapshotAttachment {
  return {
    id: THUMBNAIL_ID,
    kind: "thumbnail",
    parentAttachmentId: ORIGINAL_ID,
    type: "photo",
    primary: false,
    title: "",
    mimeType: "image/jpeg",
    sizeBytes: 4,
    externalLink: false,
    url: null,
    ...overrides,
  };
}

describe("offline file transport", () => {
  test("downloads exact bytes with progress and validates MIME type", async () => {
    const progress: number[] = [];
    const outcome = await classifyFileResponse(fileResponse("abcdef"), attachment(), {
      onProgress: bytes => progress.push(bytes),
    });
    expect(outcome.kind).toBe("completed");
    if (outcome.kind === "completed") {
      expect(outcome.sizeBytes).toBe(6);
      expect(outcome.mimeType).toBe("image/jpeg");
      expect(await outcome.blob.text()).toBe("abcdef");
    }
    expect(progress).toEqual([6]);
  });

  test("rejects a success response with a non-matching content type", async () => {
    const outcome = await classifyFileResponse(
      fileResponse("abcdef", { "Content-Type": "text/html; charset=utf-8" }),
      attachment()
    );
    expect(outcome).toEqual({ kind: "unknown", reason: "unexpected_content_type", status: 200 });
  });

  test("rejects truncated and interrupted responses without returning bytes", async () => {
    const truncated = await classifyFileResponse(fileResponse("abc", { "Content-Length": "6" }), attachment());
    expect(truncated).toEqual({ kind: "unknown", reason: "truncated_download", status: 200 });
    const interrupted = await classifyFileResponse(interruptedFileResponse(), attachment());
    expect(interrupted).toEqual({ kind: "unknown", reason: "interrupted_download", status: 200 });
  });

  test("does not fetch or accept external link metadata as file bytes", async () => {
    const external = attachment({ externalLink: true, url: "https://example.com/file.jpg", mimeType: "link/url" });
    expect(await classifyFileResponse(fileResponse("link body", { "Content-Type": "link/url" }), external)).toEqual({
      kind: "file_unavailable",
    });
  });

  test("maps typed file refusals and unavailable outcomes", async () => {
    expect(await classifyFileResponse(errorResponse(401, "session_unverified"), attachment())).toEqual({
      kind: "session_unverified",
    });
    expect(await classifyFileResponse(errorResponse(403, "personal_data_consent_required"), attachment())).toEqual({
      kind: "temporary_refusal",
      code: "personal_data_consent_required",
    });
    expect(await classifyFileResponse(errorResponse(403, "collection_access_lost"), attachment())).toEqual({
      kind: "final_refusal",
      code: "collection_access_lost",
    });
    expect(await classifyFileResponse(errorResponse(404, "file_unavailable"), attachment())).toEqual({
      kind: "file_unavailable",
    });
    expect(await classifyFileResponse(errorResponse(404, "invalid_request"), attachment())).toEqual({
      kind: "unknown",
      reason: "unlisted_not_found",
      status: 404,
    });
    expect(await classifyFileResponse(errorResponse(422, "invalid_request"), attachment())).toEqual({
      kind: "invalid_request",
    });
    expect(await classifyFileResponse(errorResponse(503, "snapshot_unavailable"), attachment())).toEqual({
      kind: "unknown",
      reason: "server_unavailable",
      status: 503,
    });
  });

  test("HTTP file source requests the explicit collection/file route with no-store", async () => {
    const fetchMock = vi.fn(async () => fileResponse("bytes"));
    const source = new HttpOfflineFileSource({
      fetch: fetchMock as unknown as typeof fetch,
      baseUrl: "https://atlas.example/",
    });
    const controller = new AbortController();
    await source.fetchFile("abc/def", "file/id", { signal: controller.signal });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const call = (fetchMock.mock.calls as unknown as Array<[string, RequestInit]>)[0]!;
    expect(call[0]).toBe("https://atlas.example/api/v1/offline/collections/abc%2Fdef/files/file%2Fid");
    expect(call[1]).toMatchObject({
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
      signal: controller.signal,
    });
    expect(JSON.stringify(call[1].headers)).not.toContain("Authorization");
  });
});

describe("offline attachment selection helpers", () => {
  function snapshotWithTypes() {
    const snapshot = validateSnapshot(makeSnapshot(COLLECTION_A, "snap_1"), COLLECTION_A);
    snapshot.entities[0]!.attachments.push(
      {
        id: "99999999-9999-4999-8999-999999999999",
        kind: "original",
        parentAttachmentId: undefined as never,
        type: "manual",
        primary: false,
        title: "manual.pdf",
        mimeType: "application/pdf",
        sizeBytes: 1000,
        externalLink: false,
        url: null,
      },
      {
        id: "12121212-1212-4121-8121-121212121212",
        kind: "original",
        type: "photo",
        primary: false,
        title: "link",
        mimeType: "link/url",
        sizeBytes: 0,
        externalLink: true,
        url: "https://example.com/item",
      }
    );
    return snapshot;
  }

  test("lists only blob-backed originals by type with selection state", () => {
    const snapshot = snapshotWithTypes();
    const types = listOfflineAttachmentTypes(snapshot, { originalTypes: ["manual"], originalIds: [] });
    expect(types).toEqual([
      { type: "manual", count: 1, sizeBytes: 1000, selected: true },
      { type: "photo", count: 1, sizeBytes: 123456, selected: false },
    ]);
    const required = requiredOfflineFiles(snapshot, { originalTypes: ["manual"], originalIds: [] });
    expect(required.map(file => file.id)).toEqual([THUMBNAIL_ID, "99999999-9999-4999-8999-999999999999"]);
    expect(requiredOfflineFileIds(snapshot, { originalTypes: [], originalIds: [] })).toEqual([THUMBNAIL_ID]);
  });
});
