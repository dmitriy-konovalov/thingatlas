import { afterEach, describe, expect, test, vi } from "vitest";
import { writePreparedSnapshotFixture } from "../../test/support/offline-write-fixtures";
import { parseQrValue } from "./labels";
import {
  buildPrintableSnapshot,
  renderOfflineLabelPng,
  renderQrSvgDataUrl,
  resolveOfflineLabelFromView,
} from "./offline-labels";
import type { OfflineLabelSettings } from "./types";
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
        name: "Cordless drill",
        description: "18 V",
        tags: ["Tools"],
        location: "Attic",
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
        name: "Homebox Location",
        description: "",
        tags: [],
        location: "",
        url: `https://atlas.example.com/location/${LOCATION_ID}`,
      },
    });

    const item = resolveOfflineLabelFromView(view, {
      type: "item",
      id: DRILL_ID,
      baseURL: "https://atlas.example.com",
    });
    expect(item).toEqual({
      printable: true,
      label: {
        kind: "item",
        entityId: DRILL_ID,
        assetId: "000-002",
        title: "Cordless drill",
        name: "",
        description: "18 V",
        tags: ["Tools"],
        location: "Attic",
        url: `https://atlas.example.com/item/${DRILL_ID}`,
      },
    });
  });

  test("resolves tag names sorted by name and ignores unknown tag ids", () => {
    const withTags = structuredClone(snapshot);
    withTags.tags.push(
      { id: "tag-zeta", parentId: null, name: "Zeta", description: "", color: "", icon: "" } as never,
      { id: "tag-alpha", parentId: null, name: "alpha", description: "", color: "", icon: "" } as never,
      { id: "tag-beta", parentId: null, name: "Beta", description: "", color: "", icon: "" } as never
    );
    const drill = withTags.entities.find(entity => entity.id === DRILL_ID)!;
    drill.tagIds = ["tag-zeta", "missing-tag", "tag-beta", "tag-alpha"];
    const resolved = resolveOfflineLabelFromView(localView({ snapshot: withTags, confirmedSnapshot: withTags }), {
      type: "item",
      id: DRILL_ID,
      baseURL: "https://atlas.example.com",
    });
    expect(resolved.printable && resolved.label.tags).toEqual(["alpha", "Beta", "Zeta"]);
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

  test("applies collection label settings, section order, icons and smaller description locally", () => {
    const drawnTexts: Array<{ text: string; x: number; y: number; font: string }> = [];
    let fillRectCount = 0;
    const context = {
      fillStyle: "",
      strokeStyle: "",
      font: "",
      textBaseline: "",
      fillRect() {
        fillRectCount += 1;
      },
      strokeRect() {},
      measureText(text: string) {
        return { width: text.length * 7 };
      },
      fillText(this: { font: string }, text: string, x: number, y: number) {
        drawnTexts.push({ text, x, y, font: this.font });
      },
    };
    const canvas = {
      width: 0,
      height: 0,
      getContext: () => context,
      toDataURL: () => "data:image/png;base64,stub",
    };
    vi.stubGlobal("document", { createElement: () => canvas });

    const label = {
      kind: "asset" as const,
      entityId: DRILL_ID,
      assetId: "000-002",
      title: "000-002",
      name: "Cordless drill",
      description: "18 V brushless motor",
      tags: ["Zeta", "alpha", "Beta"],
      location: "Attic",
      url: "https://atlas.example.com/a/000-002",
    };

    const off = renderOfflineLabelPng(label, {
      showDescription: false,
      showTags: false,
      showLocation: false,
    });
    expect(off).toBe("data:image/png;base64,stub");
    expect(drawnTexts.map(entry => entry.text).join(" ")).not.toContain("18 V");
    expect(drawnTexts.map(entry => entry.text).join(" ")).not.toContain("Attic");
    expect(drawnTexts.map(entry => entry.text).join(" ")).not.toContain("alpha");
    expect(drawnTexts.map(entry => entry.text)).not.toContain("Location: Attic");
    const fillsWithoutMeta = fillRectCount;

    drawnTexts.length = 0;
    fillRectCount = 0;
    const on = renderOfflineLabelPng(label, {
      showDescription: true,
      showTags: true,
      showLocation: true,
    });
    expect(on).toBe("data:image/png;base64,stub");
    const texts = drawnTexts.map(entry => entry.text);
    expect(texts.join(" ")).not.toContain("Location:");
    expect(texts).toContain("000-002");
    expect(texts).toContain("Cordless drill");
    expect(texts).toContain("alpha, Beta, Zeta");
    expect(texts).toContain("Attic");
    expect(texts.some(text => text.includes("18 V brushless"))).toBe(true);

    const descriptionEntry = drawnTexts.find(entry => entry.text.includes("18 V brushless"))!;
    const nameEntry = drawnTexts.find(entry => entry.text === "Cordless drill")!;
    const fontSize = (font: string) => Number(/(\d+)px/.exec(font)?.[1] ?? 0);
    expect(fontSize(descriptionEntry.font)).toBeLessThan(fontSize(nameEntry.font));
    expect(drawnTexts.find(entry => entry.text === "Cordless drill")!.y).toBeLessThan(descriptionEntry.y);
    expect(descriptionEntry.y).toBeLessThan(drawnTexts.find(entry => entry.text === "alpha, Beta, Zeta")!.y);
    expect(drawnTexts.find(entry => entry.text === "alpha, Beta, Zeta")!.y).toBeLessThan(
      drawnTexts.find(entry => entry.text === "Attic")!.y
    );
    expect(drawnTexts.find(entry => entry.text === "alpha, Beta, Zeta")!.x).toBeGreaterThan(
      drawnTexts.find(entry => entry.text === "Cordless drill")!.x
    );
    expect(fillRectCount).toBeGreaterThan(fillsWithoutMeta);

    // A location label never prints a storage-location line even if a value
    // is present, and keeps the existing Homebox Location line.
    drawnTexts.length = 0;
    renderOfflineLabelPng(
      {
        ...label,
        kind: "location",
        title: "Attic",
        name: "Homebox Location",
        location: "Should not render",
        url: `https://atlas.example.com/location/${LOCATION_ID}`,
      },
      { showDescription: false, showTags: false, showLocation: true }
    );
    const locationTexts = drawnTexts.map(entry => entry.text);
    expect(locationTexts).toContain("Homebox Location");
    expect(locationTexts.join(" ")).not.toContain("Should not render");
  });

  test("renders long offline content below the QR and grows the canvas height", () => {
    const drawnTexts: Array<{ text: string; x: number; y: number }> = [];
    const context = {
      fillStyle: "",
      strokeStyle: "",
      font: "",
      textBaseline: "",
      fillRect() {},
      strokeRect() {},
      measureText(text: string) {
        return { width: text.length * 7 };
      },
      fillText(text: string, x: number, y: number) {
        drawnTexts.push({ text, x, y });
      },
    };
    const canvas = {
      width: 0,
      height: 0,
      getContext: () => context,
      toDataURL: () => "data:image/png;base64,stub",
    };
    vi.stubGlobal("document", { createElement: () => canvas });

    renderOfflineLabelPng(
      {
        kind: "item",
        entityId: DRILL_ID,
        assetId: "000-002",
        title: "Short title",
        description: `${"long description word ".repeat(20)}tail-marker`,
        tags: ["Tools"],
        location: "Attic",
        url: `https://atlas.example.com/item/${DRILL_ID}`,
      },
      { showDescription: true, showTags: true, showLocation: true }
    );
    expect(canvas.height).toBeGreaterThan(180);
    expect(drawnTexts.map(entry => entry.text).join(" ")).toContain("tail-marker");
    expect(drawnTexts.some(entry => entry.x === 14 && entry.y >= 174)).toBe(true);
  });

  test("defaults local rendering to the collection defaults when settings are omitted", () => {
    const drawnTexts: string[] = [];
    const context = {
      fillStyle: "",
      strokeStyle: "",
      font: "",
      textBaseline: "",
      fillRect() {},
      strokeRect() {},
      measureText(text: string) {
        return { width: text.length * 7 };
      },
      fillText(text: string) {
        drawnTexts.push(text);
      },
    };
    vi.stubGlobal("document", {
      createElement: () => ({
        width: 0,
        height: 0,
        getContext: () => context,
        toDataURL: () => "data:image/png;base64,stub",
      }),
    });
    const settings: OfflineLabelSettings = { showDescription: false, showTags: false, showLocation: true };
    expect(settings.showLocation).toBe(true);
    renderOfflineLabelPng({
      kind: "item",
      entityId: DRILL_ID,
      assetId: "000-002",
      title: "Cordless drill",
      description: "18 V",
      tags: ["Tools"],
      location: "Attic",
      url: `https://atlas.example.com/item/${DRILL_ID}`,
    });
    expect(drawnTexts).toContain("Attic");
    expect(drawnTexts.join(" ")).not.toContain("18 V");
    expect(drawnTexts.join(" ")).not.toContain("Tools");
  });
});

afterEach(() => {
  vi.unstubAllGlobals();
});
