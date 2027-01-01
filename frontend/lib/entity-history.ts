import type { EntityHistoryEvent, HistoryKind, HistorySource } from "~~/lib/api/types/data-contracts";
import { HISTORY_FILTERS, type HistoryFilter } from "~~/lib/api/types/non-generated";

export { HISTORY_FILTERS, type HistoryFilter };

export type HistoryNamedRef = {
  id: string;
  name: string;
};

export type HistoryPlacement = {
  location: HistoryNamedRef | null;
  parent: HistoryNamedRef | null;
};

export type HistoryChange = {
  key: string;
  label?: string;
  old: unknown;
  new: unknown;
};

export type HistoryMovedPayload = {
  from: HistoryPlacement;
  to: HistoryPlacement;
  implicit: boolean;
  causeEventId?: string;
  causeEntity?: HistoryNamedRef;
};

export type HistoryUpdatedPayload = {
  changes: HistoryChange[];
};

export type HistoryCreatedDetail = {
  key: "location" | "parent" | "sourceEntity";
  ref: HistoryNamedRef | null;
};

export type HistoryAddressedField = "customField" | "attachment" | "maintenance";

export type HistoryGroup = {
  revisionId: string;
  occurredAt: string;
  events: EntityHistoryEvent[];
};

export const HISTORY_STANDARD_FIELD_KEYS: Record<string, string> = {
  name: "items.name",
  description: "items.description",
  notes: "items.notes",
  manufacturer: "items.manufacturer",
  modelNumber: "items.model_number",
  serialNumber: "items.serial_number",
  warrantyDetails: "items.warranty_details",
  purchaseFrom: "items.purchased_from",
  soldTo: "items.sold_to",
  soldNotes: "history.fields.sold_notes",
  assetId: "items.asset_id",
  warrantyExpires: "items.warranty_expires",
  purchaseDate: "items.purchase_date",
  soldDate: "items.sold_at",
  archived: "items.archived",
  insured: "items.insured",
  lifetimeWarranty: "items.lifetime_warranty",
  purchasePrice: "items.purchase_price",
  soldPrice: "items.sold_price",
  quantity: "items.quantity",
  entityTypeId: "global.entity_type",
  tags: "global.tags",
};

export const HISTORY_DATE_FIELDS = new Set(["warrantyExpires", "purchaseDate", "soldDate"]);
export const HISTORY_PRICE_FIELDS = new Set(["purchasePrice", "soldPrice"]);

const HISTORY_KIND_KEYS: Record<HistoryKind, string> = {
  created: "history.kind.created",
  moved: "history.kind.moved",
  updated: "history.kind.updated",
  imported: "history.kind.imported",
  duplicated: "history.kind.duplicated",
};

const HISTORY_SOURCE_KEYS: Record<HistorySource, string> = {
  web: "history.source.web",
  api: "history.source.api",
  mcp: "history.source.mcp",
  app: "history.source.app",
  import: "history.source.import",
  system: "history.source.system",
};

/** Maps the retired offline source from older data to the current app source. */
export function normalizeHistorySource(source: string): string {
  return source === "offline" ? "app" : source;
}

const HISTORY_ADDRESSED_FIELDS: HistoryAddressedField[] = ["customField", "attachment", "maintenance"];

export function historyKindTranslationKey(kind: string): string {
  return HISTORY_KIND_KEYS[kind as HistoryKind] ?? "global.unknown";
}

export function historySourceTranslationKey(source: string): string {
  return HISTORY_SOURCE_KEYS[normalizeHistorySource(source) as HistorySource] ?? "global.unknown";
}

export function historyAddressedField(key: string): HistoryAddressedField | null {
  for (const field of HISTORY_ADDRESSED_FIELDS) {
    if (key.startsWith(`${field}:`)) {
      return field;
    }
  }
  return null;
}

export function historyFieldTranslationKey(key: string): string | null {
  const standard = HISTORY_STANDARD_FIELD_KEYS[key];
  if (standard) {
    return standard;
  }
  switch (historyAddressedField(key)) {
    case "customField":
      return "history.fields.custom_field";
    case "attachment":
      return "history.fields.attachment";
    case "maintenance":
      return "history.fields.maintenance";
    default:
      return null;
  }
}

export function historyFieldLabel(key: string, label: string | undefined, translate: (key: string) => string): string {
  if (label && label.trim() !== "") {
    return label;
  }
  const translationKey = historyFieldTranslationKey(key);
  return translationKey ? translate(translationKey) : key;
}

export function historyIsRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function historyNumericValue(value: unknown): string | number | null {
  if (typeof value === "number" && Number.isFinite(value)) {
    return value;
  }
  if (typeof value === "string" && value.trim() !== "" && Number.isFinite(Number(value))) {
    return value;
  }
  return null;
}

function historyNamedRef(value: unknown): HistoryNamedRef | null {
  if (!historyIsRecord(value) || typeof value.id !== "string" || typeof value.name !== "string") {
    return null;
  }
  return { id: value.id, name: value.name };
}

function historyPlacement(value: unknown): HistoryPlacement {
  if (!historyIsRecord(value)) {
    return { location: null, parent: null };
  }
  return {
    location: historyNamedRef(value.location),
    parent: historyNamedRef(value.parent),
  };
}

function sameHistoryNamedEntityId(left: HistoryNamedRef | null, right: HistoryNamedRef | null): boolean {
  return left !== null && right !== null && left.id === right.id;
}

/**
 * A parent row duplicates the storage location row when both snapshots point
 * to the same entity. Keep the parent row when the entity ids differ or either
 * ref is unset.
 */
export function historyPlacementShowsParent(placement: HistoryPlacement): boolean {
  return !sameHistoryNamedEntityId(placement.location, placement.parent);
}

export function historyMovedPayload(event: EntityHistoryEvent): HistoryMovedPayload {
  const payload = historyIsRecord(event.payload) ? event.payload : {};
  return {
    from: historyPlacement(payload.from),
    to: historyPlacement(payload.to),
    implicit: payload.implicit === true,
    causeEventId: typeof payload.causeEventId === "string" ? payload.causeEventId : undefined,
    causeEntity: historyNamedRef(payload.causeEntity) ?? undefined,
  };
}

export function historyUpdatedPayload(event: EntityHistoryEvent): HistoryUpdatedPayload {
  const payload = historyIsRecord(event.payload) ? event.payload : {};
  const changes = Array.isArray(payload.changes) ? payload.changes : [];
  return {
    changes: changes.flatMap(change => {
      if (!historyIsRecord(change) || typeof change.key !== "string" || change.key.trim() === "") {
        return [];
      }
      const label = typeof change.label === "string" && change.label.trim() !== "" ? change.label : undefined;
      return [
        {
          key: change.key,
          label,
          old: change.old,
          new: change.new,
        },
      ];
    }),
  };
}

export function historyCreatedDetails(event: EntityHistoryEvent): HistoryCreatedDetail[] {
  const payload = historyIsRecord(event.payload) ? event.payload : {};
  const details: HistoryCreatedDetail[] = [];
  const hasLocation = "location" in payload;
  const location = historyNamedRef(payload.location);
  if (hasLocation) {
    details.push({ key: "location", ref: location });
  }
  if ("parent" in payload) {
    const parent = historyNamedRef(payload.parent);
    if (historyPlacementShowsParent({ location, parent })) {
      details.push({ key: "parent", ref: parent });
    }
  }
  const sourceEntity = historyNamedRef(payload.sourceEntity);
  if (sourceEntity) {
    details.push({ key: "sourceEntity", ref: sourceEntity });
  }
  return details;
}

function compareHistoryEvents(left: EntityHistoryEvent, right: EntityHistoryEvent): number {
  const leftTime = Date.parse(left.occurredAt);
  const rightTime = Date.parse(right.occurredAt);
  const leftValue = Number.isFinite(leftTime) ? leftTime : 0;
  const rightValue = Number.isFinite(rightTime) ? rightTime : 0;
  if (leftValue !== rightValue) {
    return rightValue - leftValue;
  }
  if (left.id === right.id) {
    return 0;
  }
  return left.id < right.id ? 1 : -1;
}

/**
 * Appends a page of history events without duplicating events across pages and
 * keeps the feed newest first. A revision can span two pages; every event stays
 * available so grouping can merge it back into one action.
 */
export function mergeHistoryEvents(
  current: EntityHistoryEvent[],
  incoming: EntityHistoryEvent[]
): EntityHistoryEvent[] {
  const byId = new Map<string, EntityHistoryEvent>();
  for (const event of current) {
    byId.set(event.id, event);
  }
  for (const event of incoming) {
    if (!byId.has(event.id)) {
      byId.set(event.id, event);
    }
  }
  return [...byId.values()].sort(compareHistoryEvents);
}

/**
 * Groups events produced by one action into a single feed entry. Events with
 * the same revisionId merge even when they arrived on different pages.
 */
export function groupHistoryEvents(events: EntityHistoryEvent[]): HistoryGroup[] {
  const groups = new Map<string, HistoryGroup>();
  for (const event of mergeHistoryEvents([], events)) {
    let group = groups.get(event.revisionId);
    if (!group) {
      group = {
        revisionId: event.revisionId,
        occurredAt: event.occurredAt,
        events: [],
      };
      groups.set(event.revisionId, group);
    }
    group.events.push(event);
  }
  return [...groups.values()];
}
