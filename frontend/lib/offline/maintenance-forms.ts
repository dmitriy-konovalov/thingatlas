import type { OfflineCommandEnvelope, OfflineOperationDraft, StoredOfflineOperation } from "./write-queue";

export const MAINTENANCE_NAME_MAX_LENGTH = 255;
export const MAINTENANCE_DESCRIPTION_MAX_LENGTH = 2500;

export interface MaintenanceRecordInput {
  id: string;
  version?: string;
  entityId: string;
  completedDate: string | null;
  scheduledDate: string | null;
  name: string;
  description: string;
  cost: string;
}

export interface MaintenanceWriteValues {
  completedDate: string | null;
  scheduledDate: string | null;
  name: string;
  description: string;
  cost: string;
}

export type MaintenanceDraftBuildResult = { ok: true; draft: OfflineOperationDraft } | { ok: false; reason: string };

function nonEmptyString(value: unknown): value is string {
  return typeof value === "string" && value.trim() !== "";
}

function normalizeDate(value: string | null | undefined): string | null {
  if (typeof value !== "string") {
    return null;
  }
  const trimmed = value.trim();
  return trimmed === "" ? null : trimmed;
}

/**
 * Normalize a form cost into the contract decimal string. Empty input uses the
 * REST default of zero; non-numeric or infinite values are rejected rather
 * than silently saved as a different amount.
 */
export function normalizeMaintenanceCostInput(raw: string | number | null | undefined): string | null {
  const text = raw === null || raw === undefined ? "" : String(raw).trim();
  if (text === "") {
    return "0";
  }
  const value = Number(text);
  if (!Number.isFinite(value)) {
    return null;
  }
  return String(value);
}

export function normalizeMaintenanceWriteValues(input: {
  completedDate?: string | null;
  scheduledDate?: string | null;
  name?: string;
  description?: string;
  cost?: string | number | null;
}): { ok: true; values: MaintenanceWriteValues } | { ok: false; reason: string } {
  const name = input.name ?? "";
  if (!nonEmptyString(name) || [...name].length > MAINTENANCE_NAME_MAX_LENGTH) {
    return { ok: false, reason: "invalid_name" };
  }
  const description = input.description ?? "";
  if ([...description].length > MAINTENANCE_DESCRIPTION_MAX_LENGTH) {
    return { ok: false, reason: "description_too_long" };
  }
  const cost = normalizeMaintenanceCostInput(input.cost);
  if (cost === null) {
    return { ok: false, reason: "invalid_cost" };
  }
  const completedDate = normalizeDate(input.completedDate);
  const scheduledDate = normalizeDate(input.scheduledDate);
  if (completedDate === null && scheduledDate === null) {
    return { ok: false, reason: "maintenance_dates_required" };
  }
  return {
    ok: true,
    values: {
      completedDate,
      scheduledDate,
      name,
      description,
      cost,
    },
  };
}

function operationTargetsEntity(operation: StoredOfflineOperation, entityId: string): boolean {
  const effect = operation.localEffect;
  const intent = operation.intent as Record<string, unknown>;
  return (
    effect.entityId === entityId ||
    effect.entity?.id === entityId ||
    intent.entityId === entityId ||
    intent.sourceId === entityId ||
    intent.newEntityId === entityId
  );
}

function operationTargetsMaintenance(operation: StoredOfflineOperation, maintenanceId: string): boolean {
  const effect = operation.localEffect;
  const intent = operation.intent as Record<string, unknown>;
  return (
    effect.maintenanceEntry?.id === maintenanceId ||
    effect.maintenanceId === maintenanceId ||
    intent.maintenanceId === maintenanceId
  );
}

function sortedOperations(operations: readonly StoredOfflineOperation[]): StoredOfflineOperation[] {
  return [...operations].sort(
    (left, right) => left.sequence - right.sequence || left.commandId.localeCompare(right.commandId)
  );
}

function pendingEntityCreateDependencies(operations: readonly StoredOfflineOperation[], entityId: string): string[] {
  const dependsOn: string[] = [];
  for (const operation of sortedOperations(operations)) {
    if (operation.status === "accepted" || operation.type !== "entity.create") {
      continue;
    }
    if (operationTargetsEntity(operation, entityId) && !dependsOn.includes(operation.commandId)) {
      dependsOn.push(operation.commandId);
    }
  }
  return dependsOn;
}

function entityDeletePending(operations: readonly StoredOfflineOperation[], entityId: string): boolean {
  return operations.some(
    operation =>
      operation.status !== "accepted" &&
      operation.type === "entity.delete" &&
      operationTargetsEntity(operation, entityId)
  );
}

function pendingMaintenanceDependencies(
  operations: readonly StoredOfflineOperation[],
  maintenanceId: string
): { dependsOn: string[]; versionBindCommandId: string | null } {
  const dependsOn: string[] = [];
  let versionBindCommandId: string | null = null;
  for (const operation of sortedOperations(operations)) {
    if (operation.status === "accepted" || !operationTargetsMaintenance(operation, maintenanceId)) {
      continue;
    }
    if (!dependsOn.includes(operation.commandId)) {
      dependsOn.push(operation.commandId);
    }
    if (operation.type === "maintenance.create" || operation.type === "maintenance.update") {
      versionBindCommandId = operation.commandId;
    }
  }
  return { dependsOn, versionBindCommandId };
}

export function buildMaintenanceCreateDraft(
  input: {
    maintenanceId: string;
    entityId: string;
    commandId: string;
    batchId?: string | null;
    entityAvailable: boolean;
    values: MaintenanceWriteValues;
  },
  operations: readonly StoredOfflineOperation[] = []
): MaintenanceDraftBuildResult {
  if (!input.entityAvailable) {
    return { ok: false, reason: "target_missing" };
  }
  if (entityDeletePending(operations, input.entityId)) {
    return { ok: false, reason: "target_missing" };
  }
  if (!nonEmptyString(input.values.name) || [...input.values.name].length > MAINTENANCE_NAME_MAX_LENGTH) {
    return { ok: false, reason: "invalid_name" };
  }
  if ([...input.values.description].length > MAINTENANCE_DESCRIPTION_MAX_LENGTH) {
    return { ok: false, reason: "description_too_long" };
  }
  const cost = normalizeMaintenanceCostInput(input.values.cost);
  if (cost === null) {
    return { ok: false, reason: "invalid_cost" };
  }
  const completedDate = normalizeDate(input.values.completedDate);
  const scheduledDate = normalizeDate(input.values.scheduledDate);
  if (completedDate === null && scheduledDate === null) {
    return { ok: false, reason: "maintenance_dates_required" };
  }
  const localeEntry = {
    id: input.maintenanceId,
    entityId: input.entityId,
    completedDate,
    scheduledDate,
    name: input.values.name,
    description: input.values.description,
    cost,
  };
  const dependsOn = pendingEntityCreateDependencies(operations, input.entityId).filter(
    commandId => commandId !== input.commandId
  );
  return {
    ok: true,
    draft: {
      commandId: input.commandId,
      batchId: input.batchId ?? null,
      type: "maintenance.create",
      intent: {
        maintenanceId: input.maintenanceId,
        entityId: input.entityId,
        completedDate,
        scheduledDate,
        name: input.values.name,
        description: input.values.description,
        cost,
      },
      localEffect: {
        kind: "maintenance.create",
        maintenanceId: input.maintenanceId,
        entityId: input.entityId,
        maintenanceEntry: localeEntry,
      },
      dependsOn,
    },
  };
}

function currentMaintenanceValues(current: MaintenanceRecordInput): MaintenanceWriteValues {
  return {
    completedDate: normalizeDate(current.completedDate),
    scheduledDate: normalizeDate(current.scheduledDate),
    name: current.name,
    description: current.description,
    cost: current.cost,
  };
}

export function buildMaintenanceUpdateDraft(
  input: {
    commandId: string;
    current: MaintenanceRecordInput | null;
    values: Partial<{
      completedDate: string | null;
      scheduledDate: string | null;
      name: string;
      description: string;
      cost: string | number | null;
    }>;
    operations?: readonly StoredOfflineOperation[];
  },
  operations: readonly StoredOfflineOperation[] = input.operations ?? []
): MaintenanceDraftBuildResult {
  if (!input.current) {
    return { ok: false, reason: "target_missing" };
  }
  const current = currentMaintenanceValues(input.current);
  const set: Record<string, unknown> = {};
  const expected: Record<string, unknown> = {};

  if (input.values.completedDate !== undefined) {
    const desired = normalizeDate(input.values.completedDate);
    if (desired !== current.completedDate) {
      set.completedDate = desired;
      expected.completedDate = current.completedDate;
    }
  }
  if (input.values.scheduledDate !== undefined) {
    const desired = normalizeDate(input.values.scheduledDate);
    if (desired !== current.scheduledDate) {
      set.scheduledDate = desired;
      expected.scheduledDate = current.scheduledDate;
    }
  }
  if (input.values.name !== undefined && input.values.name !== current.name) {
    set.name = input.values.name;
    expected.name = current.name;
  }
  if (input.values.description !== undefined && input.values.description !== current.description) {
    set.description = input.values.description;
    expected.description = current.description;
  }
  if (input.values.cost !== undefined) {
    const desired = normalizeMaintenanceCostInput(input.values.cost);
    if (desired === null) {
      return { ok: false, reason: "invalid_cost" };
    }
    if (desired !== current.cost) {
      set.cost = desired;
      expected.cost = current.cost;
    }
  }
  if (Object.keys(set).length === 0) {
    return { ok: false, reason: "unchanged" };
  }
  const merged: MaintenanceWriteValues = {
    completedDate: "completedDate" in set ? (set.completedDate as string | null) : current.completedDate,
    scheduledDate: "scheduledDate" in set ? (set.scheduledDate as string | null) : current.scheduledDate,
    name: "name" in set ? (set.name as string) : current.name,
    description: "description" in set ? (set.description as string) : current.description,
    cost: "cost" in set ? (set.cost as string) : current.cost,
  };
  const normalized = normalizeMaintenanceWriteValues(merged);
  if (!normalized.ok) {
    return normalized;
  }
  const dependencies = pendingMaintenanceDependencies(operations, input.current.id);
  return {
    ok: true,
    draft: {
      commandId: input.commandId,
      batchId: null,
      type: "maintenance.update",
      intent: {
        maintenanceId: input.current.id,
        set,
        expected,
      },
      localEffect: {
        kind: "maintenance.update",
        maintenanceId: input.current.id,
        entityId: input.current.entityId,
        set,
        expected,
      },
      dependsOn: dependencies.dependsOn.filter(commandId => commandId !== input.commandId),
    },
  };
}

export function buildMaintenanceCompleteDraft(
  input: {
    commandId: string;
    current: MaintenanceRecordInput | null;
    completedDate: string;
    operations?: readonly StoredOfflineOperation[];
  },
  operations: readonly StoredOfflineOperation[] = input.operations ?? []
): MaintenanceDraftBuildResult {
  if (input.current?.completedDate?.trim()) {
    return { ok: false, reason: "unchanged" };
  }
  return buildMaintenanceUpdateDraft(
    {
      commandId: input.commandId,
      current: input.current,
      values: { completedDate: input.completedDate },
    },
    operations
  );
}

export function buildMaintenanceDeleteDraft(input: {
  commandId: string;
  current: MaintenanceRecordInput | null;
  operations?: readonly StoredOfflineOperation[];
}): MaintenanceDraftBuildResult {
  if (!input.current) {
    return { ok: false, reason: "target_missing" };
  }
  const operations = input.operations ?? [];
  const alreadyDeleted = operations.some(
    operation =>
      operation.status !== "accepted" &&
      operation.type === "maintenance.delete" &&
      operationTargetsMaintenance(operation, input.current!.id)
  );
  if (alreadyDeleted) {
    return { ok: false, reason: "target_missing" };
  }
  const dependencies = pendingMaintenanceDependencies(operations, input.current.id);
  const expectedVersion: unknown =
    dependencies.versionBindCommandId !== null
      ? {
          $bind: {
            commandId: dependencies.versionBindCommandId,
            records: "maintenanceEntries",
            recordId: input.current.id,
            field: "version",
          },
        }
      : input.current.version;
  if (typeof expectedVersion !== "string" || expectedVersion.trim() === "") {
    if (dependencies.versionBindCommandId === null) {
      return { ok: false, reason: "target_missing" };
    }
  }
  return {
    ok: true,
    draft: {
      commandId: input.commandId,
      batchId: null,
      type: "maintenance.delete",
      intent: {
        maintenanceId: input.current.id,
        expectedVersion,
      },
      localEffect: {
        kind: "maintenance.delete",
        maintenanceId: input.current.id,
        entityId: input.current.entityId,
        maintenanceEntry: {
          id: input.current.id,
          entityId: input.current.entityId,
          completedDate: normalizeDate(input.current.completedDate),
          scheduledDate: normalizeDate(input.current.scheduledDate),
          name: input.current.name,
          description: input.current.description,
          cost: input.current.cost,
        },
      },
      dependsOn: dependencies.dependsOn.filter(commandId => commandId !== input.commandId),
    },
  };
}

export function maintenanceRecordFromSnapshotEntry(
  entry:
    | {
        id: string;
        version?: string;
        entityId: string;
        completedDate: string | null;
        scheduledDate: string | null;
        name: string;
        description: string;
        cost: string;
      }
    | null
    | undefined
): MaintenanceRecordInput | null {
  if (!entry) {
    return null;
  }
  return {
    id: entry.id,
    version: entry.version,
    entityId: entry.entityId,
    completedDate: entry.completedDate,
    scheduledDate: entry.scheduledDate,
    name: entry.name,
    description: entry.description,
    cost: entry.cost,
  };
}

/** Envelope payload helper shared with tests and optional local diagnostics. */
export function maintenanceCommandPayload(
  type: "maintenance.create" | "maintenance.update" | "maintenance.delete",
  draft: OfflineOperationDraft
): OfflineCommandEnvelope["payload"] {
  return { type, ...draft.intent } as OfflineCommandEnvelope["payload"];
}
