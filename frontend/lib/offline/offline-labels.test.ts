import { describe, expect, test } from "vitest";
import { writePreparedSnapshotFixture } from "../../test/support/offline-write-fixtures";
import { parseQrValue } from "./labels";
import { buildPrintableSnapshot, renderQrSvgDataUrl, resolveOfflineLabelFromView } from "./offline-labels";
import type { OfflineLocalView, StoredOfflineOperation } from "./write-queue";

const snapshot = writePreparedSnapshotFixture();
const DRILL_ID = "44444444-4444-4444-8444-444444444444";
const LOCATION_ID = "88888888-8888-4888-8888-888888888888";

function localView(overrides: Partial<OfflineLocalView> = {}): OfflineLocalView {
  return {
    active: true,
    generation: 1,
    saved: true,
    visible: true,
    writePrepared: true,
    compatibility: null,
    snapshotVersion: snapshot.snapshotVersion,
    hiddenReason: null,
    snapshot,
    confirmedSnapshot: snapshot,
    operations: [],
    overlays: [],
    counts: { pending: 0, paused: 0, conflict: 0, requiresReview: 0, totalOutstanding: 0, accepted: 0 },
    ...overrides,
  };
}

function operation(overrides: Partial<StoredOfflineOperation>): StoredOfflineOperation {
  return {
    instanceId: "https://atlas.example.com",
    principalId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
    collectionId: snapshot.collectionId,
    sequence: 1,
    operationVersion: 1,
    commandId: "cmd-1",
    batchId: null,
    scope: {
      instanceId: "https://atlas.example.com",
      principalId: "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa",
      collectionId: snapshot.collectionId,
    },
    membershipId: snapshot.write!.membershipId,
    instanceEpoch: snapshot.write!.instanceEpoch,
    type: "entity.create",
    intent: {},
    dependsOn: [],
    resolvedWire: null,
    localEffect: { kind: "entity.create" },
    outgoingFileIds: [],
    status: "pending",
    inflight: null,
    lastError: null,
    result: null,
    ...overrides,
  };
}

describe("offline QR labels (#253)", () => {
  test("resolves confirmed item, location and asset labels using current-address rules", () => {
    const view = localView();
    const asset = resolveOfflineLabelFromView(view, {
      type: "asset",
      id: "000-002",
      entityId: DRILL_ID,
      baseURL: "https://atlas.example.com/",
    });
    expect(asset).toEqual({
      printable: true,
      label: {
        kind: "asset",
        entityId: DRILL_ID,
        assetId: "000-002",
        title: "000-002",
        description: "Cordless drill\nLocation: Attic",
        url: "https://atlas.example.com/a/000-002",
      },
    });

    const location = resolveOfflineLabelFromView(view, {
      type: "location",
      id: LOCATION_ID,
      baseURL: "https://atlas.example.com",
    });
    expect(location).toEqual({
      printable: true,
      label: {
        kind: "location",
        entityId: LOCATION_ID,
        assetId: "000-001",
        title: "Attic",
        description: "Homebox Location",
        url: `https://atlas.example.com/location/${LOCATION_ID}`,
      },
    });

    const item = resolveOfflineLabelFromView(view, {
      type: "item",
      id: DRILL_ID,
      baseURL: "https://atlas.example.com",
    });
    expect(item.printable && item.label.url).toBe(`https://atlas.example.com/item/${DRILL_ID}`);
  });

  test("uses the current address even when the collection lists legacy label origins", () => {
    const withLegacy = structuredClone(snapshot);
    withLegacy.collection.legacyLabelOrigins = ["https://homebox.old.example"];
    const asset = resolveOfflineLabelFromView(localView({ snapshot: withLegacy, confirmedSnapshot: withLegacy }), {
      type: "asset",
      id: "000-002",
      entityId: DRILL_ID,
      baseURL: "https://atlas.example.com",
    });
    expect(asset.printable && asset.label.url).toBe("https://atlas.example.com/a/000-002");
    expect(asset.printable && asset.label.url).not.toContain("homebox.old.example");
    // Old labels remain parseable for this collection.
    expect(
      parseQrValue("https://homebox.old.example/item/44444444-4444-4444-8444-444444444444", {
        origin: "https://atlas.example.com",
        legacyLabelOrigins: withLegacy.collection.legacyLabelOrigins,
      })
    ).toMatchObject({ kind: "entity", entityId: DRILL_ID });
  });

  test("blocks a locally created record until its create is accepted", () => {
    const newId = "12121212-1212-4121-8121-121212121212";
    const local = structuredClone(snapshot.entities.find(entity => entity.id === DRILL_ID)!);
    local.id = newId;
    local.name = "New local drill";
    local.assetId = "";
    delete local.version;
    const createOperation = operation({
      commandId: "cmd-create",
      localEffect: { kind: "entity.create", entity: local },
    });
    const localSnapshot = { ...structuredClone(snapshot), entities: [...snapshot.entities, local] };
    const view = localView({ snapshot: localSnapshot, operations: [createOperation] });
    const before = resolveOfflineLabelFromView(view, {
      type: "item",
      id: newId,
      baseURL: "https://atlas.example.com",
    });
    expect(before).toEqual({ printable: false, reason: "not_confirmed", entityId: newId });

    const acceptedLocal = { ...local, assetId: "000-777", version: "ver_new" };
    const acceptedOperation = operation({
      commandId: "cmd-create",
      status: "accepted",
      result: {
        contractVersion: 1,
        commandId: "cmd-create",
        status: "applied",
        stateRevision: 43,
        instanceEpoch: snapshot.write!.instanceEpoch,
        membershipId: snapshot.write!.membershipId,
        records: { entities: [acceptedLocal] },
        removed: {},
      },
    });
    const acceptedView = localView({
      snapshot: { ...structuredClone(snapshot), entities: [...snapshot.entities, acceptedLocal] },
      operations: [acceptedOperation],
    });
    const printable = buildPrintableSnapshot(acceptedView);
    expect(printable?.entities.some(entity => entity.id === newId)).toBe(true);
    const after = resolveOfflineLabelFromView(acceptedView, {
      type: "asset",
      id: "000-777",
      entityId: newId,
      baseURL: "https://atlas.example.com",
    });
    expect(after.printable && after.label.url).toBe("https://atlas.example.com/a/000-777");
  });

  test("excludes pending local duplicates from printable labels", () => {
    const newId = "13131313-1313-4131-8131-131313131313";
    const duplicateLocal = structuredClone(snapshot.entities.find(entity => entity.id === DRILL_ID)!);
    duplicateLocal.id = newId;
    duplicateLocal.name = "Copy of Cordless drill";
    duplicateLocal.assetId = "";
    delete duplicateLocal.version;
    const duplicateOperation = operation({
      commandId: "cmd-dup",
      type: "entity.duplicate",
      localEffect: { kind: "entity.duplicate", sourceId: DRILL_ID, newEntityId: newId },
    });
    const view = localView({
      snapshot: { ...structuredClone(snapshot), entities: [...snapshot.entities, duplicateLocal] },
      operations: [duplicateOperation],
    });
    expect(
      resolveOfflineLabelFromView(view, {
        type: "item",
        id: newId,
        baseURL: "https://atlas.example.com",
      })
    ).toEqual({ printable: false, reason: "not_confirmed", entityId: newId });
    expect(buildPrintableSnapshot(view)?.entities.some(entity => entity.id === newId)).toBe(false);
  });

  test("renders QR SVG data locally without a server route", () => {
    const dataUrl = renderQrSvgDataUrl("https://atlas.example.com/a/000-042", {
      pixelSize: 4,
      border: 0,
    });
    expect(dataUrl.startsWith("data:image/svg+xml")).toBe(true);
    expect(decodeURIComponent(dataUrl)).toContain("<svg");
    expect(dataUrl).not.toContain("/api/v1/qrcode");
  });
});
