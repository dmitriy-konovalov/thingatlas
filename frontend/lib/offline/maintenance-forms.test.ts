import { describe, expect, test } from "vitest";
import { writePreparedSnapshotFixture } from "../../test/support/offline-write-fixtures";
import {
  buildMaintenanceCompleteDraft,
  buildMaintenanceCreateDraft,
  buildMaintenanceDeleteDraft,
  buildMaintenanceUpdateDraft,
  normalizeMaintenanceCostInput,
  normalizeMaintenanceWriteValues,
  type MaintenanceRecordInput,
  type MaintenanceWriteValues,
} from "./maintenance-forms";
import type { StoredOfflineOperation } from "./write-queue";

const ENTITY_ID = "44444444-4444-4444-8444-444444444444";
const MAINTENANCE_ID = "20202020-2020-4202-8202-202020202020";

function values(overrides: Partial<MaintenanceWriteValues> = {}): MaintenanceWriteValues {
  return {
    completedDate: null,
    scheduledDate: "2027-02-01",
    name: "Lubricate chuck",
    description: "Light oil",
    cost: "0",
    ...overrides,
  };
}

function current(overrides: Partial<MaintenanceRecordInput> = {}): MaintenanceRecordInput {
  return {
    id: MAINTENANCE_ID,
    version: "ver_01",
    entityId: ENTITY_ID,
    completedDate: null,
    scheduledDate: "2027-02-01",
    name: "Lubricate chuck",
    description: "Light oil",
    cost: "0",
    ...overrides,
  };
}

function operation(overrides: Partial<StoredOfflineOperation> & Pick<StoredOfflineOperation, "commandId" | "type">) {
  const snapshot = writePreparedSnapshotFixture();
  const { commandId, type, ...rest } = overrides;
  return {
    operationVersion: 1,
    batchId: null,
    scope: {
      instanceId: "https://atlas.example.com",
      principalId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
      collectionId: snapshot.collectionId,
    },
    membershipId: snapshot.write!.membershipId,
    instanceEpoch: snapshot.write!.instanceEpoch,
    intent: {},
    dependsOn: [],
    resolvedWire: null,
    localEffect: { kind: type },
    outgoingFileIds: [],
    status: "pending",
    inflight: null,
    lastError: null,
    result: null,
    instanceId: "https://atlas.example.com",
    principalId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    collectionId: snapshot.collectionId,
    sequence: 1,
    ...rest,
    commandId,
    type,
  } as StoredOfflineOperation;
}

describe("maintenance offline drafts", () => {
  test("create draft uses client IDs, canonical fields and a server-visible local entry", () => {
    const built = buildMaintenanceCreateDraft({
      maintenanceId: MAINTENANCE_ID,
      entityId: ENTITY_ID,
      commandId: "command-create",
      entityAvailable: true,
      values: values({ cost: "12.50" }),
    });
    expect(built.ok).toBe(true);
    if (!built.ok) return;
    expect(built.draft.type).toBe("maintenance.create");
    expect(built.draft.intent).toEqual({
      maintenanceId: MAINTENANCE_ID,
      entityId: ENTITY_ID,
      completedDate: null,
      scheduledDate: "2027-02-01",
      name: "Lubricate chuck",
      description: "Light oil",
      cost: "12.5",
    });
    expect(built.draft.localEffect).toEqual({
      kind: "maintenance.create",
      maintenanceId: MAINTENANCE_ID,
      entityId: ENTITY_ID,
      maintenanceEntry: {
        id: MAINTENANCE_ID,
        entityId: ENTITY_ID,
        completedDate: null,
        scheduledDate: "2027-02-01",
        name: "Lubricate chuck",
        description: "Light oil",
        cost: "12.5",
      },
    });
  });

  test("create depends on a pending local entity create and refuses unavailable or deleted items", () => {
    const pendingCreate = operation({
      commandId: "entity-create",
      type: "entity.create",
      intent: { entityId: ENTITY_ID },
    });
    const built = buildMaintenanceCreateDraft(
      {
        maintenanceId: MAINTENANCE_ID,
        entityId: ENTITY_ID,
        commandId: "maintenance-create",
        entityAvailable: true,
        values: values(),
      },
      [pendingCreate]
    );
    expect(built.ok).toBe(true);
    if (built.ok) {
      expect(built.draft.dependsOn).toEqual(["entity-create"]);
    }

    const pendingTemplateEntity = {
      ...writePreparedSnapshotFixture().entities[0]!,
      id: ENTITY_ID,
    };
    const localCreates = [
      ["entity.createFromTemplate", { kind: "entity.createFromTemplate", entity: pendingTemplateEntity }],
      ["entity.duplicate", { kind: "entity.duplicate", newEntityId: ENTITY_ID }],
    ] as const;
    for (const [type, localEffect] of localCreates) {
      const pendingLocalCreate = operation({
        commandId: `pending-${type}`,
        type,
        intent: { entityId: ENTITY_ID },
        localEffect,
      });
      const dependent = buildMaintenanceCreateDraft(
        {
          maintenanceId: MAINTENANCE_ID,
          entityId: ENTITY_ID,
          commandId: "maintenance-create",
          entityAvailable: true,
          values: values(),
        },
        [pendingLocalCreate]
      );
      expect(dependent.ok).toBe(true);
      if (dependent.ok) {
        expect(dependent.draft.dependsOn).toEqual([`pending-${type}`]);
      }
    }

    expect(
      buildMaintenanceCreateDraft({
        maintenanceId: MAINTENANCE_ID,
        entityId: ENTITY_ID,
        commandId: "maintenance-create",
        entityAvailable: false,
        values: values(),
      })
    ).toEqual({ ok: false, reason: "target_missing" });

    const pendingDelete = operation({
      commandId: "entity-delete",
      type: "entity.delete",
      intent: { entityId: ENTITY_ID },
    });
    expect(
      buildMaintenanceCreateDraft(
        {
          maintenanceId: MAINTENANCE_ID,
          entityId: ENTITY_ID,
          commandId: "maintenance-create",
          entityAvailable: true,
          values: values(),
        },
        [pendingDelete]
      )
    ).toEqual({ ok: false, reason: "target_missing" });
  });

  test("create accepts multiple items with a shared batch ID and keeps independent commands", () => {
    const first = buildMaintenanceCreateDraft({
      maintenanceId: "20202020-2020-4202-8202-202020202021",
      entityId: ENTITY_ID,
      commandId: "command-one",
      batchId: "batch-id",
      entityAvailable: true,
      values: values(),
    });
    const second = buildMaintenanceCreateDraft({
      maintenanceId: "20202020-2020-4202-8202-202020202022",
      entityId: "44444444-4444-4444-8444-444444444445",
      commandId: "command-two",
      batchId: "batch-id",
      entityAvailable: true,
      values: values(),
    });
    expect(first.ok && second.ok).toBe(true);
    if (first.ok && second.ok) {
      expect(first.draft.batchId).toBe("batch-id");
      expect(second.draft.batchId).toBe("batch-id");
      expect(first.draft.commandId).not.toBe(second.draft.commandId);
    }
  });

  test.each([
    [values({ completedDate: null, scheduledDate: null }), "maintenance_dates_required"],
    [values({ name: "  " }), "invalid_name"],
    [values({ description: "x".repeat(2501) }), "description_too_long"],
    [values({ cost: "abc" }), "invalid_cost"],
  ])("create validates form values before saving: %o", (input, reason) => {
    expect(
      buildMaintenanceCreateDraft({
        maintenanceId: MAINTENANCE_ID,
        entityId: ENTITY_ID,
        commandId: "command",
        entityAvailable: true,
        values: input,
      })
    ).toEqual({ ok: false, reason });
  });

  test("update sends only addressed changed fields and preserves independent values", () => {
    const built = buildMaintenanceUpdateDraft({
      commandId: "command-update",
      current: current(),
      values: {
        completedDate: null,
        scheduledDate: "2027-02-01",
        name: "Renamed chuck",
        description: "Light oil",
        cost: "0",
      },
    });
    expect(built.ok).toBe(true);
    if (!built.ok) return;
    expect(built.draft.intent).toEqual({
      maintenanceId: MAINTENANCE_ID,
      set: { name: "Renamed chuck" },
      expected: { name: "Lubricate chuck" },
    });
    expect(built.draft.localEffect).toEqual({
      kind: "maintenance.update",
      maintenanceId: MAINTENANCE_ID,
      entityId: ENTITY_ID,
      set: { name: "Renamed chuck" },
      expected: { name: "Lubricate chuck" },
    });
  });

  test("update returns unchanged when the form has no differences and validates the merged result", () => {
    expect(
      buildMaintenanceUpdateDraft({
        commandId: "command-update",
        current: current(),
        values: values(),
      })
    ).toEqual({ ok: false, reason: "unchanged" });

    expect(
      buildMaintenanceUpdateDraft({
        commandId: "command-update",
        current: current({ completedDate: "2027-02-02" }),
        values: { completedDate: null, scheduledDate: null },
      })
    ).toEqual({ ok: false, reason: "maintenance_dates_required" });
  });

  test("mark completed changes only completedDate and depends on pending entry commands", () => {
    const pendingCreate = operation({
      commandId: "maintenance-create",
      type: "maintenance.create",
      intent: { maintenanceId: MAINTENANCE_ID },
    });
    const built = buildMaintenanceCompleteDraft(
      {
        commandId: "command-complete",
        current: current({ version: undefined }),
        completedDate: "2026-12-25",
      },
      [pendingCreate]
    );
    expect(built.ok).toBe(true);
    if (!built.ok) return;
    expect(built.draft.intent).toEqual({
      maintenanceId: MAINTENANCE_ID,
      set: { completedDate: "2026-12-25" },
      expected: { completedDate: null },
    });
    expect(built.draft.dependsOn).toEqual(["maintenance-create"]);
  });

  test("delete uses expectedVersion or binds the version from a pending create", () => {
    const direct = buildMaintenanceDeleteDraft({
      commandId: "command-delete",
      current: current(),
    });
    expect(direct.ok).toBe(true);
    if (direct.ok) {
      expect(direct.draft.intent).toEqual({
        maintenanceId: MAINTENANCE_ID,
        expectedVersion: "ver_01",
      });
      expect(direct.draft.localEffect.kind).toBe("maintenance.delete");
    }

    const pendingCreate = operation({
      commandId: "maintenance-create",
      type: "maintenance.create",
      intent: { maintenanceId: MAINTENANCE_ID },
    });
    const pendingUpdate = operation({
      commandId: "maintenance-update",
      type: "maintenance.update",
      sequence: 2,
      intent: { maintenanceId: MAINTENANCE_ID },
    });
    const bound = buildMaintenanceDeleteDraft(
      {
        commandId: "command-delete",
        current: current({ version: undefined }),
      },
      [pendingUpdate, pendingCreate]
    );
    expect(bound.ok).toBe(true);
    if (bound.ok) {
      expect(bound.draft.dependsOn).toEqual(["maintenance-create", "maintenance-update"]);
      expect(bound.draft.intent.expectedVersion).toEqual({
        $bind: {
          commandId: "maintenance-update",
          records: "maintenanceEntries",
          recordId: MAINTENANCE_ID,
          field: "version",
        },
      });
    }

    expect(
      buildMaintenanceDeleteDraft({
        commandId: "command-delete",
        current: current({ version: undefined }),
      })
    ).toEqual({ ok: false, reason: "target_missing" });
  });

  test("normalizes decimal cost strings without accepting non-finite input", () => {
    expect(normalizeMaintenanceCostInput("")).toBe("0");
    expect(normalizeMaintenanceCostInput("12.50")).toBe("12.5");
    expect(normalizeMaintenanceCostInput("-2.5")).toBe("-2.5");
    expect(normalizeMaintenanceCostInput("abc")).toBeNull();
    expect(normalizeMaintenanceCostInput("Infinity")).toBeNull();
    expect(normalizeMaintenanceWriteValues(values({ cost: "7.0" }))).toEqual({
      ok: true,
      values: values({ cost: "7" }),
    });
  });
});
