import { createUuid } from "../api/idempotency";
import type { OfflineSnapshotField } from "./types";
import {
  isOfflineEntityCreationOperation,
  type OfflineLocalEffect,
  type OfflineOperationDraft,
  type OfflineWriteEntity,
  type StoredOfflineOperation,
} from "./write-queue";

export { createUuid };

/**
 * Pure command builders for the offline item and location forms (#246).
 *
 * Forms call these builders and save the returned draft through
 * submitCollectionWrite/saveOperation. Attachments (#254) and extra card/edit
 * actions (#253) can reuse the same write interface and status tracking
 * without rewriting the field editors.
 */

export const OFFLINE_ENTITY_SCALAR_KEYS = [
  "name",
  "description",
  "notes",
  "quantity",
  "insured",
  "archived",
  "serialNumber",
  "modelNumber",
  "manufacturer",
  "purchaseDate",
  "purchaseFrom",
  "purchasePrice",
  "soldDate",
  "soldTo",
  "soldPrice",
  "soldNotes",
  "lifetimeWarranty",
  "warrantyExpires",
  "warrantyDetails",
  "assetId",
] as const;

export type OfflineEntityScalarKey = (typeof OFFLINE_ENTITY_SCALAR_KEYS)[number];

export type OfflineEntityScalarValues = Pick<OfflineWriteEntity, OfflineEntityScalarKey>;

export type OfflineEntityFieldInput = Partial<Omit<OfflineSnapshotField, "id">> & {
  id?: string | null;
};

export interface OfflineEntityCreateValues extends Partial<OfflineEntityScalarValues> {
  entityId: string;
  entityTypeId: string;
  parentId?: string | null;
  locationId?: string | null;
  name: string;
  tagIds?: readonly string[];
  fields?: readonly OfflineEntityFieldInput[];
}

export interface OfflineEntityUpdateValues {
  /** Present scalar keys are normalized and compared with the base record. */
  scalars?: Partial<Record<OfflineEntityScalarKey, unknown>>;
  tagIds?: readonly string[];
  fields?: readonly OfflineEntityFieldInput[];
}

export interface OfflineEntityMoveValues {
  parentId?: string | null;
  locationId?: string | null;
  entityTypeId?: string | null;
  syncChildEntityLocations?: boolean;
}

export interface OfflineEntityDraftOptions {
  commandId?: string;
  dependsOn?: readonly string[];
  createId?: () => string;
  /** Injection point for tests; only used for the local display timestamps. */
  now?: () => string;
}

const SCALAR_STRING_KEYS = new Set<OfflineEntityScalarKey>([
  "name",
  "description",
  "notes",
  "serialNumber",
  "modelNumber",
  "manufacturer",
  "purchaseFrom",
  "soldTo",
  "soldNotes",
  "warrantyDetails",
  "assetId",
]);
const SCALAR_NUMBER_KEYS = new Set<OfflineEntityScalarKey>(["quantity", "purchasePrice", "soldPrice"]);
const SCALAR_BOOLEAN_KEYS = new Set<OfflineEntityScalarKey>(["insured", "archived", "lifetimeWarranty"]);
const SCALAR_DATE_KEYS = new Set<OfflineEntityScalarKey>(["purchaseDate", "soldDate", "warrantyExpires"]);

function defaultCreateId(): string {
  return createUuid();
}

function uniqueStrings(values: readonly (string | null | undefined)[] | undefined): string[] {
  const seen = new Set<string>();
  const result: string[] = [];
  for (const value of values ?? []) {
    if (typeof value !== "string" || value.length === 0 || seen.has(value)) {
      continue;
    }
    seen.add(value);
    result.push(value);
  }
  return result;
}

/**
 * Normalize form dates to the contract's YYYY-MM-DD representation. Empty
 * values clear the date instead of sending an empty string.
 */
export function normalizeOfflineDateValue(value: unknown): string | null {
  if (value === null || value === undefined) {
    return null;
  }
  if (value instanceof Date) {
    if (Number.isNaN(value.getTime())) {
      return null;
    }
    return value.toISOString().slice(0, 10);
  }
  if (typeof value !== "string") {
    return null;
  }
  const trimmed = value.trim();
  if (trimmed.length === 0) {
    return null;
  }
  const datePrefix = /^(\d{4}-\d{2}-\d{2})(?:$|T)/.exec(trimmed);
  return datePrefix ? datePrefix[1]! : trimmed;
}

function normalizeStringValue(value: unknown): string {
  return typeof value === "string" ? value : value === null || value === undefined ? "" : String(value);
}

function normalizeBooleanValue(value: unknown): boolean {
  return typeof value === "boolean" ? value : value === "true";
}

function normalizeNumberValue(value: unknown): number {
  if (typeof value === "number") {
    return Number.isFinite(value) ? value : 0;
  }
  if (typeof value === "string" && value.trim().length > 0) {
    const parsed = Number(value);
    return Number.isFinite(parsed) ? parsed : 0;
  }
  return 0;
}

export function normalizeOfflineEntityScalarValue(key: OfflineEntityScalarKey, value: unknown): unknown {
  if (SCALAR_STRING_KEYS.has(key)) {
    return normalizeStringValue(value);
  }
  if (SCALAR_NUMBER_KEYS.has(key)) {
    return normalizeNumberValue(value);
  }
  if (SCALAR_BOOLEAN_KEYS.has(key)) {
    return normalizeBooleanValue(value);
  }
  if (SCALAR_DATE_KEYS.has(key)) {
    return normalizeOfflineDateValue(value);
  }
  return value;
}

function normalizeScalarRecord(
  source: Partial<Record<OfflineEntityScalarKey, unknown>> | undefined,
  fallback?: Record<string, unknown>
): OfflineEntityScalarValues {
  const result = {} as Record<OfflineEntityScalarKey, unknown>;
  for (const key of OFFLINE_ENTITY_SCALAR_KEYS) {
    const raw = source && Object.hasOwn(source, key) ? source[key] : fallback?.[key];
    result[key] = normalizeOfflineEntityScalarValue(key, raw);
  }
  return result as OfflineEntityScalarValues;
}

/** Assign client UUIDs to newly added custom fields and normalize their shape. */
export function normalizeOfflineEntityFields(
  fields: readonly OfflineEntityFieldInput[] | undefined,
  createId: () => string = defaultCreateId
): OfflineSnapshotField[] {
  return (fields ?? []).map(field => {
    const id = typeof field.id === "string" && field.id.length > 0 ? field.id : createId();
    const type = typeof field.type === "string" && field.type.length > 0 ? field.type : "text";
    return {
      id,
      type,
      name: normalizeStringValue(field.name),
      textValue: normalizeStringValue(field.textValue),
      numberValue: normalizeNumberValue(field.numberValue),
      booleanValue: normalizeBooleanValue(field.booleanValue),
      timeValue: typeof field.timeValue === "string" && field.timeValue.length > 0 ? field.timeValue : null,
    };
  });
}

function fieldRecordsEqual(left: OfflineSnapshotField, right: OfflineSnapshotField): boolean {
  return (
    left.type === right.type &&
    left.name === right.name &&
    left.textValue === right.textValue &&
    left.numberValue === right.numberValue &&
    left.booleanValue === right.booleanValue &&
    left.timeValue === right.timeValue
  );
}

/**
 * Server field operations carry exactly one typed value key. The server also
 * validates expectations the same way, so do not serialize the other three
 * typed values as empty/default values.
 */
function fieldTypedValuePayload(field: OfflineSnapshotField): Record<string, unknown> {
  switch (field.type) {
    case "number":
      return {
        type: field.type,
        name: field.name,
        numberValue: field.numberValue,
      };
    case "boolean":
      return {
        type: field.type,
        name: field.name,
        booleanValue: field.booleanValue,
      };
    case "time":
      return { type: field.type, name: field.name, timeValue: field.timeValue };
    case "text":
    default:
      return { type: field.type, name: field.name, textValue: field.textValue };
  }
}

function fieldSetPayload(field: OfflineSnapshotField, expected?: OfflineSnapshotField): Record<string, unknown> {
  return {
    id: field.id,
    ...fieldTypedValuePayload(field),
    ...(expected ? { expected: { id: expected.id, ...fieldTypedValuePayload(expected) } } : {}),
  };
}

function fieldRemovePayload(field: OfflineSnapshotField): Record<string, unknown> {
  return {
    id: field.id,
    ...fieldTypedValuePayload(field),
    expected: { id: field.id, ...fieldTypedValuePayload(field) },
  };
}

function entityFieldToEntityInput(field: OfflineSnapshotField): Record<string, unknown> {
  return {
    id: field.id,
    ...fieldTypedValuePayload(field),
  };
}

function localEffectField(field: OfflineSnapshotField): OfflineSnapshotField {
  return {
    id: field.id,
    type: field.type,
    name: field.name,
    textValue: field.textValue,
    numberValue: field.numberValue,
    booleanValue: field.booleanValue,
    timeValue: field.timeValue,
  };
}

function baseEntityForEffect(values: {
  id: string;
  assetId: string;
  scalars: OfflineEntityScalarValues;
  parentId: string | null;
  locationId: string | null;
  entityTypeId: string;
  tagIds: string[];
  fields: OfflineSnapshotField[];
  createdAt: string;
  updatedAt: string;
}): OfflineWriteEntity {
  return {
    id: values.id,
    assetId: values.assetId,
    name: String(values.scalars.name ?? ""),
    description: String(values.scalars.description ?? ""),
    notes: String(values.scalars.notes ?? ""),
    quantity: Number(values.scalars.quantity ?? 0),
    insured: Boolean(values.scalars.insured),
    archived: Boolean(values.scalars.archived),
    createdAt: values.createdAt,
    updatedAt: values.updatedAt,
    parentId: values.parentId,
    locationId: values.locationId,
    entityTypeId: values.entityTypeId,
    tagIds: values.tagIds,
    serialNumber: String(values.scalars.serialNumber ?? ""),
    modelNumber: String(values.scalars.modelNumber ?? ""),
    manufacturer: String(values.scalars.manufacturer ?? ""),
    purchaseDate: (values.scalars.purchaseDate as string | null) ?? null,
    purchaseFrom: String(values.scalars.purchaseFrom ?? ""),
    purchasePrice: Number(values.scalars.purchasePrice ?? 0),
    soldDate: (values.scalars.soldDate as string | null) ?? null,
    soldTo: String(values.scalars.soldTo ?? ""),
    soldPrice: Number(values.scalars.soldPrice ?? 0),
    soldNotes: String(values.scalars.soldNotes ?? ""),
    lifetimeWarranty: Boolean(values.scalars.lifetimeWarranty),
    warrantyExpires: (values.scalars.warrantyExpires as string | null) ?? null,
    warrantyDetails: String(values.scalars.warrantyDetails ?? ""),
    fields: values.fields.map(localEffectField),
    attachments: [],
  };
}

export function buildEntityCreateDraft(
  values: OfflineEntityCreateValues,
  options: OfflineEntityDraftOptions = {}
): OfflineOperationDraft {
  const createId = options.createId ?? defaultCreateId;
  const entityId = values.entityId.trim();
  if (entityId.length === 0) {
    throw new Error("entityId is required");
  }
  const entityTypeId = values.entityTypeId.trim();
  if (entityTypeId.length === 0) {
    throw new Error("entityTypeId is required");
  }
  const parentId = values.parentId ?? null;
  const locationId = values.locationId ?? null;
  const scalars = normalizeScalarRecord(values, {
    name: values.name,
    ...(values.assetId === undefined ? {} : { assetId: values.assetId }),
  });
  const tagIds = uniqueStrings(values.tagIds);
  const fields = normalizeOfflineEntityFields(values.fields, createId);
  const createdAt = (options.now ?? (() => new Date().toISOString()))();
  const assetId = typeof values.assetId === "string" ? values.assetId : "";

  const payloadScalars: Record<string, unknown> = { ...scalars };
  const hasAssetId = typeof values.assetId === "string" && values.assetId.length > 0;
  if (!hasAssetId) {
    delete payloadScalars.assetId;
  }
  const payload: Record<string, unknown> = {
    entityId,
    entityTypeId,
    parentId,
    locationId,
    ...payloadScalars,
    ...(hasAssetId ? { assetId: values.assetId } : {}),
    tagIds,
    fields: fields.map(entityFieldToEntityInput),
  };

  const entity = baseEntityForEffect({
    id: entityId,
    assetId,
    scalars,
    parentId,
    locationId,
    entityTypeId,
    tagIds,
    fields,
    createdAt,
    updatedAt: createdAt,
  });

  return {
    commandId: options.commandId ?? createId(),
    type: "entity.create",
    intent: payload,
    dependsOn: uniqueStrings(options.dependsOn),
    localEffect: {
      kind: "entity.create",
      entityId,
      entity,
    },
  };
}

function valuesEqual(left: unknown, right: unknown): boolean {
  if (left === right) {
    return true;
  }
  if (Array.isArray(left) && Array.isArray(right)) {
    return left.length === right.length && left.every((entry, index) => valuesEqual(entry, right[index]));
  }
  if (left && right && typeof left === "object" && typeof right === "object") {
    const leftRecord = left as Record<string, unknown>;
    const rightRecord = right as Record<string, unknown>;
    const leftKeys = Object.keys(leftRecord).sort();
    const rightKeys = Object.keys(rightRecord).sort();
    return valuesEqual(leftKeys, rightKeys) && leftKeys.every(key => valuesEqual(leftRecord[key], rightRecord[key]));
  }
  return false;
}

/**
 * Build one `entity.update` command from the current form state and the
 * visible base record. Only changed scalars, tag additions/removals and
 * addressed custom-field operations are sent; unchanged fields are untouched
 * so concurrent independent edits merge on the server.
 */
export function buildEntityUpdateDraft(
  entityId: string,
  base: OfflineWriteEntity,
  values: OfflineEntityUpdateValues,
  options: OfflineEntityDraftOptions = {}
): OfflineOperationDraft | null {
  const createId = options.createId ?? defaultCreateId;
  const scalarSet: Record<string, unknown> = {};
  const scalarExpected: Record<string, unknown> = {};

  if (values.scalars) {
    for (const key of OFFLINE_ENTITY_SCALAR_KEYS) {
      if (!Object.hasOwn(values.scalars, key)) {
        continue;
      }
      const desired = normalizeOfflineEntityScalarValue(key, values.scalars[key]);
      const current = normalizeOfflineEntityScalarValue(key, (base as unknown as Record<string, unknown>)[key]);
      if (!valuesEqual(desired, current)) {
        scalarSet[key] = desired;
        scalarExpected[key] = current;
      }
    }
  }

  const baseTags = uniqueStrings(base.tagIds);
  const nextTags = values.tagIds === undefined ? baseTags : uniqueStrings(values.tagIds);
  const baseTagSet = new Set(baseTags);
  const nextTagSet = new Set(nextTags);
  const tagsAdd = nextTags.filter(tagId => !baseTagSet.has(tagId));
  const tagsRemove = baseTags.filter(tagId => !nextTagSet.has(tagId));
  const tagsChanged = tagsAdd.length > 0 || tagsRemove.length > 0;

  const baseFields = base.fields.map(localEffectField);
  const nextFields = values.fields === undefined ? baseFields : normalizeOfflineEntityFields(values.fields, createId);
  const baseFieldsById = new Map(baseFields.map(field => [field.id, field]));
  const nextFieldsById = new Map(nextFields.map(field => [field.id, field]));
  const fieldSetOps: Array<Record<string, unknown>> = [];
  const fieldRemoveOps: Array<Record<string, unknown>> = [];
  const localFieldSets: OfflineSnapshotField[] = [];
  const localFieldRemovals: string[] = [];
  for (const field of nextFields) {
    const current = baseFieldsById.get(field.id);
    if (!current) {
      fieldSetOps.push(fieldSetPayload(field));
      localFieldSets.push(localEffectField(field));
      continue;
    }
    if (!fieldRecordsEqual(current, field)) {
      fieldSetOps.push(fieldSetPayload(field, current));
      localFieldSets.push(localEffectField(field));
    }
  }
  for (const current of baseFields) {
    if (!nextFieldsById.has(current.id)) {
      fieldRemoveOps.push(fieldRemovePayload(current));
      localFieldRemovals.push(current.id);
    }
  }
  const fieldsChanged = fieldSetOps.length > 0 || fieldRemoveOps.length > 0;

  if (Object.keys(scalarSet).length === 0 && !tagsChanged && !fieldsChanged) {
    return null;
  }

  const payload: Record<string, unknown> = { entityId };
  if (Object.keys(scalarSet).length > 0) {
    payload.scalars = { set: scalarSet, expected: scalarExpected };
  }
  if (tagsChanged) {
    payload.tags = { add: tagsAdd, remove: tagsRemove };
  }
  if (fieldsChanged) {
    payload.fields = {
      ...(fieldSetOps.length > 0 ? { set: fieldSetOps } : {}),
      ...(fieldRemoveOps.length > 0 ? { remove: fieldRemoveOps } : {}),
    };
  }

  const localEffect: OfflineLocalEffect = {
    kind: "entity.update",
    entityId,
    ...(Object.keys(scalarSet).length > 0 ? { set: scalarSet } : {}),
    ...(tagsChanged ? { tags: { add: tagsAdd, remove: tagsRemove } } : {}),
    ...(fieldsChanged
      ? {
          fields: {
            ...(localFieldSets.length > 0 ? { set: localFieldSets } : {}),
            ...(localFieldRemovals.length > 0 ? { remove: localFieldRemovals } : {}),
          },
        }
      : {}),
  };

  return {
    commandId: options.commandId ?? createId(),
    type: "entity.update",
    intent: payload,
    dependsOn: uniqueStrings(options.dependsOn),
    localEffect,
  };
}

/**
 * Build an `entity.move` command for the placement/type section. #253 can call
 * this from its editor hook once the move action is connected; the payload
 * shape follows the closed operation matrix.
 */
export function buildEntityMoveDraft(
  entityId: string,
  base: Pick<OfflineWriteEntity, "parentId" | "locationId" | "entityTypeId"> & {
    syncChildEntityLocations?: boolean;
  },
  values: OfflineEntityMoveValues,
  options: OfflineEntityDraftOptions = {}
): OfflineOperationDraft | null {
  const current = {
    parentId: base.parentId ?? null,
    locationId: base.locationId ?? null,
    entityTypeId: base.entityTypeId ?? null,
    syncChildEntityLocations: Boolean(base.syncChildEntityLocations),
  };
  const next = {
    parentId: values.parentId === undefined ? current.parentId : values.parentId,
    locationId: values.locationId === undefined ? current.locationId : values.locationId,
    entityTypeId: values.entityTypeId === undefined ? current.entityTypeId : values.entityTypeId,
    syncChildEntityLocations:
      values.syncChildEntityLocations === undefined
        ? current.syncChildEntityLocations
        : values.syncChildEntityLocations,
  };
  const set: Record<string, unknown> = {};
  for (const key of ["parentId", "locationId", "entityTypeId", "syncChildEntityLocations"] as const) {
    if (!valuesEqual(next[key], current[key])) {
      set[key] = next[key];
    }
  }
  if (Object.keys(set).length === 0) {
    return null;
  }
  return {
    commandId: options.commandId ?? (options.createId ?? defaultCreateId)(),
    type: "entity.move",
    intent: {
      entityId,
      set,
      expected: current,
    },
    dependsOn: uniqueStrings(options.dependsOn),
    localEffect: {
      kind: "entity.move",
      entityId,
      set,
    },
  };
}

/**
 * Rebase server-confirmed scalar values onto fields the user has not edited
 * since the previous local-view baseline. Returns only values that changed
 * authoritatively and stayed untouched in the mounted form.
 */
export function rebaseOfflineEntityScalars(
  previous: Pick<OfflineWriteEntity, OfflineEntityScalarKey>,
  next: Pick<OfflineWriteEntity, OfflineEntityScalarKey>,
  current: Partial<Record<OfflineEntityScalarKey, unknown>>
): Partial<Record<OfflineEntityScalarKey, unknown>> {
  const rebased: Partial<Record<OfflineEntityScalarKey, unknown>> = {};
  for (const key of OFFLINE_ENTITY_SCALAR_KEYS) {
    const currentValue = normalizeOfflineEntityScalarValue(key, current[key]);
    const previousValue = normalizeOfflineEntityScalarValue(key, (previous as unknown as Record<string, unknown>)[key]);
    const nextValue = normalizeOfflineEntityScalarValue(key, (next as unknown as Record<string, unknown>)[key]);
    if (valuesEqual(currentValue, previousValue) && !valuesEqual(previousValue, nextValue)) {
      rebased[key] = nextValue;
    }
  }
  return rebased;
}

function stringSetsEqual(left: readonly string[], right: readonly string[]): boolean {
  const leftSet = new Set(left);
  const rightSet = new Set(right);
  if (leftSet.size !== rightSet.size) {
    return false;
  }
  for (const value of leftSet) {
    if (!rightSet.has(value)) {
      return false;
    }
  }
  return true;
}

/**
 * Rebase authoritative tag changes onto the form while preserving tag
 * additions/removals the user made since the previous baseline.
 */
export function rebaseOfflineEntityTags(
  previous: { tagIds: readonly string[] },
  next: { tagIds: readonly string[] },
  current: readonly string[] | undefined
): string[] | null {
  if (current === undefined) {
    return null;
  }
  const previousTags = uniqueStrings(previous.tagIds);
  const nextTags = uniqueStrings(next.tagIds);
  const currentTags = uniqueStrings(current);
  const previousSet = new Set(previousTags);
  const currentSet = new Set(currentTags);
  const rebased = [...nextTags];
  const rebasedSet = new Set(rebased);
  for (const tagId of currentTags) {
    if (!previousSet.has(tagId) && !rebasedSet.has(tagId)) {
      rebased.push(tagId);
      rebasedSet.add(tagId);
    }
  }
  for (const tagId of previousTags) {
    if (!currentSet.has(tagId)) {
      rebasedSet.delete(tagId);
    }
  }
  const result = rebased.filter(tagId => rebasedSet.has(tagId));
  return stringSetsEqual(result, currentTags) ? null : result;
}

/**
 * Rebase authoritative custom-field changes onto the form. Untouched fields
 * adopt confirmed updates or removals; user-edited fields and newly added
 * fields are preserved, and newly added authoritative fields are appended.
 */
export function rebaseOfflineEntityFields(
  previous: { fields: readonly OfflineSnapshotField[] },
  next: { fields: readonly OfflineSnapshotField[] },
  current: readonly OfflineSnapshotField[] | undefined
): OfflineSnapshotField[] | null {
  if (current === undefined) {
    return null;
  }
  const currentFields = current.map(localEffectField);
  const previousById = new Map(previous.fields.map(field => [field.id, localEffectField(field)]));
  const nextFields = next.fields.map(localEffectField);
  const nextById = new Map(nextFields.map(field => [field.id, field]));
  const seen = new Set<string>();
  const result: OfflineSnapshotField[] = [];

  for (const field of currentFields) {
    seen.add(field.id);
    const previousField = previousById.get(field.id);
    if (!previousField) {
      result.push(field);
      continue;
    }
    if (fieldRecordsEqual(field, previousField)) {
      const nextField = nextById.get(field.id);
      if (nextField) {
        result.push(nextField);
      }
      continue;
    }
    result.push(field);
  }

  for (const nextField of nextFields) {
    if (!seen.has(nextField.id) && !previousById.has(nextField.id)) {
      result.push(nextField);
    }
  }

  const unchanged =
    result.length === currentFields.length &&
    result.every((field, index) => {
      const currentField = currentFields[index]!;
      return field.id === currentField.id && fieldRecordsEqual(field, currentField);
    });
  return unchanged ? null : result;
}

export interface OfflineEntityPlacement {
  parentId: string | null;
  locationId: string | null;
  entityTypeId: string | null;
  syncChildEntityLocations: boolean;
}

export function normalizeOfflineEntityPlacement(entity: Partial<OfflineEntityPlacement>): OfflineEntityPlacement {
  return {
    parentId: entity.parentId ?? null,
    locationId: entity.locationId ?? null,
    entityTypeId: entity.entityTypeId ?? null,
    syncChildEntityLocations: Boolean(entity.syncChildEntityLocations),
  };
}

function placementsEqual(left: OfflineEntityPlacement, right: OfflineEntityPlacement): boolean {
  return (
    left.parentId === right.parentId &&
    left.locationId === right.locationId &&
    left.entityTypeId === right.entityTypeId &&
    left.syncChildEntityLocations === right.syncChildEntityLocations
  );
}

/**
 * Adopt server-confirmed placement/type changes only when the user has not
 * touched those controls since the previous baseline.
 */
export function rebaseOfflineEntityPlacement(
  previous: Partial<OfflineEntityPlacement>,
  next: Partial<OfflineEntityPlacement>,
  current: OfflineEntityMoveValues
): OfflineEntityPlacement | null {
  const previousPlacement = normalizeOfflineEntityPlacement(previous);
  const nextPlacement = normalizeOfflineEntityPlacement(next);
  const currentPlacement: OfflineEntityPlacement = {
    parentId: current.parentId === undefined ? previousPlacement.parentId : current.parentId,
    locationId: current.locationId === undefined ? previousPlacement.locationId : current.locationId,
    entityTypeId: current.entityTypeId === undefined ? previousPlacement.entityTypeId : current.entityTypeId,
    syncChildEntityLocations:
      current.syncChildEntityLocations === undefined
        ? previousPlacement.syncChildEntityLocations
        : Boolean(current.syncChildEntityLocations),
  };
  if (!placementsEqual(currentPlacement, previousPlacement)) {
    return null;
  }
  if (placementsEqual(previousPlacement, nextPlacement)) {
    return null;
  }
  return nextPlacement;
}

export function offlineOperationEntityId(operation: { localEffect: OfflineLocalEffect }): string | null {
  const effect = operation.localEffect;
  if (typeof effect.entityId === "string" && effect.entityId.length > 0) {
    return effect.entityId;
  }
  if (effect.entity && typeof effect.entity.id === "string" && effect.entity.id.length > 0) {
    return effect.entity.id;
  }
  if (typeof effect.newEntityId === "string" && effect.newEntityId.length > 0) {
    return effect.newEntityId;
  }
  return null;
}

/** True when placement/type inputs differ from the base record. */
export function entityPlacementChanged(
  base: { parentId?: string | null; locationId?: string | null; entityTypeId?: string | null },
  next: { parentId?: string | null; locationId?: string | null; entityTypeId?: string | null }
): boolean {
  return (
    (base.parentId ?? null) !== (next.parentId ?? null) ||
    (base.locationId ?? null) !== (next.locationId ?? null) ||
    (base.entityTypeId ?? null) !== (next.entityTypeId ?? null)
  );
}

function operationTagId(operation: StoredOfflineOperation): string | null {
  const effect = operation.localEffect;
  if (operation.type === "tag.create" || effect.kind === "tag.create") {
    if (typeof effect.tag?.id === "string" && effect.tag.id.length > 0) {
      return effect.tag.id;
    }
    if (typeof effect.tagId === "string" && effect.tagId.length > 0) {
      return effect.tagId;
    }
  }
  return null;
}

function operationEntityTypeId(operation: StoredOfflineOperation): string | null {
  const effect = operation.localEffect;
  if (operation.type === "entityType.create" || effect.kind === "entityType.create") {
    if (typeof effect.entityType?.id === "string" && effect.entityType.id.length > 0) {
      return effect.entityType.id;
    }
    if (typeof effect.entityTypeId === "string" && effect.entityTypeId.length > 0) {
      return effect.entityTypeId;
    }
  }
  return null;
}

function scalarKeys(effect: OfflineLocalEffect): Set<string> {
  return new Set(Object.keys(effect.set ?? {}));
}

function tagIds(effect: OfflineLocalEffect): Set<string> {
  return new Set([...(effect.tags?.add ?? []), ...(effect.tags?.remove ?? [])]);
}

function fieldIds(effect: OfflineLocalEffect): Set<string> {
  return new Set([...(effect.fields?.set ?? []).map(field => field.id), ...(effect.fields?.remove ?? [])]);
}

function setsOverlap(left: Set<string>, right: Set<string>): boolean {
  for (const value of left) {
    if (right.has(value)) {
      return true;
    }
  }
  return false;
}

function entityEditsOverlap(earlier: OfflineLocalEffect, current: OfflineLocalEffect): boolean {
  if (earlier.kind === "entity.move" || current.kind === "entity.move") {
    const placementKeys = ["parentId", "locationId", "entityTypeId", "syncChildEntityLocations"];
    const left = new Set(placementKeys.filter(key => Object.hasOwn(earlier.set ?? {}, key)));
    const right = new Set(placementKeys.filter(key => Object.hasOwn(current.set ?? {}, key)));
    return setsOverlap(left, right);
  }
  return (
    setsOverlap(scalarKeys(earlier), scalarKeys(current)) ||
    setsOverlap(tagIds(earlier), tagIds(current)) ||
    setsOverlap(fieldIds(earlier), fieldIds(current))
  );
}

/**
 * Find still-unaccepted operations that must be accepted before a new entity
 * command can run. It includes locally created records/tags/types plus only
 * earlier edits that touch the same fields, so independent edits merge and a
 * conflict on one field does not block another field.
 */
export function collectEntityDependencyCommandIds(
  operations: readonly StoredOfflineOperation[] | null | undefined,
  request: {
    entityId?: string | null;
    parentId?: string | null;
    locationId?: string | null;
    tagIds?: readonly string[] | null;
    entityTypeId?: string | null;
    effect?: Pick<OfflineLocalEffect, "kind" | "set" | "tags" | "fields"> & Partial<OfflineLocalEffect>;
  }
): string[] {
  if (!operations || operations.length === 0) {
    return [];
  }
  const entityId = request.entityId ?? null;
  const relatedCreateIds = new Set(uniqueStrings([request.parentId ?? null, request.locationId ?? null]));
  const tagIds = new Set(uniqueStrings(request.tagIds ?? []));
  const entityTypeId = request.entityTypeId ?? null;
  const commandIds: string[] = [];
  for (const operation of operations) {
    if (operation.status === "accepted") {
      continue;
    }
    const operationEntity = offlineOperationEntityId(operation);
    const createsEntity = isOfflineEntityCreationOperation(operation);
    const matchesCreate = entityId !== null && createsEntity && operationEntity === entityId;
    const matchesRelatedCreate = createsEntity && operationEntity !== null && relatedCreateIds.has(operationEntity);
    const tagId = operationTagId(operation);
    const matchesTag = tagId !== null && tagIds.has(tagId);
    const typeId = operationEntityTypeId(operation);
    const matchesType = entityTypeId !== null && typeId === entityTypeId;
    const matchesOverlappingEdit =
      entityId !== null &&
      operationEntity === entityId &&
      request.effect !== undefined &&
      entityEditsOverlap(operation.localEffect, request.effect as OfflineLocalEffect);
    if (
      (matchesCreate || matchesRelatedCreate || matchesTag || matchesType || matchesOverlappingEdit) &&
      !commandIds.includes(operation.commandId)
    ) {
      commandIds.push(operation.commandId);
    }
  }
  return commandIds;
}
