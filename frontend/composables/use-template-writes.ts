import type {
  EntityOut,
  EntityTemplateCreate,
  EntityTemplateCreateItemRequest,
  EntityTemplateOut,
  EntityTemplateUpdate,
  TemplateField,
} from "~~/lib/api/types/data-contracts";
import type { OfflineCommandType } from "~~/lib/offline/write-interface";
import { submitCollectionWrite } from "~~/lib/offline/write-interface";
import {
  buildCreateEntityFromTemplateDraft,
  buildTemplateCreateDraft,
  buildTemplateDeleteDraft,
  buildTemplateUpdateDraft,
  type CreateEntityFromTemplateValues,
  type TemplateDraftBuildResult,
  type TemplateWriteContext,
  type TemplateWriteInput,
} from "~~/lib/offline/template-writes";
import { EMPTY_TEMPLATE_FIELD_TIME } from "~/lib/template-fields";
import { useOfflineMode } from "./use-offline-mode";
import { useUserApi } from "./use-api";
import { useViewPreferences } from "./use-preferences";

const NIL_UUID = "00000000-0000-0000-0000-000000000000";

export interface TemplateWriteOnlineResult<T> {
  data?: T;
  error?: unknown;
  status?: number;
}

export type TemplateWriteOutcome<T> =
  | { kind: "queued"; recordId: string }
  | { kind: "online"; result: TemplateWriteOnlineResult<T> }
  | { kind: "failed"; reason: string; code?: string; recordId?: string };

export interface TemplateCreateItemFormValues {
  name: string;
  description: string;
  quantity: number;
  parentId: string | null;
  locationId: string | null;
  entityTypeId: string;
  tagIds: string[];
}

function normalizeFieldForApi(field: TemplateWriteInput["fields"][number]): TemplateField {
  const numberValue = field.numberValue ?? 0;
  return {
    id: field.id && field.id !== NIL_UUID ? field.id : NIL_UUID,
    type: field.type || "text",
    name: field.name,
    textValue: field.textValue ?? "",
    numberValue: Number.isFinite(numberValue) ? Math.trunc(numberValue) : 0,
    booleanValue: Boolean(field.booleanValue),
    timeValue: field.timeValue ?? EMPTY_TEMPLATE_FIELD_TIME,
  };
}

export function templateInputToApiCreate(input: TemplateWriteInput): EntityTemplateCreate {
  return {
    name: input.name,
    description: input.description ?? "",
    notes: input.notes ?? "",
    defaultQuantity: input.defaultQuantity,
    defaultInsured: Boolean(input.defaultInsured),
    defaultName: input.defaultName ?? "",
    defaultDescription: input.defaultDescription ?? "",
    defaultManufacturer: input.defaultManufacturer ?? "",
    defaultModelNumber: input.defaultModelNumber ?? "",
    defaultLifetimeWarranty: Boolean(input.defaultLifetimeWarranty),
    defaultWarrantyDetails: input.defaultWarrantyDetails ?? "",
    defaultLocationId: input.defaultLocationId,
    defaultTagIds: [...(input.defaultTagIds ?? [])],
    includeWarrantyFields: Boolean(input.includeWarrantyFields),
    includePurchaseFields: Boolean(input.includePurchaseFields),
    includeSoldFields: Boolean(input.includeSoldFields),
    fields: input.fields.map(normalizeFieldForApi),
  };
}

export function templateInputToApiUpdate(templateId: string, input: TemplateWriteInput): EntityTemplateUpdate {
  return {
    id: templateId,
    ...templateInputToApiCreate(input),
  };
}

function normalizeOnlineResult<T>(result: unknown): TemplateWriteOnlineResult<T> {
  if (typeof result === "object" && result !== null) {
    const typed = result as { data?: T; error?: unknown; status?: number };
    return { data: typed.data, error: typed.error, status: typed.status };
  }
  return { error: result };
}

async function callOnline<T>(fallback: () => Promise<unknown>): Promise<TemplateWriteOutcome<T>> {
  try {
    return { kind: "online", result: normalizeOnlineResult<T>(await fallback()) };
  } catch (error) {
    return { kind: "online", result: { error } };
  }
}

export function templateWriteErrorTranslationKey(outcome: { reason?: string; code?: string }): string {
  const code = outcome.code ?? outcome.reason ?? "unknown";
  const builderCodes = new Set([
    "name_required",
    "field_invalid",
    "quantity_invalid",
    "location_missing",
    "tag_missing",
    "entity_type_missing",
    "parent_missing",
    "template_missing",
  ]);
  if (builderCodes.has(code)) {
    return `offline.templates.errors.${code}`;
  }
  return `offline.queue.reasons.${code}`;
}

export function templateWriteFailed(outcome: TemplateWriteOutcome<unknown>): outcome is {
  kind: "failed";
  reason: string;
  code?: string;
  recordId?: string;
} {
  return outcome.kind === "failed";
}

function onlineResultFailed<T>(outcome: TemplateWriteOutcome<T>): boolean {
  return outcome.kind === "online" && Boolean(outcome.result.error);
}

export function useTemplateWrites() {
  const offline = useOfflineMode();
  const preferences = useViewPreferences();
  const api = useUserApi();

  function currentCollectionId(): string | null {
    return offline.activeCollectionId.value ?? preferences.value.collectionId ?? null;
  }

  async function runQueuedOrOnline<T>(
    type: OfflineCommandType,
    buildDraft: (context: TemplateWriteContext) => TemplateDraftBuildResult,
    onlineFallback: () => Promise<unknown>
  ): Promise<TemplateWriteOutcome<T>> {
    const client = offline.getClient();
    const collectionId = currentCollectionId();
    if (!client || !collectionId) {
      return callOnline(onlineFallback);
    }
    let availability: Awaited<ReturnType<typeof client.checkWriteAvailability>>;
    try {
      availability = await client.checkWriteAvailability(collectionId, { type });
    } catch {
      return callOnline(onlineFallback);
    }
    if (!availability.available) {
      if (
        availability.reason === "not_saved" ||
        availability.reason === "not_write_prepared" ||
        availability.reason === "unsupported_operation"
      ) {
        return callOnline(onlineFallback);
      }
      return { kind: "failed", reason: availability.reason ?? "not_write_prepared" };
    }
    const view = await client.getLocalView(collectionId).catch(() => null);
    if (!view?.snapshot) {
      return { kind: "failed", reason: "not_write_prepared" };
    }
    const built = buildDraft({ snapshot: view.snapshot, operations: view.operations });
    if (!built.ok) {
      return {
        kind: "failed",
        reason: built.code,
        code: built.code,
        recordId: built.recordId,
      };
    }
    const saved = await submitCollectionWrite(client, {
      collectionId,
      draft: built.draft,
    });
    if (saved.kind === "queued") {
      await offline.refresh().catch(() => undefined);
      return { kind: "queued", recordId: built.recordId };
    }
    if (saved.kind === "failed") {
      return { kind: "failed", reason: saved.reason };
    }
    return { kind: "online", result: normalizeOnlineResult<T>(saved.result) };
  }

  async function createTemplate(input: TemplateWriteInput): Promise<TemplateWriteOutcome<EntityTemplateOut>> {
    return runQueuedOrOnline<EntityTemplateOut>(
      "template.create",
      context => buildTemplateCreateDraft(input, context),
      () => api.templates.create(templateInputToApiCreate(input))
    );
  }

  async function updateTemplate(
    templateId: string,
    input: TemplateWriteInput
  ): Promise<TemplateWriteOutcome<EntityTemplateOut>> {
    return runQueuedOrOnline<EntityTemplateOut>(
      "template.update",
      context => buildTemplateUpdateDraft(templateId, input, context),
      () => api.templates.update(templateId, templateInputToApiUpdate(templateId, input))
    );
  }

  async function deleteTemplate(templateId: string): Promise<TemplateWriteOutcome<void>> {
    return runQueuedOrOnline<void>(
      "template.delete",
      context => buildTemplateDeleteDraft(templateId, context),
      () => api.templates.delete(templateId)
    );
  }

  async function createItemFromTemplate(
    templateId: string,
    values: TemplateCreateItemFormValues
  ): Promise<TemplateWriteOutcome<EntityOut>> {
    const draftValues: CreateEntityFromTemplateValues = {
      name: values.name,
      description: values.description,
      quantity: values.quantity,
      parentId: values.parentId,
      locationId: values.locationId,
      entityTypeId: values.entityTypeId,
      tagIds: values.tagIds,
    };
    const onlineRequest: EntityTemplateCreateItemRequest = {
      name: values.name,
      description: values.description,
      parentId: values.parentId ?? "",
      locationId: values.locationId,
      entityTypeId: values.entityTypeId,
      tagIds: values.tagIds,
      quantity: values.quantity,
    };
    return runQueuedOrOnline<EntityOut>(
      "entity.createFromTemplate",
      context => buildCreateEntityFromTemplateDraft(templateId, draftValues, context),
      () => api.templates.createItem(templateId, onlineRequest)
    );
  }

  return {
    createTemplate,
    updateTemplate,
    deleteTemplate,
    createItemFromTemplate,
    onlineResultFailed,
  };
}
