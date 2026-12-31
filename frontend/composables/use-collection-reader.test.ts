import { IDBFactory } from "fake-indexeddb";
import { ref } from "vue";
import { afterEach, describe, expect, test, vi } from "vitest";
import { jsonResponse } from "../test/support/offline-fixtures";
import { TestOfflineCommandSource, TestOfflineSnapshotSource } from "../test/support/offline-test-source";
import { loadOfflineWriteExamples, writePreparedSnapshotFixture } from "../test/support/offline-write-fixtures";
import { createOfflineSyncClient, type OfflineSyncClient } from "~~/lib/offline/client";
import type { OfflineCollectionState } from "~~/lib/offline/types";
import type { OfflineWriteSnapshot } from "~~/lib/offline/write-queue";
import { useCollectionReader } from "./use-collection-reader";

const examples = loadOfflineWriteExamples();
const INSTANCE_ID = "https://atlas.example.com";
const USER_A = examples.ids.principalId!;
const COLLECTION_A = examples.ids.collectionId!;
const COLLECTION_B = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";
const ENTITY_ID = examples.ids.itemDrill!;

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

function snapshotFor(collectionId: string, entityName: string): OfflineWriteSnapshot {
  const snapshot = writePreparedSnapshotFixture();
  snapshot.collectionId = collectionId;
  snapshot.collection.id = collectionId;
  snapshot.snapshotVersion = `snap_${collectionId.slice(0, 4)}_1`;
  snapshot.entities.find(entity => entity.id === ENTITY_ID)!.name = entityName;
  return snapshot;
}

function updateDraft(commandId: string, name: string) {
  return {
    commandId,
    type: "entity.update",
    intent: {
      entityId: ENTITY_ID,
      scalars: { set: { name }, expected: { name: "B drill" } },
    },
    localEffect: { kind: "entity.update", entityId: ENTITY_ID, set: { name } },
  };
}

describe("useCollectionReader history", () => {
  test("reads online history through the typed API client with filter and cursor", async () => {
    const page = {
      items: [
        {
          id: "event-1",
          revisionId: "revision-1",
          occurredAt: "2026-12-31T12:00:00Z",
          kind: "updated",
          source: "web",
          actor: { id: "user-1", name: "Alice", kind: "user" },
          payload: { changes: [{ key: "name", old: "Chair", new: "Armchair" }] },
        },
      ],
      nextCursor: "next-cursor",
    };
    const historyGet = vi.fn(async () => ({ status: 200, error: false, data: page }));
    harness.preferences = ref({ collectionId: COLLECTION_A });
    harness.offline = {
      state: ref({
        collectionId: COLLECTION_A,
        principalActive: true,
        saved: true,
        readAvailable: true,
        writePrepared: false,
        status: "online",
      } as OfflineCollectionState),
      activeCollectionId: ref<string | null>(COLLECTION_A),
      unavailableCollectionId: ref<string | null>(null),
      isReadOnly: ref(false),
      getClient: () => null,
    };
    harness.api = { items: { history: { get: historyGet } } };

    const reader = useCollectionReader();
    const result = await reader.history.get(ENTITY_ID, { kind: "movement", limit: 20, cursor: "cursor-1" });

    expect(historyGet).toHaveBeenCalledWith(ENTITY_ID, { kind: "movement", limit: 20, cursor: "cursor-1" });
    expect(result).toEqual({ status: 200, error: false, data: page });
  });
});

describe("useCollectionReader local write view", () => {
  test("reads cards, search and tree from local edits before confirmation and switches active collection", async () => {
    const factory = new IDBFactory();
    const snapshots = new TestOfflineSnapshotSource();
    const commands = new TestOfflineCommandSource();
    const client = createOfflineSyncClient({
      instanceId: INSTANCE_ID,
      principalId: USER_A,
      source: snapshots,
      commandSource: commands,
      indexedDB: factory,
      now: () => new Date("2026-12-21T12:00:00Z"),
      autoSync: false,
    });
    clients.push(client);
    await client.open();
    snapshots.enqueue(jsonResponse(snapshotFor(COLLECTION_A, "Cordless drill")));
    expect(await client.saveCollection(COLLECTION_A)).toMatchObject({ kind: "confirmed", applied: true });
    snapshots.enqueue(jsonResponse(snapshotFor(COLLECTION_B, "B drill")));
    expect(await client.saveCollection(COLLECTION_B)).toMatchObject({ kind: "confirmed", applied: true });
    await client.waitForIdle();

    const state = ref<OfflineCollectionState | null>(await client.getState(COLLECTION_A));
    const activeCollectionId = ref<string | null>(COLLECTION_A);
    const isReadOnly = ref(false);
    const preferences = ref<{ collectionId: string | null }>({ collectionId: COLLECTION_A });
    const failingApi = new Proxy(
      {},
      {
        get: () => {
          throw new Error("online REST reader must not be used for a write-prepared copy");
        },
      }
    );
    harness.api = failingApi;
    harness.preferences = preferences;
    harness.offline = {
      state,
      activeCollectionId,
      unavailableCollectionId: ref<string | null>(null),
      isReadOnly,
      getClient: () => client,
    };

    const firstCommand = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6fa1";
    expect((await client.saveOperation(COLLECTION_A, updateDraft(firstCommand, "Local drill name"))).saved).toBe(true);
    state.value = await client.getState(COLLECTION_A);
    const reader = useCollectionReader();
    expect(reader.getMode()).toBe("local");

    const card = await reader.items.get(ENTITY_ID);
    expect(card.error).toBe(false);
    expect(card.data.name).toBe("Local drill name");
    const list = await reader.items.getAll({ q: "Local drill" });
    expect(list.data.items.map(item => item.name)).toContain("Local drill name");
    const tree = await reader.items.getTree({ withItems: true });
    expect(JSON.stringify(tree.data)).toContain("Local drill name");

    // A second local save invalidates the cached reader even though snapshotVersion is unchanged.
    const secondCommand = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6fa2";
    expect((await client.saveOperation(COLLECTION_A, updateDraft(secondCommand, "Second local name"))).saved).toBe(
      true
    );
    state.value = await client.getState(COLLECTION_A);
    expect((await reader.items.get(ENTITY_ID)).data.name).toBe("Second local name");
    expect((await reader.items.getAll({ q: "Second local" })).data.items.map(item => item.name)).toContain(
      "Second local name"
    );

    // Switching the active collection resolves that collection's own local snapshot, not A's edit.
    activeCollectionId.value = COLLECTION_B;
    preferences.value.collectionId = COLLECTION_B;
    state.value = await client.getState(COLLECTION_B);
    expect(reader.getMode()).toBe("local");
    expect((await reader.items.get(ENTITY_ID)).data.name).toBe("B drill");
    expect((await reader.items.getAll({ q: "Second local" })).data.items).toHaveLength(0);
    expect(JSON.stringify((await reader.items.getTree({ withItems: true })).data)).not.toContain("Second local name");

    // A hidden copy reads as unavailable instead of falling back to another collection or REST.
    activeCollectionId.value = COLLECTION_A;
    preferences.value.collectionId = COLLECTION_A;
    state.value = {
      ...(await client.getState(COLLECTION_A)),
      visibility: "hidden",
      readAvailable: false,
    };
    expect(reader.getMode()).toBe("unavailable");
    expect(await reader.items.get(ENTITY_ID)).toMatchObject({ error: true, status: 503 });
  });
});
