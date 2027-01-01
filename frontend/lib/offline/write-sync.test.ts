import { IDBFactory } from "fake-indexeddb";
import { afterEach, describe, expect, test, vi } from "vitest";
import { deferred, jsonResponse } from "../../test/support/offline-fixtures";
import { TestOfflineCommandSource, TestOfflineSnapshotSource } from "../../test/support/offline-test-source";
import {
  loadOfflineWriteExamples,
  offlineWriteResultFixture,
  writePreparedSnapshotFixture,
} from "../../test/support/offline-write-fixtures";
import {
  createOfflineSyncClient,
  type OfflineDocumentTarget,
  type OfflineEventTarget,
  type OfflineSyncClient,
  type OfflineSyncClientOptions,
} from "./client";
import { createOfflineCollectionReader } from "./collection-reader";
import { submitCollectionWrite } from "./write-interface";
import type { OfflineSnapshotHistoryEvent, OfflineSnapshotV1 } from "./types";
import type { OfflineCommandResult, OfflineOperationDraft, OfflineWriteSnapshot } from "./write-queue";

const examples = loadOfflineWriteExamples();
const INSTANCE_ID = "https://atlas.example.com";
const USER_A = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
const COLLECTION_A = examples.ids.collectionId!;
const COLLECTION_B = "bbbbbbbb-bbbb-4bbb-9bbb-bbbbbbbbbbbb";
const ENTITY_ID = "44444444-4444-4444-8444-444444444444";
const ATTACHMENT_ID = "eeeeeeee-eeee-4eee-8eee-eeeeeeeeeeee";
const COMMAND_UPDATE_NAME = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e7f";
const COMMAND_CONFLICT = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e80";
const COMMAND_UPDATE_NOTES = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e81";
const COMMAND_DELETE_DEPENDENT = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e90";
const COMMAND_ATTACHMENT = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e89";
const NEW_ENTITY_ID = "12121212-1212-4121-8121-121212121212";

const clients: OfflineSyncClient[] = [];

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllGlobals();
  for (const client of clients.splice(0)) {
    client.close();
  }
});

function snapshotFor(
  collectionId: string,
  overrides: {
    snapshotVersion?: string;
    stateRevision?: number;
    membershipId?: string;
    entityName?: string;
  } = {}
): OfflineWriteSnapshot {
  const snapshot = writePreparedSnapshotFixture();
  snapshot.collectionId = collectionId;
  snapshot.collection.id = collectionId;
  snapshot.snapshotVersion = overrides.snapshotVersion ?? `snap_${collectionId.slice(0, 4)}_1`;
  if (overrides.stateRevision !== undefined) {
    snapshot.write = { ...snapshot.write!, stateRevision: overrides.stateRevision };
  }
  if (overrides.membershipId !== undefined) {
    snapshot.write = { ...snapshot.write!, membershipId: overrides.membershipId };
  }
  if (overrides.entityName !== undefined) {
    snapshot.entities.find(entity => entity.id === ENTITY_ID)!.name = overrides.entityName;
  }
  return snapshot;
}

function appliedResultFixture(
  fixtureName: string,
  commandId: string,
  overrides: Partial<OfflineCommandResult> = {}
): OfflineCommandResult {
  return { ...offlineWriteResultFixture(fixtureName), commandId, ...overrides };
}

function updateNameDraft(
  commandId: string,
  name = "Cordless drill 18 V",
  expected = "Cordless drill"
): OfflineOperationDraft {
  return {
    commandId,
    type: "entity.update",
    intent: {
      entityId: ENTITY_ID,
      scalars: { set: { name }, expected: { name: expected } },
    },
    localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { name } },
  };
}

function updateNotesDraft(commandId: string, notes = "Battery is in the case."): OfflineOperationDraft {
  return {
    commandId,
    type: "entity.update",
    intent: {
      entityId: ENTITY_ID,
      scalars: { set: { notes }, expected: { notes: "Battery is in the case" } },
    },
    localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { notes } },
  };
}

function attachmentDraft(): OfflineOperationDraft {
  const fixture = examples.commands.attachmentCreateFile as unknown as {
    command: { payload: Record<string, unknown> };
  };
  return {
    commandId: COMMAND_ATTACHMENT,
    type: "attachment.createFile",
    intent: structuredClone(fixture.command.payload),
    localEffect: {
      kind: "attachment.createFile",
      entityId: ENTITY_ID,
      attachmentId: ATTACHMENT_ID,
      attachmentType: "attachment",
      title: "offline-note.txt",
      primary: false,
      mimeType: "text/plain",
      sizeBytes: 5,
    },
    outgoingFileIds: [ATTACHMENT_ID],
  };
}

function attachmentOutgoingFile() {
  const fileFixture = examples.fileFixtures["offline-note.txt"]!;
  const bytes = Uint8Array.from(Buffer.from(fileFixture.contentBase64, "base64"));
  return {
    fileId: ATTACHMENT_ID,
    blob: new Blob([bytes], { type: fileFixture.mimeType }),
    mimeType: fileFixture.mimeType,
    sizeBytes: fileFixture.sizeBytes,
    kind: "original" as const,
    title: "offline-note.txt",
  };
}

interface Harness {
  client: OfflineSyncClient;
  snapshots: TestOfflineSnapshotSource;
  commands: TestOfflineCommandSource;
  factory: IDBFactory;
}

function makeClient(
  factory: IDBFactory,
  overrides: Partial<OfflineSyncClientOptions> = {},
  parts: { snapshots?: TestOfflineSnapshotSource; commands?: TestOfflineCommandSource } = {}
): Harness {
  const snapshots = parts.snapshots ?? new TestOfflineSnapshotSource();
  const commands = parts.commands ?? new TestOfflineCommandSource();
  const client = createOfflineSyncClient({
    instanceId: INSTANCE_ID,
    principalId: USER_A,
    source: snapshots,
    commandSource: commands,
    indexedDB: factory,
    now: () => new Date("2026-12-21T12:00:00Z"),
    ...overrides,
  });
  clients.push(client);
  return { client, snapshots, commands, factory };
}

async function prepareCollection(harness: Harness, collectionId: string, snapshot?: OfflineWriteSnapshot) {
  harness.snapshots.enqueue(jsonResponse(snapshot ?? snapshotFor(collectionId)));
  const outcome = await harness.client.saveCollection(collectionId);
  expect(outcome).toMatchObject({ kind: "confirmed", applied: true });
  await harness.client.waitForIdle();
}

async function waitUntil(predicate: () => boolean | Promise<boolean>, label = "condition"): Promise<void> {
  for (let attempt = 0; attempt < 200; attempt += 1) {
    if (await predicate()) {
      return;
    }
    await new Promise(resolve => setTimeout(resolve, 0));
  }
  throw new Error(`timed out waiting for ${label}`);
}

describe("offline queue automatic sending", () => {
  test("sends ready operations on launch, PWA return and connectivity restoration with the same command ID", async () => {
    const factory = new IDBFactory();
    const seeder = makeClient(factory, { autoSync: false });
    await seeder.client.open();
    await prepareCollection(seeder, COLLECTION_A);
    expect((await seeder.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME))).saved).toBe(true);
    expect(seeder.commands.calls).toHaveLength(0);
    seeder.client.close();

    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    class MockWindow extends EventTarget {}
    class MockDocument extends EventTarget {
      visibilityState = "visible";
    }
    const win = new MockWindow();
    const doc = new MockDocument();
    const stop = harness.client.startLifecycle({
      window: win as unknown as OfflineEventTarget,
      document: doc as unknown as OfflineDocumentTarget,
    });
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(1);
    expect(harness.commands.calls[0]!.envelope.commandId).toBe(COMMAND_UPDATE_NAME);
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === COMMAND_UPDATE_NAME)?.status).toBe("accepted");

    // Returning to the PWA (pageshow and visible visibilitychange) sends the next queued edit.
    expect((await harness.client.saveOperation(COLLECTION_A, updateNotesDraft(COMMAND_UPDATE_NOTES))).saved).toBe(true);
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNotesApplied", COMMAND_UPDATE_NOTES)));
    win.dispatchEvent(new Event("pageshow"));
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(2);
    expect(harness.commands.calls[1]!.envelope.commandId).toBe(COMMAND_UPDATE_NOTES);

    const commandVisibility = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e95";
    expect((await harness.client.saveOperation(COLLECTION_A, updateNameDraft(commandVisibility))).saved).toBe(true);
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", commandVisibility)));
    doc.visibilityState = "visible";
    doc.dispatchEvent(new Event("visibilitychange"));
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(3);
    expect(harness.commands.calls[2]!.envelope.commandId).toBe(commandVisibility);

    // The online event triggers a real attempt; a failed network response does not mark anything accepted.
    const commandOnline = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e96";
    expect((await harness.client.saveOperation(COLLECTION_A, updateNameDraft(commandOnline))).saved).toBe(true);
    harness.client.handleOffline();
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", commandOnline)));
    win.dispatchEvent(new Event("online"));
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(4);
    expect(harness.commands.calls[3]!.envelope.commandId).toBe(commandOnline);
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === commandOnline)?.status).toBe("accepted");
    stop();
  });

  test("first foreground attempt starts with the saved pending operation even without autoSync", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    expect(harness.commands.calls).toHaveLength(0);
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    await harness.client.handleLaunch();
    expect(harness.commands.calls).toHaveLength(1);
    const view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("accepted");
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
  });

  test("retries network, server, 429 and Retry-After failures with backoff and the same frozen envelope", async () => {
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "setInterval", "clearInterval"] });
    const factory = new IDBFactory();
    const harness = makeClient(factory, {
      retryBaseDelayMs: 1000,
      retryMaxDelayMs: 8000,
    });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    harness.commands.enqueueNetworkError();
    harness.commands.enqueue(jsonResponse({ error: "temporary" }, 500));
    harness.commands.enqueue(jsonResponse({ code: "rate_limited" }, 429, { "Retry-After": "3" }));
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    expect((await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME))).saved).toBe(true);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(1);
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({
      status: "paused",
      lastError: { code: "network_error" },
    });

    await vi.advanceTimersByTimeAsync(999);
    expect(harness.commands.calls).toHaveLength(1);
    await vi.advanceTimersByTimeAsync(1);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(2);
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({
      status: "paused",
      lastError: { code: "server_unavailable", status: 500 },
    });

    // Second consecutive failure uses exponential backoff (2 s).
    await vi.advanceTimersByTimeAsync(1999);
    expect(harness.commands.calls).toHaveLength(2);
    await vi.advanceTimersByTimeAsync(1);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(3);
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({
      status: "paused",
      lastError: { code: "rate_limited", retryAfter: "3" },
    });

    // Valid Retry-After overrides exponential backoff (3 s, not 4 s).
    await vi.advanceTimersByTimeAsync(2999);
    expect(harness.commands.calls).toHaveLength(3);
    await vi.advanceTimersByTimeAsync(1);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(4);
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({ status: "accepted" });
    expect(harnesesCommandIds(harness)).toEqual([
      COMMAND_UPDATE_NAME,
      COMMAND_UPDATE_NAME,
      COMMAND_UPDATE_NAME,
      COMMAND_UPDATE_NAME,
    ]);
    const firstEnvelope = JSON.stringify(harness.commands.calls[0]!.envelope);
    for (const call of harness.commands.calls) {
      expect(JSON.stringify(call.envelope)).toBe(firstEnvelope);
    }
  });

  test("changing the active collection keeps the old queue and starts the newly active collection", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    await prepareCollection(harness, COLLECTION_B, snapshotFor(COLLECTION_B));
    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    await harness.client.saveOperation(COLLECTION_B, updateNameDraft(COMMAND_UPDATE_NAME, "B item"));
    harness.commands.enqueue(
      jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME, { stateRevision: 43 }))
    );
    harness.commands.enqueue(
      jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME, { stateRevision: 43 }))
    );
    harness.client.setActiveCollection(COLLECTION_B);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(1);
    expect(harness.commands.calls[0]!.collectionId).toBe(COLLECTION_B);
    const viewA = await harness.client.getLocalView(COLLECTION_A);
    expect(viewA?.operations[0]?.status).toBe("pending");
    expect(viewA?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    harness.client.setActiveCollection(COLLECTION_A);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(2);
    expect(harness.commands.calls[1]!.collectionId).toBe(COLLECTION_A);
  });

  test("accepted reconnect writes request a snapshot confirmation when the foreground check failed", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    harness.client.setActiveCollection(COLLECTION_A);
    harness.client.handleOffline();
    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));

    // The online event fires before the network is usable: its snapshot check
    // fails while the queued command succeeds. The accepted write must trigger
    // one follow-up snapshot confirmation instead of leaving the UI offline.
    harness.snapshots.enqueueNetworkError();
    harness.snapshots.enqueue(
      jsonResponse(snapshotFor(COLLECTION_A, { snapshotVersion: "snap_after_write", stateRevision: 43 }))
    );
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    await harness.client.handleOnline();
    await harness.client.waitForIdle();

    expect(harness.snapshots.calls).toHaveLength(3);
    expect(harness.commands.calls).toHaveLength(1);
    expect(await harness.client.getState(COLLECTION_A)).toMatchObject({
      status: "online",
      snapshotVersion: "snap_after_write",
    });
  });

  test("a write sent by a retry timer confirms online status after a failed check", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);

    harness.snapshots.enqueueNetworkError();
    await harness.client.refreshCollection(COLLECTION_A);
    expect((await harness.client.getState(COLLECTION_A)).status).toBe("offline");

    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    harness.snapshots.enqueue(
      jsonResponse(snapshotFor(COLLECTION_A, { snapshotVersion: "snap_after_retry", stateRevision: 43 }))
    );
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();

    expect(harness.snapshots.calls).toHaveLength(3);
    expect(await harness.client.getState(COLLECTION_A)).toMatchObject({
      status: "online",
      snapshotVersion: "snap_after_retry",
    });
  });

  test("manual retry after a recoverable error attempts immediately with the same command ID", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { retryBaseDelayMs: 60_000, retryMaxDelayMs: 60_000 });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    harness.commands.enqueue(jsonResponse(examples.httpErrors.writePaused, 503));
    expect((await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME))).saved).toBe(true);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(1);
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("paused");

    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    await harness.client.retryOperation(COLLECTION_A, COMMAND_UPDATE_NAME);
    expect(harness.commands.calls).toHaveLength(2);
    expect(harness.commands.calls[1]!.envelope.commandId).toBe(COMMAND_UPDATE_NAME);
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("accepted");
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
  });
});

function harnesesCommandIds(harness: Harness): string[] {
  return harness.commands.calls.map(call => call.envelope.commandId);
}

describe("offline queue access barriers", () => {
  test("an expired session pauses the queue until the same user is authenticated again", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    harness.commands.enqueue(jsonResponse(examples.httpErrors.sessionUnverified, 401));
    await harness.client.flushWrites(COLLECTION_A);
    expect(harness.commands.calls).toHaveLength(1);
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({
      status: "paused",
      lastError: { code: "session_unverified" },
    });
    const state = await harness.client.getState(COLLECTION_A);
    expect(state.writePausedReason).toBe("session_unverified");
    expect(state.queueCounts.paused).toBe(1);

    // Automatic triggers do not send while the session is unverified.
    harness.client.handleOffline();
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    await harness.client.handleOnline();
    await harness.client.flushWrites();
    expect(harness.commands.calls).toHaveLength(1);

    // Manual retry of one or all commands must not bypass the session barrier.
    await harness.client.retryOperation(COLLECTION_A, COMMAND_UPDATE_NAME);
    await harness.client.retryWrites(COLLECTION_A);
    expect(harness.commands.calls).toHaveLength(1);
    expect(harness.client.isSessionPaused()).toBe(true);
    expect((await harness.client.getState(COLLECTION_A)).writePausedReason).toBe("session_unverified");

    // Same-user re-authentication clears the barrier and retries the same command ID.
    await harness.client.notifyAuthenticated();
    expect(harness.commands.calls).toHaveLength(2);
    expect(harness.commands.calls[1]!.envelope.commandId).toBe(COMMAND_UPDATE_NAME);
    expect(harness.client.isSessionPaused()).toBe(false);
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("accepted");
  });

  test("a 401 barrier aborts sibling in-flight operations claimed in the same pass", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    const sibling = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6fb1";
    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    await harness.client.saveOperation(COLLECTION_A, updateNotesDraft(sibling));
    let siblingAborted = false;
    const responder = (
      _collectionId: string,
      envelope: { commandId: string },
      _file: Blob | null,
      options?: { signal?: AbortSignal }
    ) => {
      if (envelope.commandId === COMMAND_UPDATE_NAME) {
        return jsonResponse(examples.httpErrors.sessionUnverified, 401);
      }
      return new Promise<Response>((_resolve, reject) => {
        options?.signal?.addEventListener("abort", () => {
          siblingAborted = true;
          reject(new DOMException("Aborted", "AbortError"));
        });
      });
    };
    harness.commands.enqueue(responder);
    harness.commands.enqueue(responder);
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();
    expect(siblingAborted).toBe(true);
    const view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === COMMAND_UPDATE_NAME)).toMatchObject({
      status: "paused",
      lastError: { code: "session_unverified" },
    });
    expect(view?.operations.find(op => op.commandId === sibling)).toMatchObject({
      status: "paused",
      lastError: { code: "session_unverified" },
    });
  });

  test("a fresh confirmed snapshot restores the paused session queue", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    harness.commands.enqueue(jsonResponse(examples.httpErrors.sessionUnverified, 401));
    await harness.client.flushWrites(COLLECTION_A);
    expect((await harness.client.getState(COLLECTION_A)).writePausedReason).toBe("session_unverified");

    harness.snapshots.enqueue(jsonResponse(snapshotFor(COLLECTION_A, { snapshotVersion: "snap_after_login" })));
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    const outcome = await harness.client.refreshCollection(COLLECTION_A);
    expect(outcome).toMatchObject({ kind: "confirmed", applied: true });
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(2);
    const view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("accepted");
  });

  test("membership change stops the old queue for explicit review and never auto-sends it", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    const secondCommand = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6f02";
    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    await harness.client.saveOperation(COLLECTION_A, {
      ...updateNotesDraft(secondCommand),
      dependsOn: [COMMAND_UPDATE_NAME],
    });
    harness.commands.enqueue(
      jsonResponse(
        {
          ...offlineWriteResultFixture("membershipChanged"),
          commandId: COMMAND_UPDATE_NAME,
        },
        409
      )
    );
    await harness.client.flushWrites(COLLECTION_A);
    expect(harness.commands.calls).toHaveLength(1);
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === COMMAND_UPDATE_NAME)).toMatchObject({
      status: "requires_review",
      lastError: { code: "membership_changed" },
    });
    expect(view?.operations.find(op => op.commandId === secondCommand)).toMatchObject({
      status: "requires_review",
      lastError: { code: "membership_changed" },
    });
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    const blocked = await harness.client.checkWriteAvailability(COLLECTION_A, {
      type: "entity.update",
    });
    expect(blocked).toMatchObject({ available: false, reason: "membership_changed" });
    expect(
      await harness.client.saveOperation(COLLECTION_A, updateNameDraft("0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6f03"))
    ).toMatchObject({ saved: false, reason: "membership_changed" });

    // A fresh snapshot with a new membership incarnation starts a new basis; old operations stay stopped.
    const newMembershipId = "mem_01JQ8Z6N2R7Q2K8R5T1V3X9NEW";
    harness.snapshots.enqueue(
      jsonResponse(
        snapshotFor(COLLECTION_A, {
          snapshotVersion: "snap_new_membership",
          stateRevision: 50,
          membershipId: newMembershipId,
        })
      )
    );
    const refreshed = await harness.client.refreshCollection(COLLECTION_A);
    expect(refreshed).toMatchObject({ kind: "confirmed", applied: true });
    await harness.client.flushWrites(COLLECTION_A);
    expect(harness.commands.calls).toHaveLength(1);

    const newCommand = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6f04";
    const availability = await harness.client.checkWriteAvailability(COLLECTION_A, {
      type: "entity.update",
    });
    expect(availability).toMatchObject({ available: true, writeBasis: { membershipId: newMembershipId } });
    harness.commands.enqueue(
      jsonResponse(
        appliedResultFixture("entityUpdateNameApplied", newCommand, {
          membershipId: newMembershipId,
          stateRevision: 51,
        })
      )
    );
    expect((await harness.client.saveOperation(COLLECTION_A, updateNameDraft(newCommand))).saved).toBe(true);
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(2);
    expect(harness.commands.calls[1]!.envelope).toMatchObject({
      commandId: newCommand,
      membershipId: newMembershipId,
    });
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === COMMAND_UPDATE_NAME)?.status).toBe("requires_review");
    expect(view?.operations.find(op => op.commandId === newCommand)?.status).toBe("accepted");
  });
});

describe("offline queue concurrency and scope progress", () => {
  test("collection B and independent operations progress while collection A has a conflict and a hanging upload", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    await prepareCollection(harness, COLLECTION_B, snapshotFor(COLLECTION_B));

    const independentA = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6f10";
    const commandB = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6f11";
    const newSaveA = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6f12";
    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_CONFLICT, "Cordless drill 20 V"));
    await harness.client.saveOperation(COLLECTION_A, updateNotesDraft(independentA));
    await harness.client.saveOperation(COLLECTION_A, attachmentDraft(), [attachmentOutgoingFile()]);
    await harness.client.saveOperation(COLLECTION_B, updateNameDraft(commandB, "B item"));

    const upload = deferred<Response>();
    let uploadCalls = 0;
    const responder = (collectionId: string, envelope: { commandId: string }) => {
      if (collectionId === COLLECTION_A && envelope.commandId === COMMAND_CONFLICT) {
        return jsonResponse(
          { ...offlineWriteResultFixture("entityUpdateNameConflict"), commandId: COMMAND_CONFLICT },
          409
        );
      }
      if (collectionId === COLLECTION_A && envelope.commandId === independentA) {
        return jsonResponse(appliedResultFixture("entityUpdateNotesApplied", independentA, { stateRevision: 44 }));
      }
      if (collectionId === COLLECTION_A && envelope.commandId === COMMAND_ATTACHMENT) {
        uploadCalls += 1;
        return upload.promise;
      }
      if (collectionId === COLLECTION_B && envelope.commandId === commandB) {
        const result = appliedResultFixture("entityUpdateNameApplied", commandB, { stateRevision: 43 });
        result.records!.entities![0]!.name = "B item";
        return jsonResponse(result);
      }
      if (collectionId === COLLECTION_A && envelope.commandId === newSaveA) {
        return jsonResponse(appliedResultFixture("entityUpdateNameApplied", newSaveA, { stateRevision: 45 }));
      }
      throw new Error(`unexpected command ${collectionId}/${envelope.commandId}`);
    };
    for (let i = 0; i < 5; i += 1) {
      harness.commands.enqueue(responder);
    }

    const flush = harness.client.flushWrites();
    await waitUntil(
      async () =>
        (await harness.client.getLocalView(COLLECTION_B))?.operations.find(op => op.commandId === commandB)?.status ===
        "accepted",
      "collection B acceptance"
    );
    await waitUntil(
      async () =>
        (await harness.client.getLocalView(COLLECTION_A))?.operations.find(op => op.commandId === independentA)
          ?.status === "accepted",
      "independent operation acceptance"
    );
    expect(uploadCalls).toBe(1);

    // While A upload is in flight, a new local save still enters the queue and stays visible.
    expect((await harness.client.saveOperation(COLLECTION_A, updateNameDraft(newSaveA))).saved).toBe(true);
    let viewA = await harness.client.getLocalView(COLLECTION_A);
    expect(viewA?.operations.find(op => op.commandId === newSaveA)?.status).toBe("pending");
    expect(viewA?.operations.find(op => op.commandId === COMMAND_CONFLICT)?.status).toBe("conflict");
    expect(viewA?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    const summary = await harness.client.getQueueSummary();
    expect(summary).toMatchObject({
      collections: 2,
      pending: 2,
      conflict: 1,
      paused: 0,
      requiresReview: 0,
      accepted: 2,
    });

    upload.resolve(jsonResponse(appliedResultFixture("attachmentCreateFileApplied", COMMAND_ATTACHMENT)));
    await flush;
    await harness.client.waitForIdle();
    viewA = await harness.client.getLocalView(COLLECTION_A);
    expect(viewA?.operations.find(op => op.commandId === COMMAND_ATTACHMENT)?.status).toBe("accepted");
    expect(viewA?.operations.find(op => op.commandId === newSaveA)?.status).toBe("accepted");
    expect(
      (await harness.client.getLocalView(COLLECTION_B))?.operations.find(op => op.commandId === commandB)?.status
    ).toBe("accepted");
  });

  test("two tabs never own the same operation and a crash takeover retries the same ID and envelope", async () => {
    const factory = new IDBFactory();
    let nowMs = 1_800_000_000_000;
    const seeder = makeClient(factory, { autoSync: false, nowMs: () => nowMs });
    await seeder.client.open();
    await prepareCollection(seeder, COLLECTION_A);
    await seeder.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    seeder.client.close();

    const tabA = makeClient(factory, {
      autoSync: false,
      ownerId: "tab-a",
      leaseTtlMs: 1000,
      commandTimeoutMs: 60_000,
      nowMs: () => nowMs,
    });
    const tabB = makeClient(factory, {
      autoSync: false,
      ownerId: "tab-b",
      leaseTtlMs: 1000,
      commandTimeoutMs: 60_000,
      nowMs: () => nowMs,
    });
    await tabA.client.open();
    await tabB.client.open();

    tabA.commands.enqueue(
      (_collectionId, _envelope, _file, options) =>
        new Promise<Response>((resolve, reject) => {
          options?.signal?.addEventListener("abort", () => reject(new DOMException("Aborted", "AbortError")));
          void resolve;
        })
    );
    const flushA = tabA.client.flushWrites(COLLECTION_A);
    await waitUntil(() => tabA.commands.calls.length === 1, "tab A send");
    await tabB.client.flushWrites(COLLECTION_A);
    expect(tabB.commands.calls).toHaveLength(0);
    const claimed = await tabB.client.getLocalView(COLLECTION_A);
    expect(claimed?.operations[0]).toMatchObject({
      status: "pending",
      inflight: { ownerId: "tab-a" },
    });

    // Abrupt tab close never releases the lease; the other tab must wait for expiry.
    tabA.client.close();
    await flushA.catch(() => undefined);
    tabB.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    await tabB.client.flushWrites(COLLECTION_A);
    expect(tabB.commands.calls).toHaveLength(0);
    nowMs += 1001;
    await tabB.client.flushWrites(COLLECTION_A);
    expect(tabB.commands.calls).toHaveLength(1);
    expect(tabB.commands.calls[0]!.envelope.commandId).toBe(COMMAND_UPDATE_NAME);
    expect(JSON.stringify(tabB.commands.calls[0]!.envelope)).toBe(JSON.stringify(tabA.commands.calls[0]!.envelope));
    const view = await tabB.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({ status: "accepted", inflight: null });
  });

  test("a long in-flight request renews its lease and keeps other tabs from taking it over", async () => {
    const factory = new IDBFactory();
    const seeder = makeClient(factory, { autoSync: false });
    await seeder.client.open();
    await prepareCollection(seeder, COLLECTION_A);
    await seeder.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    seeder.client.close();

    const tabA = makeClient(factory, {
      autoSync: false,
      ownerId: "tab-a",
      leaseTtlMs: 80,
      commandTimeoutMs: 5000,
      nowMs: () => Date.now(),
    });
    const tabB = makeClient(factory, {
      autoSync: false,
      ownerId: "tab-b",
      leaseTtlMs: 80,
      commandTimeoutMs: 5000,
      nowMs: () => Date.now(),
    });
    await tabA.client.open();
    await tabB.client.open();
    const response = deferred<Response>();
    tabA.commands.enqueue(() => response.promise);
    const flush = tabA.client.flushWrites(COLLECTION_A);
    await waitUntil(() => tabA.commands.calls.length === 1, "tab A send");
    await new Promise(resolve => setTimeout(resolve, 140));
    await tabB.client.flushWrites(COLLECTION_A);
    expect(tabB.commands.calls).toHaveLength(0);
    const view = await tabB.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({
      status: "pending",
      inflight: { ownerId: "tab-a" },
    });
    response.resolve(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    await flush;
    await tabA.client.waitForIdle();
    expect((await tabA.client.getLocalView(COLLECTION_A))?.operations[0]?.status).toBe("accepted");
  });

  test("dependent operations wait for the dependency result and resolve $bind before first send", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);

    const createFixture = examples.commands.entityCreate as unknown as {
      commandId: string;
      payload: Record<string, unknown>;
    };
    await harness.client.saveOperation(COLLECTION_A, {
      commandId: createFixture.commandId,
      type: "entity.create",
      intent: createFixture.payload,
      localEffect: { kind: "entity.create", entityId: NEW_ENTITY_ID },
    });
    const dependencyFixture = examples.dependencyResolution;
    await harness.client.saveOperation(COLLECTION_A, {
      commandId: dependencyFixture.localOperation.commandId,
      type: dependencyFixture.localOperation.type,
      intent: dependencyFixture.localOperation.intent,
      localEffect: dependencyFixture.localOperation.localEffect,
      dependsOn: dependencyFixture.localOperation.dependsOn,
    });

    const createResponse = deferred<Response>();
    const responder = (collectionId: string, envelope: { commandId: string }) => {
      if (envelope.commandId === createFixture.commandId) {
        return createResponse.promise;
      }
      if (envelope.commandId === dependencyFixture.localOperation.commandId) {
        const result = appliedResultFixture("entityCreateApplied", envelope.commandId, {
          stateRevision: 44,
          records: { entities: [], tags: [], entityTypes: [], templates: [], maintenanceEntries: [] },
          removed: {
            entities: [NEW_ENTITY_ID],
            tags: [],
            entityTypes: [],
            templates: [],
            maintenanceEntries: [],
            attachments: [],
          },
        });
        return jsonResponse(result);
      }
      throw new Error(`unexpected ${collectionId}/${envelope.commandId}`);
    };
    harness.commands.enqueue(responder);
    harness.commands.enqueue(responder);

    const flush = harness.client.flushWrites(COLLECTION_A);
    await waitUntil(() => harness.commands.calls.length === 1, "create send");
    expect(harness.commands.calls[0]!.envelope.commandId).toBe(createFixture.commandId);
    await new Promise(resolve => setTimeout(resolve, 0));
    expect(harness.commands.calls).toHaveLength(1);

    createResponse.resolve(jsonResponse(offlineWriteResultFixture("entityCreateApplied")));
    await flush;
    await harness.client.waitForIdle();
    expect(harness.commands.calls).toHaveLength(2);
    const deleteCall = harness.commands.calls[1]!;
    expect(deleteCall.envelope.commandId).toBe(COMMAND_DELETE_DEPENDENT);
    expect(deleteCall.envelope).toEqual(dependencyFixture.resolvedWire);
    expect(JSON.stringify(deleteCall.envelope)).not.toContain("$bind");
    const view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(op => op.commandId === dependencyFixture.localOperation.commandId)?.status).toBe(
      "accepted"
    );
  });
});

describe("snapshot refresh after accepted writes", () => {
  function historyEvent(
    id: string,
    occurredAt: string,
    overrides: Partial<OfflineSnapshotHistoryEvent> = {}
  ): OfflineSnapshotHistoryEvent {
    return {
      entityId: ENTITY_ID,
      id,
      revisionId: `revision-${id}`,
      occurredAt,
      kind: "updated",
      source: "offline",
      actor: { id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", name: "Alice", kind: "user" },
      payload: { changes: [{ key: "name", old: "Cordless drill", new: "Cordless drill 18 V" }] },
      ...overrides,
    };
  }

  test("an online prepared collection refreshes its snapshot and history after an accepted write", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    const initial = snapshotFor(COLLECTION_A, { snapshotVersion: "snap_before_write" });
    initial.history = [historyEvent("event-before", "2026-12-20T10:00:00Z")];
    initial.historyWindow = { months: 12, maxPerEntity: 100, maxTotal: 20000, truncated: false };
    await prepareCollection(harness, COLLECTION_A, initial);
    expect(harness.snapshots.calls).toHaveLength(1);
    expect((await harness.client.getState(COLLECTION_A)).status).toBe("online");

    // A pending local edit never appears in history.
    expect((await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME))).saved).toBe(true);
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("pending");
    expect(view?.snapshot?.history?.map(event => event.id)).toEqual(["event-before"]);

    const updated = snapshotFor(COLLECTION_A, {
      snapshotVersion: "snap_after_write",
      stateRevision: 43,
      entityName: "Cordless drill 18 V",
    });
    updated.history = [historyEvent("event-accepted", "2026-12-21T12:05:00Z"), ...(initial.history ?? [])];
    updated.historyWindow = initial.historyWindow;
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    harness.snapshots.enqueue(jsonResponse(updated));
    await harness.client.flushWrites(COLLECTION_A);
    await harness.client.waitForIdle();

    expect(harness.snapshots.calls).toHaveLength(2);
    expect((await harness.client.getState(COLLECTION_A)).snapshotVersion).toBe("snap_after_write");
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("accepted");
    expect(view?.snapshot?.history?.map(event => event.id)).toEqual(["event-accepted", "event-before"]);
  });

  test("an accepted write that lands during an older snapshot check triggers a follow-up refresh", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    expect(harness.snapshots.calls).toHaveLength(1);

    // A foreground check starts before the write is accepted and returns a
    // snapshot that does not include the write.
    const stale = deferred<Response>();
    harness.snapshots.enqueue(() => stale.promise);
    const refresh = harness.client.refreshCollection(COLLECTION_A);
    await waitUntil(() => harness.snapshots.calls.length === 2, "stale snapshot refresh");

    expect((await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME))).saved).toBe(true);
    const accepted = deferred<Response>();
    harness.commands.enqueue(() => accepted.promise);
    const flush = harness.client.flushWrites(COLLECTION_A);
    await waitUntil(() => harness.commands.calls.length === 1, "command send");
    accepted.resolve(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    await flush;

    const followUp = deferred<Response>();
    harness.snapshots.enqueue(() => followUp.promise);
    stale.resolve(
      jsonResponse(
        snapshotFor(COLLECTION_A, {
          snapshotVersion: "snap_stale",
          stateRevision: 42,
          entityName: "Cordless drill",
        })
      )
    );
    await refresh;
    await waitUntil(() => harness.snapshots.calls.length === 3, "follow-up snapshot refresh");

    followUp.resolve(
      jsonResponse(
        snapshotFor(COLLECTION_A, {
          snapshotVersion: "snap_after_follow_up",
          stateRevision: 43,
          entityName: "Cordless drill 18 V",
        })
      )
    );
    await harness.client.waitForIdle();
    expect((await harness.client.getState(COLLECTION_A)).snapshotVersion).toBe("snap_after_follow_up");
  });
});

describe("local presentation before confirmed snapshots", () => {
  test("cards, search and tree read local edits and snapshots never roll back accepted values", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);

    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    let localSnapshot = await harness.client.getVisibleSnapshot(COLLECTION_A);
    expect(localSnapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    const localReader = createOfflineCollectionReader(localSnapshot!);
    expect(localReader.getEntity(ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    expect(localReader.listEntities({ q: "18 V" }).items.map(item => item.name)).toContain("Cordless drill 18 V");
    expect(JSON.stringify(localReader.getTree({ withItems: true }))).toContain("Cordless drill 18 V");

    // Start command and a competing snapshot refresh.
    const uploadOrCommand = deferred<Response>();
    const lowerSnapshot = deferred<Response>();
    harness.commands.enqueue(() => uploadOrCommand.promise);
    harness.snapshots.enqueue(() => lowerSnapshot.promise);
    const flush = harness.client.flushWrites(COLLECTION_A);
    await waitUntil(() => harness.commands.calls.length === 1, "command send");
    const refresh = harness.client.refreshCollection(COLLECTION_A);
    await waitUntil(() => harness.snapshots.calls.length === 2, "snapshot refresh");

    // A lower-stateRevision snapshot arrives before the command is confirmed:
    // the local overlay must stay visible instead of flashing the old name.
    lowerSnapshot.resolve(
      jsonResponse(
        snapshotFor(COLLECTION_A, {
          snapshotVersion: "snap_lower",
          stateRevision: 42,
          entityName: "Cordless drill",
        })
      )
    );
    await refresh;
    localSnapshot = await harness.client.getVisibleSnapshot(COLLECTION_A);
    expect(localSnapshot?.snapshotVersion).toBe("snap_lower");
    expect(localSnapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");

    // The accepted result arrives with stateRevision 43; still no rollback.
    uploadOrCommand.resolve(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    await flush;
    await harness.client.waitForIdle();
    let view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("accepted");
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");

    // A caught-up snapshot (stateRevision 43) already includes the value and drops the overlay.
    harness.snapshots.enqueue(
      jsonResponse(
        snapshotFor(COLLECTION_A, {
          snapshotVersion: "snap_caught_up",
          stateRevision: 43,
          entityName: "Cordless drill 18 V",
        })
      )
    );
    await harness.client.refreshCollection(COLLECTION_A);
    await harness.client.waitForIdle();
    view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.confirmedSnapshot?.write?.stateRevision).toBe(43);
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");
    const reader = createOfflineCollectionReader(view!.snapshot as unknown as OfflineSnapshotV1);
    expect(reader.getEntity(ENTITY_ID)?.name).toBe("Cordless drill 18 V");
  });
});

describe("single write path with a real client", () => {
  test("a supported action in a prepared collection always queues locally and never calls REST", async () => {
    const factory = new IDBFactory();
    let online = true;
    const harness = makeClient(factory, { autoSync: true, isOnline: () => online });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    const onlineFallback = vi.fn(async () => ({ status: 201, data: { source: "rest" } }));
    online = false;
    const result = await submitCollectionWrite(harness.client, {
      collectionId: COLLECTION_A,
      draft: updateNameDraft(COMMAND_UPDATE_NAME),
      onlineFallback,
    });
    expect(result).toMatchObject({ kind: "queued", saved: true });
    expect(onlineFallback).not.toHaveBeenCalled();
    expect(harness.commands.calls).toHaveLength(0);
    const view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({ status: "pending" });
    expect(view?.snapshot?.entities.find(entity => entity.id === ENTITY_ID)?.name).toBe("Cordless drill 18 V");

    online = true;
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    await harness.client.flushWrites(COLLECTION_A);
    expect(harness.commands.calls).toHaveLength(1);
    expect(onlineFallback).not.toHaveBeenCalled();
    expect((await harness.client.getLocalView(COLLECTION_A))?.operations[0]?.status).toBe("accepted");
  });

  test("a write for a collection without an offline copy uses the online REST fallback once", async () => {
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: true });
    await harness.client.open();
    const onlineFallback = vi.fn(async () => ({ status: 201, data: { source: "rest" } }));
    const availability = await harness.client.checkWriteAvailability(COLLECTION_A, { type: "entity.update" });
    expect(availability).toMatchObject({ available: false, reason: "not_saved", writePrepared: false });
    const result = await submitCollectionWrite(harness.client, {
      collectionId: COLLECTION_A,
      draft: updateNameDraft(COMMAND_UPDATE_NAME),
      onlineFallback,
    });
    expect(result).toMatchObject({ kind: "online", saved: false, result: { status: 201 } });
    expect(onlineFallback).toHaveBeenCalledTimes(1);
    expect(harness.commands.calls).toHaveLength(0);
  });
});

describe("Safari-safe foreground-only queue sending", () => {
  test("works without service worker background sync or periodic sync APIs", async () => {
    const serviceWorkerGetter = vi.fn(() => {
      throw new Error("service worker background APIs must not be touched");
    });
    vi.stubGlobal("navigator", {
      onLine: true,
      get serviceWorker() {
        return serviceWorkerGetter();
      },
    });
    vi.stubGlobal("SyncManager", undefined);
    vi.stubGlobal("PeriodicSyncManager", undefined);
    const factory = new IDBFactory();
    const harness = makeClient(factory, { autoSync: false });
    await harness.client.open();
    await prepareCollection(harness, COLLECTION_A);
    await harness.client.saveOperation(COLLECTION_A, updateNameDraft(COMMAND_UPDATE_NAME));
    harness.commands.enqueue(jsonResponse(appliedResultFixture("entityUpdateNameApplied", COMMAND_UPDATE_NAME)));
    harness.client.handleLaunch();
    await harness.client.waitForIdle();
    const view = await harness.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("accepted");
    expect(serviceWorkerGetter).not.toHaveBeenCalled();
  });
});
