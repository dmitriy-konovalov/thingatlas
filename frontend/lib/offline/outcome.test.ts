import { describe, expect, test, vi } from "vitest";
import {
  COLLECTION_A,
  ORIGINAL_ID,
  THUMBNAIL_ID,
  errorResponse,
  jsonResponse,
  makeSnapshot,
  makeSnapshotWithSecrets,
  truncatedResponse,
} from "../../test/support/offline-fixtures";
import { requiredOfflineFileIds } from "./files";
import { classifySnapshotResponse } from "./outcome";
import { validateSnapshot } from "./snapshot-validation";
import { HttpOfflineSnapshotSource } from "./source";
import type { OfflineSnapshotV1 } from "./types";

describe("snapshot validation", () => {
  test("copies only documented fields and drops unexpected credential fields", () => {
    const secret = "do-not-store-this-token";
    const snapshot = validateSnapshot(makeSnapshotWithSecrets(COLLECTION_A, "snap_secret", secret), COLLECTION_A);

    const serialized = JSON.stringify(snapshot);
    expect(serialized).not.toContain(secret);
    expect(serialized).not.toContain("accessToken");
    expect(serialized).not.toContain("sessionToken");
    expect(serialized).not.toContain("downloadToken");
    expect(serialized).not.toContain("password");
    expect(snapshot.snapshotVersion).toBe("snap_secret");
    expect(snapshot.entities[0]?.name).toBe("Cordless drill");
  });

  test("rejects wrong contract version, collection mismatch and incomplete shapes", () => {
    const valid = makeSnapshot(COLLECTION_A, "snap_1");
    expect(() => validateSnapshot({ ...valid, contractVersion: 2 }, COLLECTION_A)).toThrowError(/contractVersion/);
    expect(() => validateSnapshot(valid, "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb")).toThrowError(/collectionId/);

    const missingEntityName = structuredClone(valid) as unknown as {
      entities: Array<Record<string, unknown>>;
    };
    delete missingEntityName.entities[0]!.name;
    expect(() => validateSnapshot(missingEntityName, COLLECTION_A)).toThrowError(/name/);

    const missingNullableLocation = structuredClone(valid) as unknown as {
      entities: Array<Record<string, unknown>>;
    };
    delete missingNullableLocation.entities[0]!.locationId;
    expect(() => validateSnapshot(missingNullableLocation, COLLECTION_A)).toThrowError(/locationId/);

    const missingNullableUrl = structuredClone(valid) as unknown as {
      entities: Array<{ attachments: Array<Record<string, unknown>> }>;
    };
    delete missingNullableUrl.entities[0]!.attachments[0]!.url;
    expect(() => validateSnapshot(missingNullableUrl, COLLECTION_A)).toThrowError(/url/);

    const duplicateAttachment = structuredClone(valid);
    duplicateAttachment.entities[0]!.attachments.push({
      ...duplicateAttachment.entities[0]!.attachments[0]!,
    });
    expect(() => validateSnapshot(duplicateAttachment, COLLECTION_A)).toThrowError(/duplicate attachment/);
  });

  test("does not accept a signed URL on a blob-backed attachment", () => {
    const valid = makeSnapshot(COLLECTION_A, "snap_1");
    valid.entities[0]!.attachments[0]!.url = "https://storage.example/file?token=secret";
    expect(() => validateSnapshot(valid, COLLECTION_A)).toThrowError(/url must be null/);
  });

  test("validates collection legacyLabelOrigins and defaults old snapshots without it to an empty list", () => {
    const origins = ["https://homebox.example.com", "http://localhost:7745"];
    const current = makeSnapshot(COLLECTION_A, "snap_origins", { legacyLabelOrigins: origins });
    expect(validateSnapshot(current, COLLECTION_A).collection.legacyLabelOrigins).toEqual(origins);

    const older = structuredClone(current) as unknown as {
      collection: Record<string, unknown>;
    };
    delete older.collection.legacyLabelOrigins;
    expect(validateSnapshot(older, COLLECTION_A).collection.legacyLabelOrigins).toEqual([]);

    for (const invalid of ["https://homebox.example.com", [""], [42], null]) {
      const candidate = { ...current, collection: { ...current.collection, legacyLabelOrigins: invalid } };
      expect(() => validateSnapshot(candidate, COLLECTION_A)).toThrowError(/legacyLabelOrigins/);
    }
  });
});

describe("snapshot outcome classification", () => {
  test("classifies a complete 200 response as confirmed success", async () => {
    const snapshot = makeSnapshot(COLLECTION_A, "snap_1");
    const outcome = await classifySnapshotResponse(jsonResponse(snapshot), COLLECTION_A);
    expect(outcome.kind).toBe("confirmed");
    if (outcome.kind === "confirmed") {
      expect(outcome.snapshot.snapshotVersion).toBe("snap_1");
    }
  });

  test("classifies malformed, truncated and mismatched snapshots as unknown", async () => {
    const invalidJson = new Response("{not json", { status: 200 });
    const wrongVersion = jsonResponse({ ...makeSnapshot(COLLECTION_A, "snap_1"), contractVersion: 2 });
    const wrongCollection = jsonResponse(makeSnapshot("bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb", "snap_1"));

    for (const response of [invalidJson, truncatedResponse(), wrongVersion, wrongCollection]) {
      const outcome = await classifySnapshotResponse(response, COLLECTION_A);
      expect(outcome.kind).toBe("unknown");
    }
  });

  test("maps typed refusal codes and non-refusal errors", async () => {
    expect((await classifySnapshotResponse(errorResponse(401, "session_unverified"), COLLECTION_A)).kind).toBe(
      "session_unverified"
    );
    expect(
      (await classifySnapshotResponse(errorResponse(403, "personal_data_consent_required"), COLLECTION_A)).kind
    ).toBe("temporary_refusal");
    expect(
      (await classifySnapshotResponse(errorResponse(403, "personal_data_consent_unavailable"), COLLECTION_A)).kind
    ).toBe("temporary_refusal");
    expect((await classifySnapshotResponse(errorResponse(403, "collection_suspended"), COLLECTION_A)).kind).toBe(
      "temporary_refusal"
    );
    expect((await classifySnapshotResponse(errorResponse(403, "collection_access_lost"), COLLECTION_A)).kind).toBe(
      "final_refusal"
    );
    expect((await classifySnapshotResponse(errorResponse(403, "something_else"), COLLECTION_A)).kind).toBe("unknown");
    expect((await classifySnapshotResponse(errorResponse(422, "invalid_request"), COLLECTION_A)).kind).toBe(
      "invalid_request"
    );
    expect((await classifySnapshotResponse(errorResponse(400, "invalid_request"), COLLECTION_A)).kind).toBe(
      "invalid_request"
    );
    expect((await classifySnapshotResponse(errorResponse(400, "other"), COLLECTION_A)).kind).toBe("unknown");
    const rateLimited = await classifySnapshotResponse(
      errorResponse(429, "rate_limited", { "Retry-After": "30" }),
      COLLECTION_A
    );
    expect(rateLimited).toMatchObject({ kind: "unknown", status: 429, retryAfter: "30" });
    expect((await classifySnapshotResponse(errorResponse(503, "snapshot_unavailable"), COLLECTION_A)).kind).toBe(
      "unknown"
    );
    expect((await classifySnapshotResponse(new Response("", { status: 418 }), COLLECTION_A)).kind).toBe("unknown");
  });
});

describe("HTTP snapshot source", () => {
  test("requests the explicit collection snapshot route with no-store and no bearer token", async () => {
    const fetchMock = vi.fn(async () => jsonResponse(makeSnapshot(COLLECTION_A, "snap_1")));
    const source = new HttpOfflineSnapshotSource({
      fetch: fetchMock as unknown as typeof fetch,
      baseUrl: "https://atlas.example/",
    });
    const controller = new AbortController();
    await source.fetchSnapshot("abc/def", { signal: controller.signal });

    expect(fetchMock).toHaveBeenCalledTimes(1);
    const call = (fetchMock.mock.calls as unknown as Array<[string, RequestInit]>)[0]!;
    expect(call[0]).toBe("https://atlas.example/api/v1/offline/collections/abc%2Fdef/snapshot");
    expect(call[1]).toMatchObject({
      method: "GET",
      credentials: "same-origin",
      cache: "no-store",
      signal: controller.signal,
      headers: { Accept: "application/json" },
    });
    expect(JSON.stringify(call[1].headers)).not.toContain("Authorization");
  });
});

describe("required offline file IDs", () => {
  test("includes all thumbnails and selected originals by type or ID, excluding external links", () => {
    const snapshot: OfflineSnapshotV1 = makeSnapshot(COLLECTION_A, "snap_1");
    const secondAttachmentId = "99999999-9999-4999-8999-999999999999";
    snapshot.entities[0]!.attachments.push({
      id: secondAttachmentId,
      kind: "original",
      type: "manual",
      primary: false,
      title: "manual.pdf",
      mimeType: "application/pdf",
      sizeBytes: 1000,
      externalLink: false,
      url: null,
    });
    snapshot.entities[0]!.attachments.push({
      id: "12121212-1212-4121-8121-121212121212",
      kind: "original",
      type: "photo",
      primary: false,
      title: "link",
      mimeType: "link/url",
      sizeBytes: 0,
      externalLink: true,
      url: "https://example.com/item",
    });

    expect(requiredOfflineFileIds(snapshot, { originalTypes: [], originalIds: [] })).toEqual([THUMBNAIL_ID]);
    expect(requiredOfflineFileIds(snapshot, { originalTypes: ["manual"], originalIds: [ORIGINAL_ID] }).sort()).toEqual(
      [ORIGINAL_ID, THUMBNAIL_ID, secondAttachmentId].sort()
    );
    expect(requiredOfflineFileIds(snapshot, { originalTypes: ["photo"], originalIds: [] }).sort()).toEqual(
      [ORIGINAL_ID, THUMBNAIL_ID].sort()
    );
  });
});
