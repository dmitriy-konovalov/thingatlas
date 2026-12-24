import { describe, expect, test } from "vitest";
import {
  buildLabelTargetPath,
  collectionIdFromQrValue,
  entityKindFromSnapshot,
  parseQrValue,
  resolveLabelInSnapshot,
  withCollectionQuery,
} from "./labels";
import type { OfflineSnapshotEntity, OfflineSnapshotV1 } from "./types";

const ITEM_TYPE = "11111111-1111-4111-8111-111111111111";
const LOCATION_TYPE = "22222222-2222-4222-8222-222222222222";
const ITEM_A = "20000000-0000-4000-8000-000000000001";
const ITEM_A_SECOND = "20000000-0000-4000-8000-000000000002";
const LOCATION_A = "10000000-0000-4000-8000-000000000001";
const COLLECTION_A = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
const COLLECTION_B = "bbbbbbbb-bbbb-4bbb-8bbb-bbbbbbbbbbbb";
const MISSING_ID = "99999999-9999-4999-8999-999999999999";

function entity(overrides: Partial<OfflineSnapshotEntity> & { id: string; name: string }): OfflineSnapshotEntity {
  return {
    assetId: "",
    description: "",
    notes: "",
    quantity: 1,
    insured: false,
    archived: false,
    createdAt: "2026-01-01T10:00:00Z",
    updatedAt: "2026-02-01T10:00:00Z",
    parentId: null,
    locationId: null,
    entityTypeId: ITEM_TYPE,
    tagIds: [],
    serialNumber: "",
    modelNumber: "",
    manufacturer: "",
    purchaseDate: null,
    purchaseFrom: "",
    purchasePrice: 0,
    soldDate: null,
    soldTo: "",
    soldPrice: 0,
    soldNotes: "",
    lifetimeWarranty: false,
    warrantyExpires: null,
    warrantyDetails: "",
    fields: [],
    attachments: [],
    ...overrides,
  };
}

function snapshot(collectionId: string, entities: OfflineSnapshotEntity[]): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: `snap_${collectionId}`,
    collectionId,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: {
      id: collectionId,
      name: collectionId === COLLECTION_A ? "Дом" : "Дача",
      currency: "RUB",
      legacyLabelOrigins: [],
    },
    tags: [],
    entityTypes: [
      { id: ITEM_TYPE, name: "Item", description: "", isLocation: false, icon: "" },
      { id: LOCATION_TYPE, name: "Location", description: "", isLocation: true, icon: "" },
    ],
    entities,
  };
}

const snapshotA = snapshot(COLLECTION_A, [
  entity({ id: ITEM_A, name: "Cordless drill", assetId: "000-042" }),
  entity({ id: ITEM_A_SECOND, name: "Spare part", assetId: "000-042" }),
  entity({ id: LOCATION_A, name: "Чердак", entityTypeId: LOCATION_TYPE }),
]);

const snapshotB = snapshot(COLLECTION_B, [
  entity({ id: "20000000-0000-4000-8000-000000000010", name: "Cabin kayak", assetId: "000-100" }),
]);

describe("QR label parsing", () => {
  test("recognises item and location UUID URLs printed on labels", () => {
    expect(parseQrValue(`https://atlas.example/item/${ITEM_A}`)).toMatchObject({
      kind: "entity",
      entityId: ITEM_A,
      entityKindHint: "item",
      path: `/item/${ITEM_A}`,
      collectionId: null,
    });
    expect(parseQrValue(`https://atlas.example/location/${LOCATION_A}`)).toMatchObject({
      kind: "entity",
      entityId: LOCATION_A,
      entityKindHint: "location",
      path: `/location/${LOCATION_A}`,
      collectionId: null,
    });
    expect(parseQrValue(ITEM_A)).toMatchObject({
      kind: "entity",
      entityId: ITEM_A,
      entityKindHint: null,
      collectionId: null,
    });
  });

  test("recognises legacy /a asset number labels and preserves an explicit collection query", () => {
    expect(parseQrValue(`https://atlas.example/a/000-042?collection=${COLLECTION_B}`)).toEqual({
      kind: "asset",
      assetId: "000-042",
      path: "/a/000-042",
      collectionId: COLLECTION_B,
      rawValue: `https://atlas.example/a/000-042?collection=${COLLECTION_B}`,
    });
    expect(parseQrValue("/a/000-042?collection=not-a-uuid")).toMatchObject({
      kind: "asset",
      assetId: "000-042",
      collectionId: null,
    });
  });

  test("maps record paths under configured legacy label origins to current application routes", () => {
    const legacyHttps = "https://homebox.tazik.pro";
    const legacyHttp = "http://homebox.local:7745";
    const options = {
      origin: "https://atlas.example",
      legacyLabelOrigins: [legacyHttps, legacyHttp],
    };

    expect(parseQrValue(`${legacyHttps}/item/${ITEM_A}`, options)).toEqual({
      kind: "entity",
      rawValue: `${legacyHttps}/item/${ITEM_A}`,
      path: `/item/${ITEM_A}`,
      entityId: ITEM_A,
      entityKindHint: "item",
      collectionId: null,
    });
    expect(parseQrValue(`${legacyHttp}/location/${LOCATION_A}?collection=${COLLECTION_B}`, options)).toEqual({
      kind: "entity",
      rawValue: `${legacyHttp}/location/${LOCATION_A}?collection=${COLLECTION_B}`,
      path: `/location/${LOCATION_A}`,
      entityId: LOCATION_A,
      entityKindHint: "location",
      collectionId: COLLECTION_B,
    });
    expect(parseQrValue(`${legacyHttps}/a/000-042`, options)).toMatchObject({
      kind: "asset",
      path: "/a/000-042",
      assetId: "000-042",
    });
    expect(parseQrValue(`${legacyHttps}/assets/000-042?collection=${COLLECTION_B}`, options)).toMatchObject({
      kind: "asset",
      path: "/assets/000-042",
      assetId: "000-042",
      collectionId: COLLECTION_B,
    });
    expect(parseQrValue(`${legacyHttps}/item/${ITEM_A}/`, options)).toMatchObject({
      kind: "entity",
      entityId: ITEM_A,
      path: `/item/${ITEM_A}`,
    });

    // Supported records under legacy origins work without an explicit origin option too.
    expect(parseQrValue(`${legacyHttps}/item/${ITEM_A}`, { legacyLabelOrigins: [legacyHttps] })).toMatchObject({
      kind: "entity",
      entityId: ITEM_A,
    });
  });

  test("rejects unknown origins, unknown schemes and unsupported paths for legacy labels", () => {
    const legacyOrigin = "https://homebox.tazik.pro";
    const options = {
      origin: "https://atlas.example",
      legacyLabelOrigins: [legacyOrigin],
    };

    expect(parseQrValue(`https://evil.example/item/${ITEM_A}`, options)).toBeNull();
    expect(parseQrValue(`http://homebox.tazik.pro/item/${ITEM_A}`, options)).toBeNull();
    expect(parseQrValue(`https://homebox.tazik.pro/search?q=drill`, options)).toBeNull();
    expect(parseQrValue(`https://homebox.tazik.pro/item/not-a-uuid`, options)).toBeNull();
    expect(parseQrValue(`https://homebox.tazik.pro/a/000-042<script>`, options)).toBeNull();
    expect(parseQrValue(`https://evil.example/item/${ITEM_A}`, { legacyLabelOrigins: [legacyOrigin] })).toBeNull();
  });

  test("keeps other internal routes and their valid collection query", () => {
    expect(parseQrValue(`/search?q=drill&collection=${COLLECTION_B}`)).toMatchObject({
      kind: "route",
      path: "/search",
      collectionId: COLLECTION_B,
    });
  });

  test("reads an explicit collection query before origin checks", () => {
    expect(collectionIdFromQrValue(`https://homebox.tazik.pro/item/${ITEM_A}?collection=${COLLECTION_B}`)).toBe(
      COLLECTION_B
    );
    expect(collectionIdFromQrValue(`/a/000-042?collection=${COLLECTION_A}`)).toBe(COLLECTION_A);
    expect(collectionIdFromQrValue("/a/000-042?collection=not-a-uuid")).toBeNull();
    expect(collectionIdFromQrValue("not a label")).toBeNull();
  });

  test("rejects product barcodes, external schemes, foreign hosts and malformed values", () => {
    expect(parseQrValue("4006381333931")).toBeNull();
    expect(parseQrValue("javascript:alert(1)")).toBeNull();
    expect(parseQrValue("https://atlas.example/a/000-042<script>")).toBeNull();
    expect(parseQrValue("not a label")).toBeNull();
    expect(parseQrValue(`https://other.example/item/${ITEM_A}`, { origin: "https://atlas.example" })).toBeNull();
    expect(parseQrValue(`https://atlas.example/item/${ITEM_A}`, { origin: "null" })).toBeNull();
    expect(parseQrValue(`https://atlas.example/item/${ITEM_A}`, { origin: "https://atlas.example" })).toMatchObject({
      kind: "entity",
      entityId: ITEM_A,
    });
    expect(parseQrValue(`/item/${ITEM_A}`, { origin: "https://atlas.example" })).toMatchObject({
      kind: "entity",
      entityId: ITEM_A,
    });
  });
});

describe("QR label resolution in a collection snapshot", () => {
  test("UUID opens an item or a location according to the snapshot entity type", () => {
    expect(entityKindFromSnapshot(snapshotA, snapshotA.entities[0]!)).toBe("item");
    expect(entityKindFromSnapshot(snapshotA, snapshotA.entities[2]!)).toBe("location");

    const item = resolveLabelInSnapshot(snapshotA, parseQrValue(`/item/${ITEM_A}`)!);
    expect(item).toMatchObject({ kind: "entity", entityType: "item", entity: { id: ITEM_A } });

    const bare = resolveLabelInSnapshot(snapshotA, parseQrValue(LOCATION_A)!);
    expect(bare).toMatchObject({ kind: "entity", entityType: "location", entity: { id: LOCATION_A } });
  });

  test("missing UUID or asset number is reported as not found in this copy", () => {
    expect(resolveLabelInSnapshot(snapshotA, parseQrValue(`/item/${MISSING_ID}`)!)).toEqual({
      kind: "not_found",
      target: "entity",
      entityId: MISSING_ID,
    });
    expect(resolveLabelInSnapshot(snapshotA, parseQrValue("/a/999-999")!)).toEqual({
      kind: "not_found",
      target: "asset",
      assetId: "999-999",
    });
  });

  test("matching asset numbers in one collection return every match for the ambiguity list", () => {
    expect(resolveLabelInSnapshot(snapshotA, parseQrValue("/a/000-042")!)).toMatchObject({
      kind: "asset",
      assetId: "000-042",
      matches: [
        { id: ITEM_A, name: "Cordless drill" },
        { id: ITEM_A_SECOND, name: "Spare part" },
      ],
    });
  });

  test("asset lookup never falls through to another collection's matching number", () => {
    const inA = resolveLabelInSnapshot(snapshotA, parseQrValue("/a/000-100")!);
    expect(inA).toEqual({ kind: "not_found", target: "asset", assetId: "000-100" });
    const inB = resolveLabelInSnapshot(snapshotB, parseQrValue("/a/000-100")!);
    expect(inB).toMatchObject({ kind: "asset", matches: [{ id: "20000000-0000-4000-8000-000000000010" }] });
  });
});

describe("QR label route building", () => {
  test("builds item, location and ambiguity-list paths with explicit collection queries", () => {
    expect(buildLabelTargetPath("item", ITEM_A, null)).toBe(`/item/${ITEM_A}`);
    expect(buildLabelTargetPath("location", LOCATION_A, COLLECTION_B)).toBe(
      `/location/${LOCATION_A}?collection=${COLLECTION_B}`
    );
    expect(withCollectionQuery("/assets/000-042", COLLECTION_B)).toBe(`/assets/000-042?collection=${COLLECTION_B}`);
    expect(withCollectionQuery("/search", null)).toBe("/search");
  });
});
