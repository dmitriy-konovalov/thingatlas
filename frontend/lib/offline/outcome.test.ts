import { readFileSync } from "node:fs";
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
import { isWritePreparedSnapshot, type OfflineSnapshotV1 } from "./types";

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

  test("validates collection labelSettings and defaults old snapshots without it", () => {
    const settings = { showDescription: true, showTags: true, showLocation: false };
    const current = makeSnapshot(COLLECTION_A, "snap_labels", { labelSettings: settings });
    expect(validateSnapshot(current, COLLECTION_A).collection.labelSettings).toEqual(settings);

    const older = structuredClone(current) as unknown as {
      collection: Record<string, unknown>;
    };
    delete older.collection.labelSettings;
    expect(validateSnapshot(older, COLLECTION_A).collection.labelSettings).toEqual({
      showDescription: false,
      showTags: false,
      showLocation: true,
    });

    const partial = structuredClone(current) as unknown as {
      collection: { labelSettings: Record<string, unknown> };
    };
    partial.collection.labelSettings = { showTags: true };
    expect(validateSnapshot(partial, COLLECTION_A).collection.labelSettings).toEqual({
      showDescription: false,
      showTags: true,
      showLocation: true,
    });

    for (const invalid of [null, "default", { showDescription: "yes" }, { showTags: 1 }, { showLocation: null }]) {
      const candidate = { ...current, collection: { ...current.collection, labelSettings: invalid } };
      expect(() => validateSnapshot(candidate, COLLECTION_A)).toThrowError(/labelSettings/);
    }
  });

  test("validates snapshot history and window while dropping unknown fields", () => {
    const base = makeSnapshot(COLLECTION_A, "snap_history");
    const entityId = base.entities[0]!.id;
    const event = {
      entityId,
      id: "event-1",
      revisionId: "revision-1",
      occurredAt: "2026-12-21T11:00:00Z",
      kind: "updated",
      source: "web",
      actor: { id: "user-1", name: "Alice", kind: "user", secret: "actor-secret" },
      payload: { changes: [{ key: "name", old: "Chair", new: "Armchair" }] },
      secret: "event-secret",
    };
    const window = { months: 12, maxPerEntity: 100, maxTotal: 20000, truncated: true, secret: "window-secret" };
    const snapshot = validateSnapshot(
      { ...base, history: [event], historyWindow: window, secret: "snapshot-secret" },
      COLLECTION_A
    );

    expect(snapshot.contractVersion).toBe(1);
    expect(snapshot.history).toEqual([
      {
        entityId,
        id: "event-1",
        revisionId: "revision-1",
        occurredAt: "2026-12-21T11:00:00Z",
        kind: "updated",
        source: "web",
        actor: { id: "user-1", name: "Alice", kind: "user" },
        payload: { changes: [{ key: "name", old: "Chair", new: "Armchair" }] },
      },
    ]);
    expect(snapshot.historyWindow).toEqual({
      months: 12,
      maxPerEntity: 100,
      maxTotal: 20000,
      truncated: true,
    });
    const serialized = JSON.stringify(snapshot);
    expect(serialized).not.toContain("event-secret");
    expect(serialized).not.toContain("actor-secret");
    expect(serialized).not.toContain("window-secret");
    expect(serialized).not.toContain("snapshot-secret");
  });

  test("defaults missing snapshot history to an empty list and default window", () => {
    const older = validateSnapshot(makeSnapshot(COLLECTION_A, "snap_old"), COLLECTION_A);
    expect(older.history).toEqual([]);
    expect(older.historyWindow).toEqual({
      months: 12,
      maxPerEntity: 100,
      maxTotal: 20000,
      truncated: false,
    });
    expect(Object.hasOwn(older, "historyAvailable")).toBe(false);

    const empty = validateSnapshot({ ...makeSnapshot(COLLECTION_A, "snap_empty"), history: [] }, COLLECTION_A);
    expect(empty.history).toEqual([]);
    expect(empty.historyWindow?.truncated).toBe(false);
  });

  test("drops unknown fields inside history payload variants", () => {
    const base = makeSnapshot(COLLECTION_A, "snap_history");
    const entityId = base.entities[0]!.id;
    const snapshot = validateSnapshot(
      {
        ...base,
        history: [
          {
            entityId,
            id: "event-move",
            revisionId: "revision-move",
            occurredAt: "2026-12-21T11:00:00Z",
            kind: "moved",
            source: "web",
            actor: { name: "Alice", kind: "user", secret: "actor-secret" },
            payload: {
              from: {
                location: null,
                parent: null,
                secret: "from-secret",
              },
              to: {
                location: { id: "loc-1", name: "Attic", secret: "ref-secret" },
                parent: { id: "loc-1", name: "Attic" },
              },
              implicit: true,
              secret: "payload-secret",
            },
            secret: "event-secret",
          },
          {
            entityId,
            id: "event-update",
            revisionId: "revision-update",
            occurredAt: "2026-12-21T10:00:00Z",
            kind: "updated",
            source: "api",
            actor: { name: "Alice", kind: "user" },
            payload: {
              changes: [
                {
                  key: "name",
                  label: "Name",
                  old: "Old",
                  new: "New",
                  secret: "change-secret",
                },
              ],
              secret: "payload-secret",
            },
          },
          {
            entityId,
            id: "event-created",
            revisionId: "revision-created",
            occurredAt: "2026-12-21T09:00:00Z",
            kind: "created",
            source: "system",
            actor: { name: "System", kind: "system" },
            payload: {
              location: { id: "loc-1", name: "Attic", secret: "ref-secret" },
              secret: "payload-secret",
            },
          },
        ],
      },
      COLLECTION_A
    );
    expect(snapshot.history).toEqual([
      {
        entityId,
        id: "event-move",
        revisionId: "revision-move",
        occurredAt: "2026-12-21T11:00:00Z",
        kind: "moved",
        source: "web",
        actor: { name: "Alice", kind: "user" },
        payload: {
          from: { location: null, parent: null },
          to: {
            location: { id: "loc-1", name: "Attic" },
            parent: { id: "loc-1", name: "Attic" },
          },
          implicit: true,
        },
      },
      {
        entityId,
        id: "event-update",
        revisionId: "revision-update",
        occurredAt: "2026-12-21T10:00:00Z",
        kind: "updated",
        source: "api",
        actor: { name: "Alice", kind: "user" },
        payload: { changes: [{ key: "name", label: "Name", old: "Old", new: "New" }] },
      },
      {
        entityId,
        id: "event-created",
        revisionId: "revision-created",
        occurredAt: "2026-12-21T09:00:00Z",
        kind: "created",
        source: "system",
        actor: { name: "System", kind: "system" },
        payload: { location: { id: "loc-1", name: "Attic" } },
      },
    ]);
    expect(JSON.stringify(snapshot)).not.toContain("secret");
  });

  test("rejects malformed snapshot history and window fields", () => {
    const base = makeSnapshot(COLLECTION_A, "snap_history");
    const entityId = base.entities[0]!.id;
    const validEvent = {
      entityId,
      id: "event-1",
      revisionId: "revision-1",
      occurredAt: "2026-12-21T11:00:00Z",
      kind: "updated",
      source: "web",
      actor: { id: "user-1", name: "Alice", kind: "user" },
      payload: { changes: [{ key: "name", old: "Old", new: "New" }] },
    };
    const cases: Array<[Record<string, unknown>, RegExp]> = [
      [{ history: "not-array" }, /history/],
      [{ history: [{ ...validEvent, kind: "unknown" }] }, /kind/],
      [{ history: [{ ...validEvent, source: "unknown" }] }, /source/],
      [{ history: [{ ...validEvent, occurredAt: "2026-12-21 11:00:00" }] }, /occurredAt/],
      [{ history: [{ ...validEvent, actor: { name: "Alice", kind: "robot" } }] }, /actor\.kind/],
      [{ history: [{ ...validEvent, payload: "not-object" }] }, /payload/],
      [{ history: [{ ...validEvent, payload: { changes: [] } }] }, /changes/],
      [{ history: [{ ...validEvent, payload: {} }] }, /changes/],
      [
        {
          history: [{ ...validEvent, kind: "moved", payload: { from: { location: null, parent: null } } }],
        },
        /payload\.to/,
      ],
      [
        {
          history: [{ ...validEvent, kind: "moved", payload: { to: { location: null, parent: null } } }],
        },
        /payload\.from/,
      ],
      [
        {
          history: [
            {
              ...validEvent,
              kind: "moved",
              payload: { from: { location: null }, to: { location: null, parent: null } },
            },
          ],
        },
        /payload\.from\.parent/,
      ],
      [{ history: [validEvent, { ...validEvent }] }, /duplicate history event id/],
      [{ historyWindow: null }, /historyWindow/],
      [{ historyWindow: { months: 0 } }, /historyWindow\.months/],
      [{ historyWindow: { maxPerEntity: -1 } }, /historyWindow\.maxPerEntity/],
      [{ historyWindow: { maxTotal: 1.5 } }, /historyWindow\.maxTotal/],
      [{ historyWindow: { truncated: "yes" } }, /historyWindow\.truncated/],
    ];
    for (const [extra, error] of cases) {
      expect(() => validateSnapshot({ ...base, ...extra }, COLLECTION_A)).toThrowError(error);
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
      expect(outcome.historyAvailable).toBe(false);
    }

    const withHistory = await classifySnapshotResponse(jsonResponse({ ...snapshot, history: [] }), COLLECTION_A);
    expect(withHistory).toMatchObject({ kind: "confirmed", historyAvailable: true });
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

describe("offline write snapshot basis validation", () => {
  test("accepts the shared contract fixture as a complete write-prepared snapshot", () => {
    const fixture = JSON.parse(
      readFileSync(new URL("../../../docs/contracts/offline-write-v1.examples.json", import.meta.url), "utf8")
    ) as { snapshot: Record<string, unknown>; ids: { collectionId: string } };
    const snapshot = validateSnapshot(fixture.snapshot, fixture.ids.collectionId);
    expect(isWritePreparedSnapshot(snapshot)).toBe(true);
    expect(snapshot.write).toEqual({
      contractVersion: 1,
      stateRevision: 42,
      instanceEpoch: "epoch_01JQ8Z6M4Z7Q2K8R5T1V3X9B2C",
      membershipId: "mem_01JQ8Z6N2R7Q2K8R5T1V3X9B2C",
    });
    expect(snapshot.collection.legacyLabelOrigins).toEqual(["https://homebox.example.com"]);
    expect(snapshot.collection.labelSettings).toEqual({
      showDescription: false,
      showTags: false,
      showLocation: true,
    });
    expect(snapshot.tags[0]?.version).toBe("ver_01JQ8Z7A1B2C3D4E5F6G7H8J9K");
    expect(snapshot.entityTypes[0]?.defaultTemplateId).toBeNull();
    expect(snapshot.entities[1]?.attachments[0]?.version).toBe("ver_01JQ8Z7A5B2C3D4E5F6G7H8J9K");
    expect(snapshot.templates?.[0]?.version).toBe("ver_01JQ8Z7C1B2C3D4E5F6G7H8J9K");
    expect(snapshot.maintenanceEntries?.[0]?.version).toBe("ver_01JQ8Z7D1B2C3D4E5F6G7H8J9K");
    expect(snapshot.maintenanceEntries?.[0]?.cost).toBe("0");
  });

  test("older snapshots without write stay valid read-only copies and never become write-prepared", () => {
    const older = makeSnapshot(COLLECTION_A, "snap_old");
    const snapshot = validateSnapshot(older, COLLECTION_A);
    expect(snapshot.write).toBeUndefined();
    expect(isWritePreparedSnapshot(snapshot)).toBe(false);
    expect(snapshot.templates).toEqual([]);
    expect(snapshot.maintenanceEntries).toEqual([]);
    expect(snapshot.entityTypes[0]?.defaultTemplateId).toBeNull();
    expect(Object.hasOwn(snapshot, "write")).toBe(false);
  });

  test("rejects an unsupported or incomplete write basis so the old copy stays read-only", () => {
    const valid = makeSnapshot(COLLECTION_A, "snap_write") as unknown as Record<string, unknown>;
    const write = {
      contractVersion: 1,
      stateRevision: 3,
      instanceEpoch: "epoch_test",
      membershipId: "mem_test",
    };
    const versioned = structuredClone(valid);
    versioned.write = write;
    // Missing record versions, templates and maintenanceEntries.
    expect(() => validateSnapshot(versioned, COLLECTION_A)).toThrowError(/version is required|templates/);

    const complete = structuredClone(valid) as unknown as {
      write: Record<string, unknown>;
      tags: Array<Record<string, unknown>>;
      entityTypes: Array<Record<string, unknown>>;
      entities: Array<Record<string, unknown>>;
      templates: unknown[];
      maintenanceEntries: unknown[];
    };
    complete.write = write;
    complete.tags[0]!.version = "ver_tag";
    complete.entityTypes[0]!.version = "ver_type";
    complete.entityTypes[0]!.defaultTemplateId = null;
    complete.entities[0]!.version = "ver_entity";
    const entity = complete.entities[0] as { attachments: Array<Record<string, unknown>> };
    for (const attachment of entity.attachments) {
      attachment.version = "ver_attachment";
    }
    complete.templates = [];
    complete.maintenanceEntries = [];
    expect(isWritePreparedSnapshot(validateSnapshot(complete, COLLECTION_A))).toBe(true);

    const higher = structuredClone(complete);
    higher.write.contractVersion = 2;
    expect(() => validateSnapshot(higher, COLLECTION_A)).toThrowError(/write.contractVersion/);

    const writeOnly = structuredClone(valid);
    writeOnly.write = write;
    expect(isWritePreparedSnapshot(writeOnly as never)).toBe(false);

    const emptyEpoch = structuredClone(complete);
    emptyEpoch.write.instanceEpoch = "";
    expect(() => validateSnapshot(emptyEpoch, COLLECTION_A)).toThrowError(/instanceEpoch/);

    const emptyMembership = structuredClone(complete);
    emptyMembership.write.membershipId = "";
    expect(() => validateSnapshot(emptyMembership, COLLECTION_A)).toThrowError(/membershipId/);

    const negativeRevision = structuredClone(complete);
    negativeRevision.write.stateRevision = -1;
    expect(() => validateSnapshot(negativeRevision, COLLECTION_A)).toThrowError(/stateRevision/);

    const missingTemplateVersion = structuredClone(complete);
    missingTemplateVersion.templates = [{ id: "template-id" }];
    expect(() => validateSnapshot(missingTemplateVersion, COLLECTION_A)).toThrowError(/version/);
  });

  test("classifies a snapshot with a higher write contract version as an incompatible unknown response", async () => {
    const snapshot = makeSnapshot(COLLECTION_A, "snap_write");
    const outcome = await classifySnapshotResponse(
      jsonResponse({ ...snapshot, write: { contractVersion: 2 } }),
      COLLECTION_A
    );
    expect(outcome.kind).toBe("unknown");
  });
});
