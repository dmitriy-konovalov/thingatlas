import type { OfflineSnapshotField } from "./types";
import {
  createLocalReferenceAdapter,
  snapshotEntityIsLocation,
  type LocalReferenceMissingCode,
  type TemplateLocalReferenceAdapter,
} from "./local-references";
import { generateCommandId } from "./queue-review";
import type {
  OfflineOperationDraft,
  OfflineWriteSnapshot,
  OfflineWriteTemplate,
  StoredOfflineOperation,
} from "./write-queue";

const NIL_UUID = "00000000-0000-0000-0000-000000000000";
const FIELD_TYPES = new Set(["text", "number", "boolean", "time"]);

export interface TemplateFieldInput {
  id?: string | null;
  type: string;
  name: string;
  textValue?: string;
  numberValue?: number;
  booleanValue?: boolean;
  timeValue?: string | null;
}

export interface TemplateWriteInput {
  name: string;
  description: string;
  notes: string;
  defaultQuantity: number;
  defaultInsured: boolean;
  defaultName: string;
  defaultDescription: string;
  defaultManufacturer: string;
  defaultModelNumber: string;
  defaultLifetimeWarranty: boolean;
  defaultWarrantyDetails: string;
  defaultLocationId: string | null;
  defaultTagIds: string[];
  includeWarrantyFields: boolean;
  includePurchaseFields: boolean;
  includeSoldFields: boolean;
  fields: TemplateFieldInput[];
}

export interface CreateEntityFromTemplateValues {
  name?: string;
  description?: string;
  notes?: string;
  quantity?: number;
  parentId?: string | null;
  locationId?: string | null;
  entityTypeId?: string;
  tagIds?: string[];
}

export interface TemplateWriteContext {
  snapshot: OfflineWriteSnapshot;
  operations: readonly StoredOfflineOperation[];
}

export interface TemplateDraftOptions {
  commandId?: string;
  templateId?: string;
  entityId?: string;
  adapter?: TemplateLocalReferenceAdapter;
  now?: () => Date;
}

export type TemplateDraftErrorCode =
  | "name_required"
  | "field_invalid"
  | "quantity_invalid"
  | "location_missing"
  | "tag_missing"
  | "entity_type_missing"
  | "parent_missing"
  | "template_missing";

export type TemplateDraftBuildResult =
  | {
      ok: true;
      draft: OfflineOperationDraft;
      recordId: string;
      dependsOn: string[];
    }
  | {
      ok: false;
      code: TemplateDraftErrorCode;
      recordId?: string;
      fieldName?: string;
    };

export interface NormalizedTemplateContent {
  name: string;
  description: string;
  notes: string;
  defaultQuantity: number;
  defaultInsured: boolean;
  defaultName: string;
  defaultDescription: string;
  defaultManufacturer: string;
  defaultModelNumber: string;
  defaultLifetimeWarranty: boolean;
  defaultWarrantyDetails: string;
  defaultLocationId: string | null;
  defaultTagIds: string[];
  includeWarrantyFields: boolean;
  includePurchaseFields: boolean;
  includeSoldFields: boolean;
  fields: OfflineSnapshotField[];
}

function nonEmptyString(value: unknown): value is string {
  return typeof value === "string" && value.length > 0;
}

function runeLength(value: string): number {
  return Array.from(value).length;
}

function validName(value: string): boolean {
  return value.trim().length > 0 && runeLength(value) <= 255;
}

function normalizeUUID(value: string | null | undefined): string | null {
  if (!nonEmptyString(value) || value === NIL_UUID) {
    return null;
  }
  return value;
}

/**
 * Normalize a timestamp to the same RFC 3339 UTC string the server snapshot
 * produces (time.RFC3339Nano, omitting trailing fractional zeros). The zero
 * timestamp maps to null like the snapshot projection of a zero HTTP time.
 */
export function normalizeOfflineTimestamp(value: string | null | undefined): string | null {
  if (!nonEmptyString(value) || value.trim().length === 0) {
    return null;
  }
  if (value.startsWith("0001-01-01T00:00:00")) {
    return null;
  }
  const parsed = new Date(value);
  if (Number.isNaN(parsed.getTime())) {
    return null;
  }
  const iso = parsed.toISOString();
  return iso.replace(/(\.\d*?)0+Z$/, "$1Z").replace(/\.Z$/, "Z");
}

export function normalizeTemplateFields(
  fields: readonly TemplateFieldInput[]
): { ok: true; fields: OfflineSnapshotField[] } | { ok: false; code: "field_invalid"; fieldName?: string } {
  const out: OfflineSnapshotField[] = [];
  const seen = new Set<string>();
  for (const input of fields) {
    const name = typeof input.name === "string" ? input.name : "";
    if (!validName(name)) {
      return { ok: false, code: "field_invalid", fieldName: name };
    }
    const type = input.type || "text";
    if (!FIELD_TYPES.has(type)) {
      return { ok: false, code: "field_invalid", fieldName: name };
    }
    const id = normalizeUUID(input.id) ?? generateCommandId();
    if (seen.has(id)) {
      return { ok: false, code: "field_invalid", fieldName: name };
    }
    seen.add(id);
    const textValue = typeof input.textValue === "string" ? input.textValue : "";
    const numberValue = input.numberValue ?? 0;
    const booleanValue = Boolean(input.booleanValue);
    if (type === "text" && runeLength(textValue) > 500) {
      return { ok: false, code: "field_invalid", fieldName: name };
    }
    if (type === "number" && (!Number.isFinite(numberValue) || !Number.isInteger(numberValue))) {
      return { ok: false, code: "field_invalid", fieldName: name };
    }
    let timeValue: string | null = null;
    if (type === "time") {
      const raw = input.timeValue;
      if (raw !== null && raw !== undefined && raw.trim().length > 0 && !raw.startsWith("0001-01-01T00:00:00")) {
        timeValue = normalizeOfflineTimestamp(raw);
        if (timeValue === null) {
          return { ok: false, code: "field_invalid", fieldName: name };
        }
      }
    }
    out.push({
      id,
      type,
      name,
      textValue,
      numberValue,
      booleanValue,
      timeValue,
    });
  }
  return { ok: true, fields: out };
}

export function normalizeTemplateInput(
  input: TemplateWriteInput
): { ok: true; content: NormalizedTemplateContent } | { ok: false; code: TemplateDraftErrorCode; fieldName?: string } {
  if (!validName(input.name)) {
    return { ok: false, code: "name_required" };
  }
  const quantity = input.defaultQuantity;
  if (typeof quantity !== "number" || !Number.isFinite(quantity) || quantity < 0) {
    return { ok: false, code: "quantity_invalid" };
  }
  const fields = normalizeTemplateFields(input.fields);
  if (!fields.ok) {
    return fields;
  }
  const defaultTagIds: string[] = [];
  const seenTags = new Set<string>();
  for (const raw of input.defaultTagIds ?? []) {
    if (!nonEmptyString(raw) || raw === NIL_UUID || seenTags.has(raw)) {
      continue;
    }
    seenTags.add(raw);
    defaultTagIds.push(raw);
  }
  return {
    ok: true,
    content: {
      name: input.name,
      description: input.description ?? "",
      notes: input.notes ?? "",
      defaultQuantity: quantity,
      defaultInsured: Boolean(input.defaultInsured),
      defaultName: input.defaultName ?? "",
      defaultDescription: input.defaultDescription ?? "",
      defaultManufacturer: input.defaultManufacturer ?? "",
      defaultModelNumber: input.defaultModelNumber ?? "",
      defaultLifetimeWarranty: Boolean(input.defaultLifetimeWarranty),
      defaultWarrantyDetails: input.defaultWarrantyDetails ?? "",
      defaultLocationId: normalizeUUID(input.defaultLocationId),
      defaultTagIds,
      includeWarrantyFields: Boolean(input.includeWarrantyFields),
      includePurchaseFields: Boolean(input.includePurchaseFields),
      includeSoldFields: Boolean(input.includeSoldFields),
      fields: fields.fields,
    },
  };
}

function contentPayload(templateId: string, content: NormalizedTemplateContent): Record<string, unknown> {
  return {
    templateId,
    name: content.name,
    description: content.description,
    notes: content.notes,
    defaultQuantity: content.defaultQuantity,
    defaultInsured: content.defaultInsured,
    defaultName: content.defaultName,
    defaultDescription: content.defaultDescription,
    defaultManufacturer: content.defaultManufacturer,
    defaultModelNumber: content.defaultModelNumber,
    defaultLifetimeWarranty: content.defaultLifetimeWarranty,
    defaultWarrantyDetails: content.defaultWarrantyDetails,
    defaultLocationId: content.defaultLocationId,
    defaultTagIds: [...content.defaultTagIds],
    includeWarrantyFields: content.includeWarrantyFields,
    includePurchaseFields: content.includePurchaseFields,
    includeSoldFields: content.includeSoldFields,
    fields: content.fields.map(field => ({ ...field })),
  };
}

function snapshotTemplateRecord(templateId: string, content: NormalizedTemplateContent): OfflineWriteTemplate {
  return {
    id: templateId,
    name: content.name,
    description: content.description,
    notes: content.notes,
    defaultQuantity: content.defaultQuantity,
    defaultInsured: content.defaultInsured,
    defaultName: content.defaultName,
    defaultDescription: content.defaultDescription,
    defaultManufacturer: content.defaultManufacturer,
    defaultModelNumber: content.defaultModelNumber,
    defaultLifetimeWarranty: content.defaultLifetimeWarranty,
    defaultWarrantyDetails: content.defaultWarrantyDetails,
    defaultLocationId: content.defaultLocationId,
    defaultTagIds: [...content.defaultTagIds],
    includeWarrantyFields: content.includeWarrantyFields,
    includePurchaseFields: content.includePurchaseFields,
    includeSoldFields: content.includeSoldFields,
    fields: content.fields.map(field => ({ ...field })),
  };
}

function findTemplateSnapshot(context: TemplateWriteContext, templateId: string): OfflineWriteTemplate | null {
  return (context.snapshot.templates ?? []).find(template => template.id === templateId) ?? null;
}

function missingCodeToDraftError(code: LocalReferenceMissingCode | undefined): TemplateDraftErrorCode {
  switch (code) {
    case "entity_type_missing":
      return "entity_type_missing";
    case "tag_missing":
      return "tag_missing";
    case "template_missing":
      return "template_missing";
    default:
      return "location_missing";
  }
}

interface ReferenceCollection {
  dependsOn: string[];
  versionBind?: {
    commandId: string;
    records: "templates";
    recordId: string;
    field: "version";
  } | null;
  error?: { code: TemplateDraftErrorCode; recordId?: string };
}

function collectReferences(
  context: TemplateWriteContext,
  adapter: TemplateLocalReferenceAdapter,
  requests: Array<{
    kind: "entity" | "tag" | "entityType" | "template";
    id: string;
    needsVersion?: boolean;
    missingCode?: TemplateDraftErrorCode;
  }>
): ReferenceCollection {
  const dependsOn: string[] = [];
  let versionBind: ReferenceCollection["versionBind"] = null;
  for (const request of requests) {
    const resolution = adapter.resolve(context, {
      kind: request.kind,
      id: request.id,
      needsVersion: request.needsVersion,
    });
    if (!resolution.exists) {
      return {
        dependsOn,
        error: {
          code: request.missingCode ?? missingCodeToDraftError(resolution.missingCode),
          recordId: request.id,
        },
      };
    }
    if (resolution.dependencyCommandId && !dependsOn.includes(resolution.dependencyCommandId)) {
      dependsOn.push(resolution.dependencyCommandId);
    }
    if (resolution.versionBind) {
      versionBind = resolution.versionBind;
    }
  }
  return { dependsOn, versionBind };
}

function bindVersionValue(bind: NonNullable<ReferenceCollection["versionBind"]>): Record<string, unknown> {
  return {
    $bind: {
      commandId: bind.commandId,
      records: bind.records,
      recordId: bind.recordId,
      field: bind.field,
    },
  };
}

function templateReferenceRequests(content: NormalizedTemplateContent): Array<{
  kind: "entity" | "tag";
  id: string;
  missingCode: TemplateDraftErrorCode;
}> {
  const requests: Array<{ kind: "entity" | "tag"; id: string; missingCode: TemplateDraftErrorCode }> = [];
  if (content.defaultLocationId) {
    requests.push({ kind: "entity", id: content.defaultLocationId, missingCode: "location_missing" });
  }
  for (const tagId of content.defaultTagIds) {
    requests.push({ kind: "tag", id: tagId, missingCode: "tag_missing" });
  }
  return requests;
}

export function buildTemplateCreateDraft(
  input: TemplateWriteInput,
  context: TemplateWriteContext,
  options: TemplateDraftOptions = {}
): TemplateDraftBuildResult {
  const normalized = normalizeTemplateInput(input);
  if (!normalized.ok) {
    return normalized;
  }
  const content = normalized.content;
  const adapter = options.adapter ?? createLocalReferenceAdapter();
  const references = collectReferences(context, adapter, templateReferenceRequests(content));
  if (references.error) {
    return { ok: false, ...references.error };
  }
  if (content.defaultLocationId) {
    const isLocation = snapshotEntityIsLocation(context.snapshot, content.defaultLocationId);
    if (isLocation === false) {
      return { ok: false, code: "location_missing", recordId: content.defaultLocationId };
    }
  }
  const templateId = options.templateId ?? generateCommandId();
  const record = snapshotTemplateRecord(templateId, content);
  const draft: OfflineOperationDraft = {
    commandId: options.commandId ?? generateCommandId(),
    batchId: null,
    type: "template.create",
    intent: contentPayload(templateId, content),
    localEffect: { kind: "template.create", template: record },
    dependsOn: references.dependsOn,
    resolvedWire: null,
    outgoingFileIds: [],
  };
  return { ok: true, draft, recordId: templateId, dependsOn: references.dependsOn };
}

export function buildTemplateUpdateDraft(
  templateId: string,
  input: TemplateWriteInput,
  context: TemplateWriteContext,
  options: TemplateDraftOptions = {}
): TemplateDraftBuildResult {
  const template = findTemplateSnapshot(context, templateId);
  if (!template) {
    return { ok: false, code: "template_missing", recordId: templateId };
  }
  const normalized = normalizeTemplateInput(input);
  if (!normalized.ok) {
    return normalized;
  }
  const content = normalized.content;
  const adapter = options.adapter ?? createLocalReferenceAdapter();
  const references = collectReferences(context, adapter, [
    { kind: "template", id: templateId, needsVersion: true, missingCode: "template_missing" },
    ...templateReferenceRequests(content),
  ]);
  if (references.error) {
    return { ok: false, ...references.error };
  }
  if (content.defaultLocationId) {
    const isLocation = snapshotEntityIsLocation(context.snapshot, content.defaultLocationId);
    if (isLocation === false) {
      return { ok: false, code: "location_missing", recordId: content.defaultLocationId };
    }
  }
  const expectedVersion = references.versionBind ? bindVersionValue(references.versionBind) : template.version;
  if (!expectedVersion) {
    return { ok: false, code: "template_missing", recordId: templateId };
  }
  const record = snapshotTemplateRecord(templateId, content);
  if (template.version) {
    record.version = template.version;
  }
  const payload = {
    ...contentPayload(templateId, content),
    expectedVersion,
  };
  const draft: OfflineOperationDraft = {
    commandId: options.commandId ?? generateCommandId(),
    batchId: null,
    type: "template.update",
    intent: payload,
    localEffect: { kind: "template.update", templateId, template: record },
    dependsOn: references.dependsOn,
    resolvedWire: null,
    outgoingFileIds: [],
  };
  return { ok: true, draft, recordId: templateId, dependsOn: references.dependsOn };
}

export function buildTemplateDeleteDraft(
  templateId: string,
  context: TemplateWriteContext,
  options: TemplateDraftOptions = {}
): TemplateDraftBuildResult {
  const template = findTemplateSnapshot(context, templateId);
  if (!template) {
    return { ok: false, code: "template_missing", recordId: templateId };
  }
  const adapter = options.adapter ?? createLocalReferenceAdapter();
  const references = collectReferences(context, adapter, [
    { kind: "template", id: templateId, needsVersion: true, missingCode: "template_missing" },
  ]);
  if (references.error) {
    return { ok: false, ...references.error };
  }
  const expectedVersion = references.versionBind ? bindVersionValue(references.versionBind) : template.version;
  if (!expectedVersion) {
    return { ok: false, code: "template_missing", recordId: templateId };
  }
  const draft: OfflineOperationDraft = {
    commandId: options.commandId ?? generateCommandId(),
    batchId: null,
    type: "template.delete",
    intent: { templateId, expectedVersion },
    localEffect: { kind: "template.delete", templateId },
    dependsOn: references.dependsOn,
    resolvedWire: null,
    outgoingFileIds: [],
  };
  return { ok: true, draft, recordId: templateId, dependsOn: references.dependsOn };
}

function uniqueSortedIds(ids: readonly string[]): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const id of ids) {
    if (!nonEmptyString(id) || id === NIL_UUID || seen.has(id)) {
      continue;
    }
    seen.add(id);
    out.push(id);
  }
  return out.sort((left, right) => (left < right ? -1 : left > right ? 1 : 0));
}

export function buildCreateEntityFromTemplateDraft(
  templateId: string,
  values: CreateEntityFromTemplateValues,
  context: TemplateWriteContext,
  options: TemplateDraftOptions = {}
): TemplateDraftBuildResult {
  const template = findTemplateSnapshot(context, templateId);
  if (!template) {
    return { ok: false, code: "template_missing", recordId: templateId };
  }
  const adapter = options.adapter ?? createLocalReferenceAdapter();
  const name = values.name !== undefined ? values.name : template.defaultName;
  if (!validName(name)) {
    return { ok: false, code: "name_required", fieldName: "name" };
  }
  const description = values.description !== undefined ? values.description : template.defaultDescription;
  const notes = values.notes !== undefined ? values.notes : "";
  const quantity = values.quantity !== undefined ? values.quantity : template.defaultQuantity;
  if (typeof quantity !== "number" || !Number.isFinite(quantity) || quantity < 0) {
    return { ok: false, code: "quantity_invalid", fieldName: "quantity" };
  }
  const parentId =
    values.parentId !== undefined ? normalizeUUID(values.parentId) : normalizeUUID(template.defaultLocationId);
  const locationId = normalizeUUID(values.locationId);
  const entityTypeId = normalizeUUID(values.entityTypeId);
  if (!entityTypeId) {
    // Require the explicit type instead of guessing from snapshot order; the
    // server's default type is chosen by creation order, which the snapshot
    // does not carry. The create-item modal always selects an explicit type.
    return { ok: false, code: "entity_type_missing", fieldName: "entityTypeId" };
  }
  const tagIds = uniqueSortedIds(values.tagIds !== undefined ? values.tagIds : template.defaultTagIds);

  const requests: Array<{
    kind: "entity" | "tag" | "entityType" | "template";
    id: string;
    needsVersion?: boolean;
    missingCode?: TemplateDraftErrorCode;
  }> = [{ kind: "template", id: templateId, needsVersion: true, missingCode: "template_missing" }];
  if (parentId) {
    requests.push({ kind: "entity", id: parentId, missingCode: "parent_missing" });
  }
  if (locationId) {
    requests.push({ kind: "entity", id: locationId, missingCode: "location_missing" });
  }
  requests.push({ kind: "entityType", id: entityTypeId, missingCode: "entity_type_missing" });
  for (const tagId of tagIds) {
    requests.push({ kind: "tag", id: tagId, missingCode: "tag_missing" });
  }
  const references = collectReferences(context, adapter, requests);
  if (references.error) {
    return { ok: false, ...references.error };
  }
  if (parentId) {
    const isLocation = snapshotEntityIsLocation(context.snapshot, parentId);
    if (isLocation === false) {
      return { ok: false, code: "parent_missing", recordId: parentId };
    }
  }
  if (locationId) {
    const isLocation = snapshotEntityIsLocation(context.snapshot, locationId);
    if (isLocation === false) {
      return { ok: false, code: "location_missing", recordId: locationId };
    }
  }

  const entityId = options.entityId ?? generateCommandId();
  const templateVersion = references.versionBind ? bindVersionValue(references.versionBind) : template.version;
  if (!templateVersion) {
    return { ok: false, code: "template_missing", recordId: templateId };
  }
  const basis: Record<string, unknown> = {
    ...structuredClone(template),
    version: templateVersion,
  };

  const fields: OfflineSnapshotField[] = template.fields.map(field => ({
    id: generateCommandId(),
    type: field.type,
    name: field.name,
    textValue: field.textValue,
    numberValue: field.numberValue,
    booleanValue: field.booleanValue,
    timeValue: field.timeValue ?? null,
  }));
  const timestamp = (options.now?.() ?? new Date()).toISOString();
  const localEntity = {
    id: entityId,
    assetId: "",
    name,
    description,
    notes,
    quantity,
    insured: template.defaultInsured,
    archived: false,
    createdAt: timestamp,
    updatedAt: timestamp,
    parentId,
    locationId,
    entityTypeId,
    tagIds,
    serialNumber: "",
    modelNumber: template.defaultModelNumber,
    manufacturer: template.defaultManufacturer,
    purchaseDate: null,
    purchaseFrom: "",
    purchasePrice: 0,
    soldDate: null,
    soldTo: "",
    soldPrice: 0,
    soldNotes: "",
    lifetimeWarranty: template.defaultLifetimeWarranty,
    warrantyExpires: null,
    warrantyDetails: template.defaultWarrantyDetails,
    fields,
    attachments: [],
  };
  const payload = {
    entityId,
    templateId,
    templateVersion,
    templateBasis: basis,
    values: {
      name,
      description,
      quantity,
      parentId,
      locationId,
      entityTypeId,
      tagIds,
    },
  };
  const draft: OfflineOperationDraft = {
    commandId: options.commandId ?? generateCommandId(),
    batchId: null,
    type: "entity.createFromTemplate",
    intent: payload,
    localEffect: { kind: "entity.createFromTemplate", entity: localEntity },
    dependsOn: references.dependsOn,
    resolvedWire: null,
    outgoingFileIds: [],
  };
  return { ok: true, draft, recordId: entityId, dependsOn: references.dependsOn };
}
