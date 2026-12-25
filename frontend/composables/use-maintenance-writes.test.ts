import { IDBFactory } from "fake-indexeddb";
import { ref } from "vue";
import { afterEach, describe, expect, test, vi } from "vitest";
import { jsonResponse } from "../test/support/offline-fixtures";
import { TestOfflineCommandSource, TestOfflineSnapshotSource } from "../test/support/offline-test-source";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../test/support/offline-write-fixtures";
import { createOfflineSyncClient, type OfflineSyncClient } from "~~/lib/offline/client";
import type { OfflineCommandEnvelope, OfflineWriteSnapshot } from "~~/lib/offline/write-queue";
import { useMaintenanceWrites } from "./use-maintenance-writes";

const examples = loadOfflineWriteExamples();
const INSTANCE_ID = "https://atlas.example.com";
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const ENTITY_ID = examples.ids.itemDrill!;
const MAINTENANCE_ID = examples.ids.maintenanceEntry!;

const harness = vi.hoisted(() => ({
  offline: null as unknown,
  preferences: null as unknown,
  api: null as unknown,
}));

vi.mock("~/composables/use-offline-mode", () => ({
  useOfflineMode: () => harness.offline,
}));
vi.mock("~/composables/use-preferences", () => ({
  useViewPreferences: () => harness.preferences,
}));
vi.mock("~/composables/use-api", () => ({
  useUserApi: () => harness.api,
}));

const clients: OfflineSyncClient[] = [];

afterEach(() => {
  vi.restoreAllMocks();
  for (const client of clients.splice(0)) {
    client.close();
  }
});

function preparedSnapshot(): OfflineWriteSnapshot {
  return writePreparedSnapshotFixture();
}

function harnessFor(client: OfflineSyncClient | null) {
  const activeCollectionId = ref<string | null>(COLLECTION_A);
  harness.preferences = activeCollectionId;
  harness.offline = {
    activeCollectionId,
    getClient: () => client,
    refresh: vi.fn(async () => undefined),
  };
  return useMaintenanceWrites();
}

function emptyRemoved() {
  return {
    entities: [],
    tags: [],
    entityTypes: [],
    templates: [],
    maintenanceEntries: [],
    attachments: [],
  };
}

function acceptedCreateResult(envelope: OfflineCommandEnvelope) {
  const payload = envelope.payload as {
    maintenanceId: string;
    entityId: string;
    completedDate: string | null;
    scheduledDate: string | null;
    name: string;
    description: string;
    cost: string;
  };
  const snapshot = preparedSnapshot();
  const entity = structuredClone(snapshot.entities.find(entry => entry.id === payload.entityId)!);
  entity.version = "ver_server_parent_1";
  return {
    contractVersion: 1,
    commandId: envelope.commandId,
    batchId: envelope.batchId ?? null,
    status: "applied",
    stateRevision: (snapshot.write?.stateRevision ?? 42) + 1,
    instanceEpoch: envelope.instanceEpoch,
    membershipId: envelope.membershipId,
    acceptedAt: "2026-12-21T12:01:00Z",
    replayWindowEndsAt: "2027-01-20T12:01:00Z",
    records: {
      entities: [entity],
      tags: [],
      entityTypes: [],
      templates: [],
      maintenanceEntries: [
        {
          id: payload.maintenanceId,
          version: "ver_server_entry_1",
          entityId: payload.entityId,
          completedDate: payload.completedDate,
          scheduledDate: payload.scheduledDate,
          name: payload.name,
          description: payload.description,
          cost: payload.cost,
        },
      ],
    },
    removed: emptyRemoved(),
  };
}

async function makeClient(
  factory: IDBFactory,
  options: {
    snapshots?: TestOfflineSnapshotSource;
    commands?: TestOfflineCommandSource;
    retryBaseDelayMs?: number;
    retryMaxDelayMs?: number;
  } = {}
) {
  const snapshots = options.snapshots ?? new TestOfflineSnapshotSource();
  const commands = options.commands ?? new TestOfflineCommandSource();
  const client = createOfflineSyncClient({
    instanceId: INSTANCE_ID,
    principalId: USER_A,
    source: snapshots,
    commandSource: commands,
    indexedDB: factory,
    now: () => new Date("2026-12-21T12:00:00Z"),
    autoSync: false,
    retryBaseDelayMs: options.retryBaseDelayMs,
    retryMaxDelayMs: options.retryMaxDelayMs,
  });
  clients.push(client);
  await client.open();
  return { client, snapshots, commands };
}

async function prepareCollection(
  parts: Awaited<ReturnType<typeof makeClient>>,
  snapshot: OfflineWriteSnapshot = preparedSnapshot()
) {
  const response = jsonResponse(snapshot);
  parts.snapshots.enqueue(response);
  expect(await parts.client.saveCollection(COLLECTION_A)).toMatchObject({
    kind: "confirmed",
    applied: true,
  });
  await parts.client.waitForIdle();
}

describe("maintenance offline writes", () => {
  test("saves maintenance changes locally, survives restart and confirms visibility after acceptance", async () => {
    const factory = new IDBFactory();
    const first = await makeClient(factory);
    await prepareCollection(first);
    const writes = harnessFor(first.client);

    const outcome = await writes.createEntry(ENTITY_ID, {
      completedDate: "",
      scheduledDate: "2027-03-01",
      name: "Local pending check",
      description: "Queued offline",
      cost: "10",
    });
    expect(outcome).toMatchObject({ kind: "queued" });
    if (outcome.kind !== "queued" || !outcome.recordId) throw new Error("expected queued create");
    const maintenanceId = outcome.recordId;

    let view = await first.client.getLocalView(COLLECTION_A);
    expect(view?.snapshot?.maintenanceEntries?.map(entry => entry.id)).toContain(MAINTENANCE_ID);
    expect(view?.snapshot?.maintenanceEntries?.find(entry => entry.id === maintenanceId)).toMatchObject({
      entityId: ENTITY_ID,
      name: "Local pending check",
      cost: "10",
    });
    const operation = view?.operations.find(entry => entry.type === "maintenance.create");
    expect(operation).toMatchObject({ status: "pending", batchId: null });
    expect(operation?.intent).toMatchObject({
      maintenanceId,
      entityId: ENTITY_ID,
      completedDate: null,
      scheduledDate: "2027-03-01",
      name: "Local pending check",
      description: "Queued offline",
      cost: "10",
    });

    first.client.close();
    const restarted = await makeClient(factory, { commands: first.commands });
    harnessFor(restarted.client);
    view = await restarted.client.getLocalView(COLLECTION_A);
    expect(view?.snapshot?.maintenanceEntries?.find(entry => entry.id === maintenanceId)?.name).toBe(
      "Local pending check"
    );
    expect(view?.operations.find(entry => entry.type === "maintenance.create")?.status).toBe("pending");

    restarted.commands.enqueue((_collectionId, envelope) => jsonResponse(acceptedCreateResult(envelope)));
    await restarted.client.flushWrites(COLLECTION_A);
    await restarted.client.waitForIdle();

    expect(restarted.commands.calls).toHaveLength(1);
    expect(restarted.commands.calls[0]!.envelope.type).toBe("maintenance.create");
    expect(restarted.commands.calls[0]!.envelope.payload).toMatchObject({
      maintenanceId,
      entityId: ENTITY_ID,
      name: "Local pending check",
    });
    view = await restarted.client.getLocalView(COLLECTION_A);
    expect(view?.operations.find(entry => entry.type === "maintenance.create")?.status).toBe("accepted");
    expect(view?.snapshot?.maintenanceEntries?.find(entry => entry.id === maintenanceId)).toMatchObject({
      name: "Local pending check",
      version: "ver_server_entry_1",
    });
    expect(view?.snapshot?.maintenanceEntries?.map(entry => entry.id)).toContain(MAINTENANCE_ID);
    expect(view?.counts).toMatchObject({ accepted: 1, totalOutstanding: 0 });
  });

  test("retries a maintenance create with the same command ID after a lost response", async () => {
    const factory = new IDBFactory();
    const parts = await makeClient(factory, {
      retryBaseDelayMs: 60_000,
      retryMaxDelayMs: 60_000,
    });
    await prepareCollection(parts);
    const writes = harnessFor(parts.client);

    const created = await writes.createEntry(ENTITY_ID, {
      completedDate: "",
      scheduledDate: "2027-03-01",
      name: "Lost response check",
      description: "",
      cost: "0",
    });
    expect(created.kind).toBe("queued");
    if (created.kind !== "queued" || !created.recordId) throw new Error("expected queued create");
    const commandId = (await parts.client.getLocalView(COLLECTION_A))!.operations[0]!.commandId;

    parts.commands.enqueueNetworkError();
    await parts.client.flushWrites(COLLECTION_A);
    await parts.client.waitForIdle();
    let view = await parts.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]).toMatchObject({
      commandId,
      status: "paused",
      lastError: { code: "network_error" },
    });
    expect(view?.snapshot?.maintenanceEntries?.find(entry => entry.id === created.recordId)?.name).toBe(
      "Lost response check"
    );

    parts.commands.enqueue((_collectionId, envelope) => {
      expect(envelope.commandId).toBe(commandId);
      return jsonResponse(acceptedCreateResult(envelope));
    });
    await parts.client.retryWrites(COLLECTION_A);
    await parts.client.waitForIdle();

    expect(parts.commands.calls).toHaveLength(2);
    expect(parts.commands.calls.map(call => call.envelope.commandId)).toEqual([commandId, commandId]);
    expect(parts.commands.calls[0]!.envelope.payload).toEqual(parts.commands.calls[1]!.envelope.payload);
    view = await parts.client.getLocalView(COLLECTION_A);
    expect(view?.operations[0]?.status).toBe("accepted");
    expect(view?.snapshot?.maintenanceEntries?.filter(entry => entry.name === "Lost response check")).toHaveLength(1);
    expect(view?.snapshot?.maintenanceEntries?.find(entry => entry.id === created.recordId)?.version).toBe(
      "ver_server_entry_1"
    );
  });

  test("a conflict on one maintenance entry does not block another queued entry", async () => {
    const factory = new IDBFactory();
    const parts = await makeClient(factory);
    await prepareCollection(parts);
    const writes = harnessFor(parts.client);

    const first = await writes.createEntry(ENTITY_ID, {
      completedDate: "",
      scheduledDate: "2027-03-01",
      name: "Conflicting entry",
      description: "",
      cost: "0",
    });
    const second = await writes.createEntry(ENTITY_ID, {
      completedDate: "",
      scheduledDate: "2027-03-02",
      name: "Independent entry",
      description: "",
      cost: "0",
    });
    expect(first.kind).toBe("queued");
    expect(second.kind).toBe("queued");
    if (first.kind !== "queued" || second.kind !== "queued") throw new Error("expected queued entries");
    const viewBefore = await parts.client.getLocalView(COLLECTION_A);
    const pending = (viewBefore?.operations ?? [])
      .filter(operation => operation.status !== "accepted")
      .sort((left, right) => left.sequence - right.sequence);
    expect(pending).toHaveLength(2);
    const firstCommandId = pending[0]!.commandId;
    const secondCommandId = pending[1]!.commandId;

    parts.commands.enqueue((_collectionId, envelope) => {
      expect(envelope.commandId).toBe(firstCommandId);
      return jsonResponse({
        contractVersion: 1,
        commandId: envelope.commandId,
        status: "conflict",
        code: "precondition_conflict",
        reason: "field_mismatch",
        stateRevision: 43,
        instanceEpoch: envelope.instanceEpoch,
        membershipId: envelope.membershipId,
        conflicts: [
          {
            recordType: "maintenanceEntry",
            recordId: first.recordId,
            field: "name",
            expected: "Conflicting entry",
            current: "Server entry",
            currentVersion: "ver_server_other",
          },
        ],
      });
    });
    parts.commands.enqueue((_collectionId, envelope) => {
      expect(envelope.commandId).toBe(secondCommandId);
      return jsonResponse(acceptedCreateResult(envelope));
    });

    await parts.client.flushWrites(COLLECTION_A);
    await parts.client.waitForIdle();

    expect(parts.commands.calls.map(call => call.envelope.commandId)).toEqual([firstCommandId, secondCommandId]);
    const viewAfter = await parts.client.getLocalView(COLLECTION_A);
    expect(viewAfter?.operations.find(operation => operation.commandId === firstCommandId)?.status).toBe("conflict");
    expect(viewAfter?.operations.find(operation => operation.commandId === secondCommandId)?.status).toBe("accepted");
    const conflictingEntry = viewAfter?.snapshot?.maintenanceEntries?.find(entry => entry.id === first.recordId);
    expect(conflictingEntry?.name).toBe("Conflicting entry");
    expect(conflictingEntry?.version).toBeUndefined();
    expect(viewAfter?.snapshot?.maintenanceEntries?.find(entry => entry.id === second.recordId)).toMatchObject({
      name: "Independent entry",
      version: "ver_server_entry_1",
    });
  });

  test("edits, marks completed and deletes a confirmed entry offline with addressed updates", async () => {
    const factory = new IDBFactory();
    const parts = await makeClient(factory);
    await prepareCollection(parts);
    const writes = harnessFor(parts.client);
    const entry = {
      id: MAINTENANCE_ID,
      itemID: ENTITY_ID,
      completedDate: "",
      scheduledDate: "2027-01-15",
      name: "Check battery",
      description: "",
      cost: "0",
    };

    const updated = await writes.updateEntry(entry, {
      completedDate: "",
      scheduledDate: "2027-01-15",
      name: "Check battery carefully",
      description: "",
      cost: "0",
    });
    expect(updated.kind).toBe("queued");
    let view = await parts.client.getLocalView(COLLECTION_A);
    expect(view?.snapshot?.maintenanceEntries?.find(item => item.id === MAINTENANCE_ID)?.name).toBe(
      "Check battery carefully"
    );
    expect(view?.operations.find(operation => operation.type === "maintenance.update")?.intent).toEqual({
      maintenanceId: MAINTENANCE_ID,
      set: { name: "Check battery carefully" },
      expected: { name: "Check battery" },
    });

    const completed = await writes.completeEntry(entry);
    expect(completed.kind).toBe("queued");
    view = await parts.client.getLocalView(COLLECTION_A);
    const completedEntry = view?.snapshot?.maintenanceEntries?.find(item => item.id === MAINTENANCE_ID);
    expect(completedEntry?.completedDate).toMatch(/^\d{4}-\d{2}-\d{2}$/);
    expect(completedEntry?.name).toBe("Check battery carefully");

    const deleted = await writes.deleteEntry(entry);
    expect(deleted.kind).toBe("queued");
    view = await parts.client.getLocalView(COLLECTION_A);
    expect(view?.snapshot?.maintenanceEntries?.some(item => item.id === MAINTENANCE_ID)).toBe(false);
    const deleteOperation = view?.operations.find(operation => operation.type === "maintenance.delete");
    expect(deleteOperation?.intent.expectedVersion).toEqual(
      expect.objectContaining({
        $bind: expect.objectContaining({
          records: "maintenanceEntries",
          recordId: MAINTENANCE_ID,
          field: "version",
        }),
      })
    );
  });

  test("uses the ordinary REST API when no write-prepared offline copy exists", async () => {
    const api = {
      items: {
        maintenance: {
          create: vi.fn(async () => ({
            data: { id: "server-id" },
            error: null,
          })),
        },
      },
      maintenance: {
        update: vi.fn(async () => ({
          data: { id: MAINTENANCE_ID },
          error: null,
        })),
        delete: vi.fn(async () => ({ data: undefined, error: null })),
      },
    };
    harness.api = api;
    const writes = harnessFor(null);

    const created = await writes.createEntry(ENTITY_ID, {
      completedDate: "",
      scheduledDate: "2027-03-01",
      name: "Online check",
      description: "",
      cost: "0",
    });
    expect(created).toMatchObject({
      kind: "online",
      result: { data: { id: "server-id" }, error: null },
    });
    expect(api.items.maintenance.create).toHaveBeenCalledWith(ENTITY_ID, {
      completedDate: "",
      scheduledDate: "2027-03-01",
      name: "Online check",
      description: "",
      cost: "0",
    });

    const updated = await writes.updateEntry(
      {
        id: MAINTENANCE_ID,
        itemID: ENTITY_ID,
        completedDate: "",
        scheduledDate: "2027-03-01",
        name: "Online check",
        description: "",
        cost: "0",
      },
      {
        completedDate: "",
        scheduledDate: "2027-03-01",
        name: "Online check edited",
        description: "",
        cost: "0",
      }
    );
    expect(updated.kind).toBe("online");
    expect(api.maintenance.update).toHaveBeenCalledWith(MAINTENANCE_ID, {
      completedDate: "",
      scheduledDate: "2027-03-01",
      name: "Online check edited",
      description: "",
      cost: "0",
    });

    const deleted = await writes.deleteEntry({
      id: MAINTENANCE_ID,
      itemID: ENTITY_ID,
      completedDate: "",
      scheduledDate: "2027-03-01",
      name: "Online check",
      description: "",
      cost: "0",
    });
    expect(deleted.kind).toBe("online");
    expect(api.maintenance.delete).toHaveBeenCalledWith(MAINTENANCE_ID);
  });
});
