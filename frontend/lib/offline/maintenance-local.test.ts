import { describe, expect, test } from "vitest";
import { writePreparedSnapshotFixture } from "../../test/support/offline-write-fixtures";
import { MaintenanceFilterStatus } from "../api/types/data-contracts";
import { OfflineCollectionReader } from "./collection-reader";
import { applyLocalEffect } from "./overlay";
import type { OfflineSnapshotV1 } from "./types";
import type { OfflineWriteSnapshot } from "./write-queue";

const ENTITY_ID = "44444444-4444-4444-8444-444444444444";
const MAINTENANCE_ID = "15151515-1515-4151-8151-151515151515";

function snapshot(): OfflineWriteSnapshot & OfflineSnapshotV1 {
  return structuredClone(writePreparedSnapshotFixture()) as OfflineWriteSnapshot & OfflineSnapshotV1;
}

describe("offline maintenance reading and local effects", () => {
  test("lists maintenance entries with linked item visibility and filters by status", () => {
    const source = snapshot();
    const secondID = "23232323-2323-4232-8232-232323232323";
    source.maintenanceEntries!.push({
      id: secondID,
      version: "ver_02",
      entityId: ENTITY_ID,
      completedDate: "2026-12-20",
      scheduledDate: null,
      name: "Completed check",
      description: "",
      cost: "15.5",
    });
    const reader = new OfflineCollectionReader(source);

    const scheduled = reader.getAllMaintenance(MaintenanceFilterStatus.MaintenanceFilterStatusScheduled);
    expect(scheduled.map(entry => entry.id)).toEqual([MAINTENANCE_ID]);
    expect(scheduled[0]).toMatchObject({
      itemID: ENTITY_ID,
      itemName: "Cordless drill",
      itemAvailable: true,
      scheduledDate: "2027-01-15",
      completedDate: "",
      cost: "0",
    });

    const completed = reader.getAllMaintenance(MaintenanceFilterStatus.MaintenanceFilterStatusCompleted);
    expect(completed.map(entry => entry.id)).toEqual([secondID]);
    expect(completed[0]?.completedDate).toBe("2026-12-20");

    expect(reader.getAllMaintenance(MaintenanceFilterStatus.MaintenanceFilterStatusBoth)).toHaveLength(2);
    expect(reader.getItemMaintenance(ENTITY_ID, MaintenanceFilterStatus.MaintenanceFilterStatusBoth)).toHaveLength(2);
    expect(reader.getItemMaintenance("99999999-9999-4999-8999-999999999999")).toEqual([]);
  });

  test("reports an unavailable linked item explicitly when the entity is absent from the copy", () => {
    const source = snapshot();
    source.entities = source.entities.filter(entity => entity.id !== ENTITY_ID);
    const reader = new OfflineCollectionReader(source);
    const entries = reader.getAllMaintenance();
    expect(entries).toHaveLength(1);
    expect(entries[0]).toMatchObject({
      id: MAINTENANCE_ID,
      itemID: ENTITY_ID,
      itemName: "",
      itemAvailable: false,
    });
    expect(reader.hasMaintenanceEntity(ENTITY_ID)).toBe(false);
  });

  test("local entity deletion removes its maintenance entries like the server cascade", () => {
    const source = snapshot();
    expect(source.maintenanceEntries!.map(entry => entry.id)).toEqual([MAINTENANCE_ID]);
    applyLocalEffect(source, { kind: "entity.delete", entityId: ENTITY_ID });
    expect(source.entities.some(entity => entity.id === ENTITY_ID)).toBe(false);
    expect(source.maintenanceEntries!).toEqual([]);
  });

  test("local maintenance create, update and delete effects are visible before acceptance", () => {
    const source = snapshot();
    const localID = "24242424-2424-4242-8242-242424242424";
    applyLocalEffect(source, {
      kind: "maintenance.create",
      maintenanceEntry: {
        id: localID,
        entityId: ENTITY_ID,
        completedDate: null,
        scheduledDate: "2027-03-01",
        name: "Local pending check",
        description: "",
        cost: "0",
      },
    });
    expect(new OfflineCollectionReader(source).getAllMaintenance().map(entry => entry.name)).toContain(
      "Local pending check"
    );

    applyLocalEffect(source, {
      kind: "maintenance.update",
      maintenanceId: localID,
      set: { name: "Local completed check", completedDate: "2026-12-25" },
    });
    expect(source.maintenanceEntries!.find(entry => entry.id === localID)).toMatchObject({
      name: "Local completed check",
      completedDate: "2026-12-25",
      scheduledDate: "2027-03-01",
    });

    applyLocalEffect(source, {
      kind: "maintenance.delete",
      maintenanceId: localID,
    });
    expect(source.maintenanceEntries!.some(entry => entry.id === localID)).toBe(false);
  });
});
