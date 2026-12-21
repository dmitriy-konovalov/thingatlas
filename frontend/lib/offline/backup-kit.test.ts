import { describe, expect, test, vi } from "vitest";
import {
  COLLECTION_A,
  ORIGINAL_ID,
  THUMBNAIL_ID,
  errorResponse,
  makeSnapshot,
  truncatedResponse,
} from "../../test/support/offline-fixtures";
import { TestOfflineSnapshotSource } from "../../test/support/offline-test-source";
import {
  downloadBackupKitCsv,
  downloadBackupKitZip,
  filenameFromContentDisposition,
  loadBackupKitOriginals,
} from "./backup-kit";

function blobResponse(body: string | BlobPart, headers: Record<string, string>, status = 200): Response {
  return new Response(body as BodyInit, { status, headers });
}

function interruptedBlobResponse(): Response {
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(new TextEncoder().encode("partial,csv\n"));
      controller.error(new Error("connection lost"));
    },
  });
  return new Response(stream, {
    status: 200,
    headers: { "Content-Type": "text/csv; charset=utf-8" },
  });
}

describe("backup kit transport", () => {
  test("parses plain and encoded Content-Disposition filenames", () => {
    expect(filenameFromContentDisposition('attachment; filename="kit.csv"')).toBe("kit.csv");
    expect(filenameFromContentDisposition("attachment; filename=kit.zip")).toBe("kit.zip");
    expect(filenameFromContentDisposition("attachment; filename*=UTF-8''%D1%84%D0%B0%D0%B9%D0%BB.csv")).toBe(
      "файл.csv"
    );
    expect(filenameFromContentDisposition(null)).toBeNull();
  });

  test("downloads CSV only on call, from the explicit collection offline route", async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
      blobResponse("HB.name\nДрель\n", {
        "Content-Type": "text/csv; charset=utf-8",
        "Content-Disposition": 'attachment; filename="kit.csv"',
      })
    );
    const save = vi.fn();

    const result = await downloadBackupKitCsv(COLLECTION_A, {
      fetch: fetchMock,
      save,
    });

    expect(result).toEqual({
      kind: "completed",
      filename: "kit.csv",
      byteSize: 19,
    });
    expect(fetchMock).toHaveBeenCalledTimes(1);
    const [url, init] = fetchMock.mock.calls[0]!;
    expect(url).toBe(`/api/v1/offline/collections/${COLLECTION_A}/backup-kit.csv`);
    expect(init).toMatchObject({
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
    });
    expect(save).toHaveBeenCalledTimes(1);
    expect(await (save.mock.calls[0]![0] as Blob).text()).toBe("HB.name\nДрель\n");
    expect(save.mock.calls[0]![1]).toBe("kit.csv");
  });

  test("does not report a truncated CSV as complete", async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(interruptedBlobResponse());
    const save = vi.fn();

    const result = await downloadBackupKitCsv(COLLECTION_A, {
      fetch: fetchMock,
      save,
    });

    expect(result).toEqual({
      kind: "unknown",
      reason: "interrupted_download",
      status: 200,
    });
    expect(save).not.toHaveBeenCalled();
  });

  test("rejects a success response without the expected content type", async () => {
    const save = vi.fn();
    const result = await downloadBackupKitCsv(COLLECTION_A, {
      fetch: vi.fn<typeof fetch>().mockResolvedValue(new Response("not declared", { status: 200 })),
      save,
    });

    expect(result).toEqual({ kind: "unknown", reason: "unexpected_content_type", status: 200 });
    expect(save).not.toHaveBeenCalled();
  });

  test("waits for the save step and reports a save failure as incomplete", async () => {
    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
      blobResponse("HB.name\nДрель\n", {
        "Content-Type": "text/csv; charset=utf-8",
        "Content-Disposition": 'attachment; filename="kit.csv"',
      })
    );
    let releaseSave!: () => void;
    const save = vi.fn(
      () =>
        new Promise<void>(resolve => {
          releaseSave = resolve;
        })
    );
    let settled = false;
    const pending = downloadBackupKitCsv(COLLECTION_A, { fetch: fetchMock, save }).then(result => {
      settled = true;
      return result;
    });
    await vi.waitFor(() => expect(save).toHaveBeenCalledTimes(1));
    expect(settled).toBe(false);
    releaseSave();
    expect(await pending).toMatchObject({ kind: "completed", filename: "kit.csv" });

    const failing = await downloadBackupKitCsv(COLLECTION_A, {
      fetch: vi.fn<typeof fetch>().mockResolvedValue(
        blobResponse("HB.name\nДрель\n", {
          "Content-Type": "text/csv; charset=utf-8",
          "Content-Disposition": 'attachment; filename="kit.csv"',
        })
      ),
      save: vi.fn(() => {
        throw new Error("download blocked");
      }),
    });
    expect(failing).toEqual({ kind: "unknown", reason: "save_failed", status: 200 });
  });

  test("maps CSV refusals and failures without saving a file", async () => {
    const cases: Array<[Response, unknown]> = [
      [errorResponse(401, "session_unverified"), { kind: "session_unverified" }],
      [
        errorResponse(403, "personal_data_consent_required"),
        { kind: "temporary_refusal", code: "personal_data_consent_required" },
      ],
      [errorResponse(403, "collection_suspended"), { kind: "temporary_refusal", code: "collection_suspended" }],
      [errorResponse(403, "collection_access_lost"), { kind: "final_refusal", code: "collection_access_lost" }],
      [errorResponse(422, "invalid_request"), { kind: "invalid_request" }],
      [errorResponse(503, "snapshot_unavailable"), { kind: "unknown", reason: "server_unavailable", status: 503 }],
    ];

    for (const [response, expected] of cases) {
      const save = vi.fn();
      const result = await downloadBackupKitCsv(COLLECTION_A, {
        fetch: vi.fn<typeof fetch>().mockResolvedValue(response),
        save,
      });
      expect(result).toEqual(expected);
      expect(save).not.toHaveBeenCalled();
    }
  });

  test("ZIP requires an explicit selection and posts only those IDs", async () => {
    const emptyFetch = vi.fn<typeof fetch>();
    expect(await downloadBackupKitZip(COLLECTION_A, [], { fetch: emptyFetch })).toEqual({
      kind: "invalid_request",
    });
    expect(emptyFetch).not.toHaveBeenCalled();

    const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(
      blobResponse(new Uint8Array([0x50, 0x4b, 0x03, 0x04]), {
        "Content-Type": "application/zip",
        "Content-Disposition": 'attachment; filename="kit.zip"',
      })
    );
    const save = vi.fn();
    const result = await downloadBackupKitZip(COLLECTION_A, [ORIGINAL_ID], {
      fetch: fetchMock,
      save,
    });

    expect(result).toEqual({
      kind: "completed",
      filename: "kit.zip",
      byteSize: 4,
    });
    const [url, init] = fetchMock.mock.calls[0]!;
    expect(url).toBe(`/api/v1/offline/collections/${COLLECTION_A}/backup-kit.zip`);
    expect(init).toMatchObject({
      method: "POST",
      credentials: "same-origin",
      cache: "no-store",
      body: JSON.stringify({ attachmentIds: [ORIGINAL_ID] }),
    });
    expect(save.mock.calls[0]![1]).toBe("kit.zip");
  });

  test("maps ZIP file-unavailable and network failure without saving", async () => {
    const save = vi.fn();
    const unavailable = await downloadBackupKitZip(COLLECTION_A, [ORIGINAL_ID], {
      fetch: vi.fn<typeof fetch>().mockResolvedValue(errorResponse(404, "file_unavailable")),
      save,
    });
    expect(unavailable).toEqual({ kind: "file_unavailable" });

    const offline = await downloadBackupKitZip(COLLECTION_A, [ORIGINAL_ID], {
      fetch: vi.fn<typeof fetch>().mockRejectedValue(new TypeError("Failed to fetch")),
      save,
    });
    expect(offline).toEqual({ kind: "unknown", reason: "network_error" });
    expect(save).not.toHaveBeenCalled();
  });

  test("loads only blob-backed originals from the collection snapshot", async () => {
    const snapshot = makeSnapshot(COLLECTION_A, "snap_1", {
      entityName: "Дрель",
    });
    const entity = snapshot.entities[0]!;
    const secondId = "99999999-9999-4999-8999-999999999999";
    entity.attachments.push({
      id: secondId,
      kind: "original",
      type: "manual",
      primary: false,
      title: "инструкция.pdf",
      mimeType: "application/pdf",
      sizeBytes: 4096,
      externalLink: false,
      url: null,
    });
    entity.attachments.push({
      id: "12121212-1212-4121-8121-121212121212",
      kind: "original",
      type: "attachment",
      primary: false,
      title: "Ссылка",
      mimeType: "link/url",
      sizeBytes: 0,
      externalLink: true,
      url: "https://example.com/file",
    });
    const source = new TestOfflineSnapshotSource().enqueue(new Response(JSON.stringify(snapshot), { status: 200 }));

    const result = await loadBackupKitOriginals(COLLECTION_A, { source });

    expect(source.calls).toHaveLength(1);
    expect(source.calls[0]!.collectionId).toBe(COLLECTION_A);
    expect(result).toEqual({
      kind: "ready",
      originals: [
        {
          attachmentId: ORIGINAL_ID,
          entityId: entity.id,
          entityName: "Дрель",
          title: "drill.jpg",
          type: "photo",
          mimeType: "image/jpeg",
          sizeBytes: 123456,
        },
        {
          attachmentId: secondId,
          entityId: entity.id,
          entityName: "Дрель",
          title: "инструкция.pdf",
          type: "manual",
          mimeType: "application/pdf",
          sizeBytes: 4096,
        },
      ],
    });
    expect(result.kind === "ready" && result.originals.map(o => o.attachmentId)).not.toContain(THUMBNAIL_ID);
  });

  test("classifies snapshot failures before listing originals", async () => {
    const cases: Array<[Response | Error, unknown]> = [
      [errorResponse(401, "session_unverified"), { kind: "session_unverified" }],
      [errorResponse(403, "collection_suspended"), { kind: "temporary_refusal", code: "collection_suspended" }],
      [errorResponse(403, "collection_access_lost"), { kind: "final_refusal", code: "collection_access_lost" }],
      [truncatedResponse(), { kind: "unknown", reason: "invalid_snapshot_body", status: 200 }],
      [new TypeError("Failed to fetch"), { kind: "unknown", reason: "network_error" }],
    ];

    for (const [responder, expected] of cases) {
      const source = new TestOfflineSnapshotSource();
      if (responder instanceof Error) {
        source.enqueueNetworkError(responder);
      } else {
        source.enqueue(responder);
      }
      const result = await loadBackupKitOriginals(COLLECTION_A, { source });
      expect(result).toEqual(expected);
    }
  });
});
