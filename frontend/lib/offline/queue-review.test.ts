import { describe, expect, test } from "vitest";
import { writePreparedSnapshotFixture } from "../../test/support/offline-write-fixtures";
import {
  buildResubmissionDraft,
  buildTransferredDraft,
  classifyTransferCandidate,
  countQueueCategories,
  generateCommandId,
  isUncertainOldCreation,
  operationCompareRows,
  operationLocalValues,
} from "./queue-review";
import type { OfflineWriteSnapshot, StoredOfflineOperation } from "./write-queue";

const ENTITY_ID = "44444444-4444-4444-8444-444444444444";
const NEW_ENTITY_ID = "12121212-1212-4121-8121-121212121212";
const MISSING_ENTITY_ID = "16161616-1616-4161-8161-161616161616";
const ATTACHMENT_ID = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee";

function operation(
  overrides: Partial<StoredOfflineOperation> & Pick<StoredOfflineOperation, "commandId" | "type">
): StoredOfflineOperation {
  const snapshot = writePreparedSnapshotFixture();
  const base: StoredOfflineOperation = {
    operationVersion: 1,
    commandId: overrides.commandId,
    batchId: null,
    scope: {
      instanceId: "https://atlas.example.com",
      principalId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
      collectionId: snapshot.collectionId,
    },
    membershipId: snapshot.write!.membershipId,
    instanceEpoch: snapshot.write!.instanceEpoch,
    type: overrides.type,
    intent: {},
    dependsOn: [],
    resolvedWire: null,
    localEffect: { kind: overrides.type },
    outgoingFileIds: [],
    status: "pending",
    inflight: null,
    lastError: null,
    result: null,
    instanceId: "https://atlas.example.com",
    principalId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    collectionId: snapshot.collectionId,
    sequence: 1,
  };
  return Object.assign(base, overrides);
}

function entityUpdate(commandId = "cmd-update"): StoredOfflineOperation {
  return operation({
    commandId,
    type: "entity.update",
    intent: {
      entityId: ENTITY_ID,
      scalars: { set: { name: "Local drill" }, expected: { name: "Cordless drill" } },
    },
    localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { name: "Local drill" } },
    status: "conflict",
    result: {
      contractVersion: 1,
      commandId,
      status: "conflict",
      code: "precondition_conflict",
      conflicts: [
        {
          recordType: "entity",
          recordId: ENTITY_ID,
          field: "name",
          expected: "Cordless drill",
          current: "Server drill",
          currentVersion: "ver_server",
        },
      ],
      current: {
        entities: [
          {
            ...writePreparedSnapshotFixture().entities.find(entity => entity.id === ENTITY_ID)!,
            name: "Server drill",
            version: "ver_server",
          },
        ],
      },
    },
  });
}

describe("offline queue categories", () => {
  test("separates sign-in, waiting, comparison and decision counts", () => {
    const snapshot = writePreparedSnapshotFixture();
    const ops = [
      operation({
        commandId: "a",
        type: "entity.update",
        status: "paused",
        lastError: { code: "session_unverified" },
      }),
      operation({ commandId: "b", type: "entity.update", status: "pending" }),
      operation({ commandId: "c", type: "entity.update", status: "paused", lastError: { code: "network_error" } }),
      operation({ commandId: "d", type: "entity.update", status: "conflict" }),
      operation({ commandId: "e", type: "entity.update", status: "requires_review" }),
      operation({ commandId: "f", type: "entity.update", status: "accepted" }),
    ];
    expect(countQueueCategories(ops)).toEqual({
      signIn: 1,
      waiting: 2,
      compare: 1,
      decide: 1,
      total: 5,
    });
    expect(countQueueCategories(ops.slice(1, 2), "session_unverified").signIn).toBe(1);
    expect(snapshot.write?.membershipId).toBeTruthy();
  });
});

describe("offline command identifiers", () => {
  test("generates UUID-shaped command IDs even without crypto.randomUUID", () => {
    const uuid = generateCommandId({ getRandomValues: (array: Uint8Array) => array } as unknown as Crypto);
    expect(uuid).toMatch(/^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/);
  });
});

describe("offline operation comparison and resubmission", () => {
  test("compares local desired values with authoritative conflict values", () => {
    const snapshot = writePreparedSnapshotFixture() as OfflineWriteSnapshot;
    const rows = operationCompareRows(entityUpdate(), snapshot);
    expect(rows).toEqual([
      expect.objectContaining({
        field: "name",
        local: "Local drill",
        expected: "Cordless drill",
        server: "Server drill",
        currentVersion: "ver_server",
      }),
    ]);
  });

  test("rebuilds a conflicted update as a new explicit command from the current server value", () => {
    const snapshot = writePreparedSnapshotFixture() as OfflineWriteSnapshot;
    const result = buildResubmissionDraft(entityUpdate(), snapshot, { name: "Fixed drill" }, "cmd-new");
    expect(result.ok).toBe(true);
    if (!result.ok) return;
    expect(result.draft.commandId).toBe("cmd-new");
    expect(result.draft.dependsOn).toEqual([]);
    expect(result.draft.batchId).toBeNull();
    expect(result.draft.intent).toMatchObject({
      entityId: ENTITY_ID,
      scalars: { set: { name: "Fixed drill" }, expected: { name: "Server drill" } },
    });
    expect(operationLocalValues({ localEffect: result.draft.localEffect } as StoredOfflineOperation)).toEqual({
      name: "Fixed drill",
    });
  });

  test("rejects resubmission for unsuitable delete operations", () => {
    const snapshot = writePreparedSnapshotFixture() as OfflineWriteSnapshot;
    const result = buildResubmissionDraft(
      operation({
        commandId: "cmd-delete",
        type: "entity.delete",
        intent: { entityId: ENTITY_ID, expectedVersion: "ver_old" },
        localEffect: { kind: "entity.delete", entityId: ENTITY_ID },
      }),
      snapshot
    );
    expect(result).toEqual({ ok: false, reason: "unsupported" });
  });
});

describe("offline membership transfer planning", () => {
  test("allows own creations and edits to currently existing records only", () => {
    const snapshot = writePreparedSnapshotFixture() as OfflineWriteSnapshot;
    const create = operation({
      commandId: "cmd-create",
      type: "entity.create",
      intent: {
        entityId: NEW_ENTITY_ID,
        entityTypeId: snapshot.entityTypes[0]!.id,
        parentId: null,
        locationId: null,
        tagIds: [],
        name: "New item",
      },
      localEffect: { kind: "entity.create", entity: { ...snapshot.entities[0]!, id: NEW_ENTITY_ID, name: "New item" } },
      status: "requires_review",
      lastError: { code: "membership_changed" },
    });
    const update = operation({
      commandId: "cmd-up",
      type: "entity.update",
      intent: {
        entityId: ENTITY_ID,
        scalars: { set: { notes: "Local note" }, expected: { notes: "Battery is in the case" } },
      },
      localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { notes: "Local note" } },
      status: "requires_review",
    });
    const missingUpdate = operation({
      commandId: "cmd-missing",
      type: "entity.update",
      intent: {
        entityId: MISSING_ENTITY_ID,
        scalars: { set: { name: "Gone" }, expected: { name: "Old" } },
      },
      localEffect: { kind: "entity.update", entityId: MISSING_ENTITY_ID, set: { name: "Gone" } },
      status: "requires_review",
    });
    const remove = operation({
      commandId: "cmd-delete",
      type: "entity.delete",
      intent: { entityId: ENTITY_ID, expectedVersion: "ver" },
      localEffect: { kind: "entity.delete", entityId: ENTITY_ID },
    });
    const move = operation({
      commandId: "cmd-move",
      type: "entity.move",
      localEffect: { kind: "entity.move", entityId: ENTITY_ID, set: { parentId: null } },
    });
    const bulk = operation({
      commandId: "cmd-bulk",
      type: "entity.update",
      batchId: "batch-1",
      status: "requires_review",
    });

    const createCandidate = classifyTransferCandidate(create, snapshot);
    expect(createCandidate).toMatchObject({ eligible: true, uncertainCreation: true });
    expect(classifyTransferCandidate(update, snapshot)).toMatchObject({ eligible: true, uncertainCreation: false });
    expect(classifyTransferCandidate(missingUpdate, snapshot)).toMatchObject({
      eligible: false,
      reason: "target_missing",
    });
    expect(classifyTransferCandidate(remove, snapshot)).toMatchObject({ eligible: false, reason: "delete" });
    expect(classifyTransferCandidate(move, snapshot)).toMatchObject({ eligible: false, reason: "move" });
    expect(classifyTransferCandidate(bulk, snapshot)).toMatchObject({ eligible: false, reason: "bulk" });
  });

  test("marks old creations as uncertain when an attempt could have reached the server", () => {
    const snapshot = writePreparedSnapshotFixture();
    const create = operation({
      commandId: "cmd-create",
      type: "entity.create",
      intent: {
        entityId: NEW_ENTITY_ID,
        entityTypeId: snapshot.entityTypes[0]!.id,
        parentId: null,
        locationId: null,
        tagIds: [],
      },
      localEffect: { kind: "entity.create" },
    });
    expect(isUncertainOldCreation(create)).toBe(false);
    expect(
      isUncertainOldCreation({
        ...create,
        inflight: { key: create.commandId, ownerId: "tab", fence: 1, expiresAt: 1000 },
      })
    ).toBe(true);
    expect(isUncertainOldCreation({ ...create, status: "paused", lastError: { code: "network_error" } })).toBe(true);
    expect(isUncertainOldCreation({ ...create, status: "paused", lastError: { code: "timeout" } })).toBe(true);
    expect(
      isUncertainOldCreation({
        ...create,
        status: "paused",
        lastError: { code: "server_unavailable", status: 502 },
      })
    ).toBe(true);
    expect(
      isUncertainOldCreation({
        ...create,
        status: "paused",
        lastError: { code: "session_unverified", status: 401 },
      })
    ).toBe(false);
  });

  test("gives each transferred operation a new command ID and rebuilt expectations", () => {
    const snapshot = writePreparedSnapshotFixture() as OfflineWriteSnapshot;
    snapshot.entities.find(entity => entity.id === ENTITY_ID)!.name = "Fresh server name";
    const old = entityUpdate("cmd-old");
    const draft = buildTransferredDraft(old, snapshot, "cmd-fresh", new Map([["cmd-old", "cmd-fresh"]]));
    expect(draft.ok).toBe(true);
    if (!draft.ok) return;
    expect(draft.draft.commandId).toBe("cmd-fresh");
    expect(draft.draft.intent).toMatchObject({
      scalars: { set: { name: "Local drill" }, expected: { name: "Fresh server name" } },
    });
    expect(draft.draft.localEffect.set).toEqual({ name: "Local drill" });
    expect(classifyTransferCandidate(old, snapshot).uncertainCreation).toBe(false);
  });

  test("keeps outgoing file references for a transferred file creation and rejects existing IDs", () => {
    const snapshot = writePreparedSnapshotFixture() as OfflineWriteSnapshot;
    const createFile = operation({
      commandId: "cmd-file",
      type: "attachment.createFile",
      intent: {
        attachmentId: ATTACHMENT_ID,
        entityId: ENTITY_ID,
        attachmentType: "attachment",
        title: "note.txt",
        primary: false,
        mimeType: "text/plain",
        sizeBytes: 5,
      },
      localEffect: {
        kind: "attachment.createFile",
        entityId: ENTITY_ID,
        attachmentId: ATTACHMENT_ID,
        attachmentType: "attachment",
        title: "note.txt",
        primary: false,
        mimeType: "text/plain",
        sizeBytes: 5,
      },
      outgoingFileIds: [ATTACHMENT_ID],
      status: "requires_review",
    });
    const draft = buildTransferredDraft(createFile, snapshot, "cmd-file-new", new Map([["cmd-file", "cmd-file-new"]]));
    expect(draft.ok).toBe(true);
    if (draft.ok) {
      expect(draft.draft.commandId).toBe("cmd-file-new");
      expect(draft.draft.outgoingFileIds).toEqual([ATTACHMENT_ID]);
    }
    const existing = structuredClone(snapshot);
    existing.entities[1]!.attachments.push({
      id: ATTACHMENT_ID,
      version: "ver_file",
      kind: "original",
      type: "attachment",
      primary: false,
      title: "note.txt",
      mimeType: "text/plain",
      sizeBytes: 5,
      externalLink: false,
      url: null,
    });
    expect(classifyTransferCandidate(createFile, existing)).toMatchObject({
      eligible: false,
      reason: "record_exists",
    });
  });
});
