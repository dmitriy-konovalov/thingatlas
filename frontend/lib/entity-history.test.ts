import { describe, expect, test } from "vitest";
import { HistoryKind, type EntityHistoryEvent } from "~~/lib/api/types/data-contracts";
import {
  groupHistoryEvents,
  historyAddressedField,
  historyCreatedDetails,
  historyFieldLabel,
  historyKindTranslationKey,
  historyMovedPayload,
  historyNumericValue,
  historyPlacementShowsParent,
  historySourceTranslationKey,
  historyUpdatedPayload,
  mergeHistoryEvents,
} from "./entity-history";

function event(
  id: string,
  revisionId: string,
  occurredAt: string,
  overrides: Partial<EntityHistoryEvent> = {}
): EntityHistoryEvent {
  return {
    id,
    revisionId,
    occurredAt,
    kind: HistoryKind.HistoryKindUpdated,
    source: "web",
    actor: { id: "user-1", name: "Alice", kind: "user" },
    payload: { changes: [] },
    ...overrides,
  } as EntityHistoryEvent;
}

describe("entity history feed helpers", () => {
  test("groups events by revision and keeps every event from a revision", () => {
    const events = [
      event("id-1", "rev-a", "2026-12-31T12:02:00Z", { kind: HistoryKind.HistoryKindUpdated }),
      event("id-2", "rev-b", "2026-12-31T12:01:00Z", { kind: HistoryKind.HistoryKindMoved }),
      event("id-3", "rev-a", "2026-12-31T12:02:00Z", { kind: HistoryKind.HistoryKindMoved }),
    ];

    const groups = groupHistoryEvents(events);

    expect(groups.map(group => group.revisionId)).toEqual(["rev-a", "rev-b"]);
    expect(groups[0]?.occurredAt).toBe("2026-12-31T12:02:00Z");
    expect(groups[0]?.events.map(item => item.id)).toEqual(["id-3", "id-1"]);
    expect(groups[1]?.events.map(item => item.id)).toEqual(["id-2"]);
  });

  test("merges pagination pages without losing events or splitting a revision", () => {
    const firstPage = [
      event("id-4", "rev-shared", "2026-12-31T12:04:00Z"),
      event("id-3", "rev-other", "2026-12-31T12:03:00Z"),
    ];
    const secondPage = [
      event("id-2", "rev-shared", "2026-12-31T12:04:00Z", { kind: HistoryKind.HistoryKindMoved }),
      event("id-1", "rev-old", "2026-12-31T12:00:00Z"),
    ];

    const merged = mergeHistoryEvents(firstPage, secondPage);
    expect(merged.map(item => item.id)).toEqual(["id-4", "id-2", "id-3", "id-1"]);

    const groups = groupHistoryEvents(merged);
    expect(groups.map(group => group.revisionId)).toEqual(["rev-shared", "rev-other", "rev-old"]);
    expect(groups[0]?.events.map(item => item.id)).toEqual(["id-4", "id-2"]);

    // Re-fetching an overlapping page does not duplicate events.
    const withOverlap = mergeHistoryEvents(merged, [secondPage[0]!, event("id-5", "rev-old", "2026-12-30T12:00:00Z")]);
    expect(withOverlap.map(item => item.id)).toEqual(["id-4", "id-2", "id-3", "id-1", "id-5"]);
  });

  test("orders events newest first even when pages arrive out of order", () => {
    const merged = mergeHistoryEvents(
      [event("id-a", "rev-a", "2026-12-30T12:00:00Z")],
      [event("id-b", "rev-b", "2026-12-31T12:00:00Z")]
    );

    expect(merged.map(item => item.id)).toEqual(["id-b", "id-a"]);
  });

  test("resolves localized field labels from standard keys and payload snapshots", () => {
    const translate = (key: string) => `t:${key}`;

    expect(historyFieldLabel("name", undefined, translate)).toBe("t:items.name");
    expect(historyFieldLabel("soldNotes", undefined, translate)).toBe("t:history.fields.sold_notes");
    expect(historyFieldLabel("customField:abc", "Serial", translate)).toBe("Serial");
    expect(historyFieldLabel("customField:abc", undefined, translate)).toBe("t:history.fields.custom_field");
    expect(historyFieldLabel("attachment:abc", "Photo", translate)).toBe("Photo");
    expect(historyFieldLabel("maintenance:abc", undefined, translate)).toBe("t:history.fields.maintenance");
    expect(historyFieldLabel("unknownKey", undefined, translate)).toBe("unknownKey");
  });

  test("maps history kinds and sources to localization keys", () => {
    expect(historyKindTranslationKey("moved")).toBe("history.kind.moved");
    expect(historyKindTranslationKey("duplicated")).toBe("history.kind.duplicated");
    expect(historySourceTranslationKey("app")).toBe("history.source.app");
    expect(historySourceTranslationKey("offline")).toBe("history.source.app");
    expect(historySourceTranslationKey("system")).toBe("history.source.system");
    expect(historyKindTranslationKey("unexpected")).toBe("global.unknown");
    expect(historySourceTranslationKey("unexpected")).toBe("global.unknown");
  });

  test("parses moved payloads defensively", () => {
    const payload = historyMovedPayload(
      event("id-1", "rev-1", "2026-12-31T12:00:00Z", {
        kind: HistoryKind.HistoryKindMoved,
        payload: {
          from: {
            location: null,
            parent: null,
          },
          to: {
            location: { id: "loc-1", name: "Attic" },
            parent: { id: "loc-1", name: "Attic" },
          },
          implicit: true,
          causeEventId: "event-1",
          causeEntity: { id: "loc-2", name: "Basement" },
        },
      })
    );

    expect(payload.from).toEqual({ location: null, parent: null });
    expect(payload.to.location?.name).toBe("Attic");
    expect(payload.to.parent?.name).toBe("Attic");
    expect(payload.implicit).toBe(true);
    expect(payload.causeEventId).toBe("event-1");
    expect(payload.causeEntity?.name).toBe("Basement");

    const malformed = historyMovedPayload(
      event("id-2", "rev-2", "2026-12-31T12:00:00Z", {
        kind: HistoryKind.HistoryKindMoved,
        payload: { from: "bad", to: null },
      })
    );
    expect(malformed.from).toEqual({ location: null, parent: null });
    expect(malformed.to).toEqual({ location: null, parent: null });
    expect(malformed.implicit).toBe(false);
  });

  test("parses updated payloads defensively", () => {
    const updated = historyUpdatedPayload(
      event("id-1", "rev-1", "2026-12-31T12:00:00Z", {
        kind: HistoryKind.HistoryKindUpdated,
        payload: {
          changes: [
            { key: "name", old: "Chair", new: "Armchair" },
            { key: "customField:field-1", label: "Serial", old: null, new: "SN-001" },
            { key: "", old: "ignored", new: "ignored" },
            "not-a-change",
          ],
        },
      })
    );
    expect(updated.changes).toEqual([
      { key: "name", label: undefined, old: "Chair", new: "Armchair" },
      { key: "customField:field-1", label: "Serial", old: null, new: "SN-001" },
    ]);
  });

  test("shows the parent row unless location and parent point to the same entity", () => {
    const attic = { id: "loc-1", name: "Attic" };

    expect(historyPlacementShowsParent({ location: attic, parent: attic })).toBe(false);
    expect(historyPlacementShowsParent({ location: attic, parent: { ...attic } })).toBe(false);
    expect(historyPlacementShowsParent({ location: attic, parent: { id: "loc-1", name: "Renamed" } })).toBe(false);
    expect(historyPlacementShowsParent({ location: attic, parent: { id: "loc-2", name: "Attic" } })).toBe(true);
    expect(historyPlacementShowsParent({ location: attic, parent: null })).toBe(true);
    expect(historyPlacementShowsParent({ location: null, parent: attic })).toBe(true);
    expect(historyPlacementShowsParent({ location: null, parent: null })).toBe(true);
  });

  test("extracts created placement rows and recognizes addressed fields", () => {
    const details = historyCreatedDetails(
      event("id-1", "rev-1", "2026-12-31T12:00:00Z", {
        kind: HistoryKind.HistoryKindCreated,
        payload: {
          location: null,
          parent: { id: "loc-1", name: "Attic" },
          sourceEntity: { id: "item-1", name: "Old chair" },
        },
      })
    );
    expect(details).toEqual([
      { key: "location", ref: null },
      { key: "parent", ref: { id: "loc-1", name: "Attic" } },
      { key: "sourceEntity", ref: { id: "item-1", name: "Old chair" } },
    ]);

    const bare = historyCreatedDetails(
      event("id-3", "rev-3", "2026-12-31T12:00:00Z", { kind: HistoryKind.HistoryKindCreated, payload: {} })
    );
    expect(bare).toEqual([]);

    expect(historyAddressedField("customField:abc")).toBe("customField");
    expect(historyAddressedField("attachment:abc")).toBe("attachment");
    expect(historyAddressedField("maintenance:abc")).toBe("maintenance");
    expect(historyAddressedField("name")).toBeNull();

    expect(historyNumericValue(12.5)).toBe(12.5);
    expect(historyNumericValue("12.5")).toBe("12.5");
    expect(historyNumericValue("not a number")).toBeNull();
    expect(historyNumericValue(null)).toBeNull();
  });

  test("omits the created parent row when it duplicates the storage location", () => {
    const attic = { id: "loc-1", name: "Attic" };
    const shelf = { id: "loc-2", name: "Shelf" };
    const source = { id: "item-1", name: "Old chair" };
    const detailsFor = (kind: HistoryKind, payload: Record<string, unknown>) =>
      historyCreatedDetails(event(`id-${kind}`, `rev-${kind}`, "2026-12-31T12:00:00Z", { kind, payload }));

    for (const kind of [
      HistoryKind.HistoryKindCreated,
      HistoryKind.HistoryKindImported,
      HistoryKind.HistoryKindDuplicated,
    ]) {
      expect(detailsFor(kind, { location: attic, parent: attic })).toEqual([{ key: "location", ref: attic }]);
      expect(detailsFor(kind, { location: attic, parent: attic, sourceEntity: source })).toEqual([
        { key: "location", ref: attic },
        { key: "sourceEntity", ref: source },
      ]);
      expect(detailsFor(kind, { location: attic, parent: shelf, sourceEntity: source })).toEqual([
        { key: "location", ref: attic },
        { key: "parent", ref: shelf },
        { key: "sourceEntity", ref: source },
      ]);
    }

    expect(detailsFor(HistoryKind.HistoryKindCreated, { location: null, parent: null })).toEqual([
      { key: "location", ref: null },
      { key: "parent", ref: null },
    ]);
    expect(detailsFor(HistoryKind.HistoryKindCreated, { parent: shelf })).toEqual([{ key: "parent", ref: shelf }]);
  });
});
