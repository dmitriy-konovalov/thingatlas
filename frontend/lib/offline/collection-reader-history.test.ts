import { describe, expect, test } from "vitest";
import { COLLECTION_A, ENTITY_ID, makeSnapshot } from "../../test/support/offline-fixtures";
import { createOfflineCollectionReader } from "./collection-reader";
import { OfflineQueryError } from "./search";
import { validateSnapshot } from "./snapshot-validation";
import type { OfflineSnapshotHistoryEvent, OfflineSnapshotV1 } from "./types";

const OTHER_ENTITY_ID = "99999999-9999-4999-8999-999999999999";

const MOVED_PAYLOAD = {
  from: { location: null, parent: null },
  to: {
    location: { id: "88888888-8888-4888-8888-888888888888", name: "Attic" },
    parent: { id: "88888888-8888-4888-8888-888888888888", name: "Attic" },
  },
};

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
    source: "web",
    actor: { id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", name: "Alice", kind: "user" },
    payload: { changes: [{ key: "name", old: "Old", new: id }] },
    ...overrides,
  };
}

function historySnapshot(history: OfflineSnapshotHistoryEvent[], truncated = false): OfflineSnapshotV1 {
  const base = makeSnapshot(COLLECTION_A, "snap_history");
  const template = base.entities[0]!;
  base.entities.push({
    ...structuredClone(template),
    id: OTHER_ENTITY_ID,
    assetId: "000-002",
    name: "Other entity",
    fields: [],
    attachments: [],
    tagIds: [],
  });
  return validateSnapshot(
    {
      ...base,
      history,
      historyWindow: { months: 12, maxPerEntity: 100, maxTotal: 20000, truncated },
    },
    COLLECTION_A
  );
}

describe("OfflineCollectionReader entity history", () => {
  test("filters by kind, sorts occurredAt DESC then id DESC and maps REST event shapes", () => {
    const reader = createOfflineCollectionReader(
      historySnapshot(
        [
          historyEvent("event-1", "2026-12-20T10:00:00Z", {
            kind: "moved",
            source: "web",
            payload: MOVED_PAYLOAD,
          }),
          historyEvent("event-a", "2026-12-21T10:00:00Z", { kind: "updated", source: "app" }),
          historyEvent("event-b", "2026-12-21T10:00:00Z", {
            kind: "moved",
            source: "api",
            payload: MOVED_PAYLOAD,
          }),
          historyEvent("event-4", "2026-12-21T10:00:00.500Z", {
            kind: "created",
            source: "import",
            payload: { location: null, parent: null },
          }),
          historyEvent("event-other", "2026-12-22T10:00:00Z", {
            entityId: OTHER_ENTITY_ID,
            kind: "moved",
            actor: { name: "System", kind: "system" },
            payload: MOVED_PAYLOAD,
          }),
        ],
        true
      )
    );

    expect(reader.hasHistory()).toBe(true);
    expect(reader.getHistoryWindow()).toEqual({
      months: 12,
      maxPerEntity: 100,
      maxTotal: 20000,
      truncated: true,
    });

    const all = reader.getEntityHistory(ENTITY_ID);
    expect(all.items.map(event => event.id)).toEqual(["event-4", "event-b", "event-a", "event-1"]);
    expect(all.nextCursor).toBeNull();
    expect(all.items[0]).toEqual({
      id: "event-4",
      revisionId: "revision-event-4",
      occurredAt: "2026-12-21T10:00:00.500Z",
      kind: "created",
      source: "import",
      actor: { id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", name: "Alice", kind: "user" },
      payload: { location: null, parent: null },
    });
    expect(Object.hasOwn(all.items[0]!, "entityId")).toBe(false);

    expect(reader.getEntityHistory(ENTITY_ID, { kind: "movement" }).items.map(event => event.id)).toEqual([
      "event-b",
      "event-1",
    ]);
    expect(reader.getEntityHistory(ENTITY_ID, { kind: "change" }).items.map(event => event.id)).toEqual([
      "event-4",
      "event-a",
    ]);

    const other = reader.getEntityHistory(OTHER_ENTITY_ID);
    expect(other.items).toHaveLength(1);
    expect(other.items[0]?.actor).toEqual({ name: "System", kind: "system" });
  });

  test("paginates with an opaque cursor and limit without gaps or duplicates", () => {
    const events = ["e1", "e2", "e3", "e4", "e5"].map(id => historyEvent(id, "2026-12-21T10:00:00Z"));
    const reader = createOfflineCollectionReader(historySnapshot(events));

    const first = reader.getEntityHistory(ENTITY_ID, { limit: 2 });
    expect(first.items.map(event => event.id)).toEqual(["e5", "e4"]);
    expect(first.nextCursor).toBeTruthy();

    const second = reader.getEntityHistory(ENTITY_ID, { limit: 2, cursor: first.nextCursor ?? undefined });
    expect(second.items.map(event => event.id)).toEqual(["e3", "e2"]);
    expect(second.nextCursor).toBeTruthy();

    const third = reader.getEntityHistory(ENTITY_ID, { limit: 2, cursor: second.nextCursor ?? undefined });
    expect(third.items.map(event => event.id)).toEqual(["e1"]);
    expect(third.nextCursor).toBeNull();
  });

  test("accepts the REST cursor format and pages past equal timestamps by id", () => {
    const cursorId = "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e04";
    const serverCursor = "MjAyNi0xMi0zMVQxMjowMDowMFp8MDE5M2Y0YzItOGE3Yi03YzNkLTllMWYtMmEzYjRjNWQ2ZTA0";
    const reader = createOfflineCollectionReader(
      historySnapshot([
        historyEvent(cursorId, "2026-12-31T12:00:00Z"),
        historyEvent("0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e03", "2026-12-31T12:00:00Z"),
        historyEvent("0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e05", "2026-12-31T12:00:00Z"),
        historyEvent("0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e02", "2026-12-31T11:00:00Z"),
      ])
    );

    const page = reader.getEntityHistory(ENTITY_ID, { cursor: serverCursor });
    expect(page.items.map(event => event.id)).toEqual([
      "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e03",
      "0193f4c2-8a7b-7c3d-9e1f-2a3b4c5d6e02",
    ]);
    expect(page.nextCursor).toBeNull();
  });

  test("rejects invalid filters, limits and cursors", () => {
    const reader = createOfflineCollectionReader(historySnapshot([historyEvent("e1", "2026-12-21T10:00:00Z")]));

    expect(() => reader.getEntityHistory(ENTITY_ID, { kind: "other" as never })).toThrowError(OfflineQueryError);
    expect(() => reader.getEntityHistory(ENTITY_ID, { kind: "other" as never })).toThrowError(/filter/);
    for (const limit of [0, 201, 1.5]) {
      expect(() => reader.getEntityHistory(ENTITY_ID, { limit })).toThrowError(OfflineQueryError);
      expect(() => reader.getEntityHistory(ENTITY_ID, { limit })).toThrowError(/limit/);
    }
    for (const cursor of ["not-base64!", "abc", "bm90LWEtY3Vyc29y"]) {
      expect(() => reader.getEntityHistory(ENTITY_ID, { cursor })).toThrowError(OfflineQueryError);
      expect(() => reader.getEntityHistory(ENTITY_ID, { cursor })).toThrowError(/cursor/);
    }
  });

  test("maps the retired offline source in older snapshots to app", () => {
    const base = makeSnapshot(COLLECTION_A, "snap_legacy_source");
    const legacy = validateSnapshot(
      {
        ...base,
        history: [
          {
            entityId: ENTITY_ID,
            id: "event-legacy",
            revisionId: "revision-legacy",
            occurredAt: "2026-12-21T10:00:00Z",
            kind: "updated",
            source: "offline",
            actor: { id: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", name: "Alice", kind: "user" },
            payload: { changes: [{ key: "name", old: "Old", new: "New" }] },
          },
        ],
      },
      COLLECTION_A
    );

    expect(legacy.history?.[0]?.source).toBe("app");
    const reader = createOfflineCollectionReader(legacy);
    expect(reader.getEntityHistory(ENTITY_ID).items[0]?.source).toBe("app");
  });

  test("normalizes old snapshots without history to an empty history and default window", () => {
    const oldReader = createOfflineCollectionReader(
      validateSnapshot(makeSnapshot(COLLECTION_A, "snap_old"), COLLECTION_A),
      false
    );
    expect(oldReader.hasHistory()).toBe(false);
    expect(oldReader.getHistoryWindow()).toEqual({
      months: 12,
      maxPerEntity: 100,
      maxTotal: 20000,
      truncated: false,
    });
    expect(oldReader.getEntityHistory(ENTITY_ID)).toEqual({ items: [], nextCursor: null });

    const emptyReader = createOfflineCollectionReader(
      validateSnapshot({ ...makeSnapshot(COLLECTION_A, "snap_empty"), history: [] }, COLLECTION_A),
      true
    );
    expect(emptyReader.hasHistory()).toBe(true);
    expect(emptyReader.getEntityHistory(ENTITY_ID)).toEqual({ items: [], nextCursor: null });
  });

  test("returns an empty page for an entity without events and 404 for a missing entity", () => {
    const reader = createOfflineCollectionReader(
      historySnapshot([historyEvent("e1", "2026-12-21T10:00:00Z", { entityId: OTHER_ENTITY_ID })])
    );
    expect(reader.getEntityHistory(ENTITY_ID)).toEqual({ items: [], nextCursor: null });
    expect(() => reader.getEntityHistory("unknown-entity")).toThrowError(OfflineQueryError);
    try {
      reader.getEntityHistory("unknown-entity");
    } catch (error) {
      expect(error).toBeInstanceOf(OfflineQueryError);
      expect((error as OfflineQueryError).status).toBe(404);
    }
  });
});
