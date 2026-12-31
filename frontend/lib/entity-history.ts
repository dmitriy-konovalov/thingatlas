import type { EntityHistoryEvent, HistoryKind, HistorySource } from "~~/lib/api/types/data-contracts";

export const HISTORY_FILTERS = ["all", "movement", "change"] as const;
export type HistoryFilter = (typeof HISTORY_FILTERS)[number];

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

export type HistoryCreatedPayload = {
  location?: HistoryNamedRef | null;
  parent?: HistoryNamedRef | null;
  sourceEntity?: HistoryNamedRef;
};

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
  offline: "history.source.offline",
  import: "history.source.import",
  system: "history.source.system",
};

export function historyKindTranslationKey(kind: string): string {
  return HISTORY_KIND_KEYS[kind as HistoryKind] ?? "global.unknown";
}

export function historySourceTranslationKey(source: string): string {
  return HISTORY_SOURCE_KEYS[source as HistorySource] ?? "global.unknown";
}

export function historyFieldTranslationKey(key: string): string | null {
  const standard = HISTORY_STANDARD_FIELD_KEYS[key];
  if (standard) {
    return standard;
  }
  if (key.startsWith("customField:")) {
    return "history.fields.custom_field";
  }
  if (key.startsWith("attachment:")) {
    return "history.fields.attachment";
  }
  if (key.startsWith("maintenance:")) {
    return "history.fields.maintenance";
  }
  return null;
}

export function historyFieldLabel(key: string, label: string | undefined, translate: (key: string) => string): string {
  if (label && label.trim() !== "") {
    return label;
  }
  const translationKey = historyFieldTranslationKey(key);
  return translationKey ? translate(translationKey) : key;
}

function isRecord(value: unknown): value is Record<string, unknown> {
  return typeof value === "object" && value !== null && !Array.isArray(value);
}

export function historyNamedRef(value: unknown): HistoryNamedRef | null {
  if (!isRecord(value) || typeof value.id !== "string" || typeof value.name !== "string") {
    return null;
  }
  return { id: value.id, name: value.name };
}

export function historyPlacement(value: unknown): HistoryPlacement {
  if (!isRecord(value)) {
    return { location: null, parent: null };
  }
  return {
    location: historyNamedRef(value.location),
    parent: historyNamedRef(value.parent),
  };
}

export function historyMovedPayload(event: EntityHistoryEvent): HistoryMovedPayload {
  const payload = isRecord(event.payload) ? event.payload : {};
  return {
    from: historyPlacement(payload.from),
    to: historyPlacement(payload.to),
    implicit: payload.implicit === true,
    causeEventId: typeof payload.causeEventId === "string" ? payload.causeEventId : undefined,
    causeEntity: historyNamedRef(payload.causeEntity) ?? undefined,
  };
}

export function historyUpdatedPayload(event: EntityHistoryEvent): HistoryUpdatedPayload {
  const payload = isRecord(event.payload) ? event.payload : {};
  const changes = Array.isArray(payload.changes) ? payload.changes : [];
  return {
    changes: changes.flatMap(change => {
      if (!isRecord(change) || typeof change.key !== "string" || change.key.trim() === "") {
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

export function historyCreatedPayload(event: EntityHistoryEvent): HistoryCreatedPayload {
  const payload = isRecord(event.payload) ? event.payload : {};
  const result: HistoryCreatedPayload = {};
  if ("location" in payload) {
    result.location = historyNamedRef(payload.location);
  }
  if ("parent" in payload) {
    result.parent = historyNamedRef(payload.parent);
  }
  const sourceEntity = historyNamedRef(payload.sourceEntity);
  if (sourceEntity) {
    result.sourceEntity = sourceEntity;
  }
  return result;
}

export function compareHistoryEvents(left: EntityHistoryEvent, right: EntityHistoryEvent): number {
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
