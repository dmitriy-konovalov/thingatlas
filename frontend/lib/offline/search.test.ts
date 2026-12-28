import { describe, expect, test } from "vitest";
import { createOfflineCollectionReader } from "./collection-reader";
import {
  buildOfflineTree,
  createOfflineSearchIndex,
  foldSearchText,
  parseAssetIdString,
  tokenizeSearchQuery,
} from "./search";
import type {
  OfflineSnapshotAttachment,
  OfflineSnapshotEntity,
  OfflineSnapshotEntityType,
  OfflineSnapshotField,
  OfflineSnapshotTag,
  OfflineSnapshotV1,
} from "./types";

const NIL_UUID = "00000000-0000-0000-0000-000000000000";
const COLLECTION = "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa";
const ITEM_TYPE = "11111111-1111-4111-8111-111111111111";
const LOCATION_TYPE = "22222222-2222-4222-8222-222222222222";
const TAG_TOOLS = "33333333-3333-4333-8333-333333333333";
const TAG_CORDLESS = "44444444-4444-4444-8444-444444444444";
const TAG_ELECTRONICS = "55555555-5555-4555-8555-555555555555";
const TAG_BATTERY = "66666666-6666-4666-8666-666666666666";

const ID_ATTIC = "10000000-0000-4000-8000-000000000001";
const ID_SHELF = "10000000-0000-4000-8000-000000000002";
const ID_GARAGE = "10000000-0000-4000-8000-000000000003";
const ID_DRILL = "20000000-0000-4000-8000-000000000001";
const ID_BOX = "20000000-0000-4000-8000-000000000002";
const ID_BIT = "20000000-0000-4000-8000-000000000003";
const ID_BATTERY = "20000000-0000-4000-8000-000000000004";
const ID_SPARE = "20000000-0000-4000-8000-000000000005";
const ID_ORPHAN = "20000000-0000-4000-8000-000000000006";
const ID_ARCHIVED = "20000000-0000-4000-8000-000000000007";
const ORIGINAL_ID = "30000000-0000-4000-8000-000000000001";
const THUMBNAIL_ID = "30000000-0000-4000-8000-000000000002";

function field(name: string, textValue: string, id: string): OfflineSnapshotField {
  return {
    id,
    type: "text",
    name,
    textValue,
    numberValue: 0,
    booleanValue: false,
    timeValue: null,
  };
}

function photoAttachments(): OfflineSnapshotAttachment[] {
  return [
    {
      id: ORIGINAL_ID,
      kind: "original",
      type: "photo",
      primary: true,
      title: "bit.png",
      mimeType: "image/png",
      sizeBytes: 123,
      externalLink: false,
      url: null,
      thumbnailId: THUMBNAIL_ID,
    },
    {
      id: THUMBNAIL_ID,
      kind: "thumbnail",
      parentAttachmentId: ORIGINAL_ID,
      type: "thumbnail",
      primary: false,
      title: "",
      mimeType: "image/webp",
      sizeBytes: 45,
      externalLink: false,
      url: null,
    },
  ];
}

function entity(overrides: Partial<OfflineSnapshotEntity> & { id: string; name: string }): OfflineSnapshotEntity {
  const assetNumber = overrides.id.slice(-2);
  return {
    assetId: `000-0${assetNumber}`,
    description: "",
    notes: "",
    quantity: 1,
    insured: false,
    archived: false,
    createdAt: "2026-01-01T10:00:00Z",
    updatedAt: "2026-01-02T10:00:00Z",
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

function tags(): OfflineSnapshotTag[] {
  return [
    {
      id: TAG_TOOLS,
      parentId: NIL_UUID,
      name: "Tools",
      description: "",
      color: "",
      icon: "",
    },
    {
      id: TAG_CORDLESS,
      parentId: TAG_TOOLS,
      name: "Cordless",
      description: "",
      color: "",
      icon: "",
    },
    {
      id: TAG_ELECTRONICS,
      parentId: NIL_UUID,
      name: "Electronics",
      description: "",
      color: "",
      icon: "",
    },
    {
      id: TAG_BATTERY,
      parentId: TAG_ELECTRONICS,
      name: "Battery",
      description: "",
      color: "",
      icon: "",
    },
  ];
}

function types(): OfflineSnapshotEntityType[] {
  return [
    { id: ITEM_TYPE, name: "Item", description: "", isLocation: false, icon: "" },
    { id: LOCATION_TYPE, name: "Location", description: "", isLocation: true, icon: "" },
  ];
}

function makeSearchSnapshot(): OfflineSnapshotV1 {
  return {
    contractVersion: 1,
    snapshotVersion: "snap_test",
    collectionId: COLLECTION,
    capturedAt: "2026-12-21T12:00:00Z",
    collection: {
      id: COLLECTION,
      name: "Home",
      currency: "RUB",
      legacyLabelOrigins: ["https://homebox.example.com"],
    },
    tags: tags(),
    entityTypes: types(),
    entities: [
      entity({
        id: ID_ATTIC,
        name: "Антресоль",
        entityTypeId: LOCATION_TYPE,
        quantity: 5,
        createdAt: "2026-01-01T10:00:00Z",
        updatedAt: "2026-01-01T10:00:00Z",
      }),
      entity({
        id: ID_SHELF,
        name: "Shelf",
        entityTypeId: LOCATION_TYPE,
        parentId: ID_ATTIC,
        createdAt: "2026-01-01T11:00:00Z",
        updatedAt: "2026-01-01T11:00:00Z",
      }),
      entity({
        id: ID_GARAGE,
        name: "Garage",
        entityTypeId: LOCATION_TYPE,
        createdAt: "2026-01-01T12:00:00Z",
        updatedAt: "2026-01-01T12:00:00Z",
      }),
      entity({
        id: ID_DRILL,
        name: "Cordless drill",
        assetId: "000-042",
        parentId: ID_ATTIC,
        tagIds: [TAG_CORDLESS],
        serialNumber: "SN-998877",
        modelNumber: "MX-1000",
        manufacturer: "Acme Corp",
        notes: "stored in the attic",
        purchaseFrom: "Conrad Electronic",
        description: "18 V drill",
        quantity: 2,
        purchasePrice: 199.99,
        insured: true,
        fields: [field("Voltage", "18 V", "40000000-0000-4000-8000-000000000001")],
        createdAt: "2026-01-02T10:00:00Z",
        updatedAt: "2026-01-05T10:00:00Z",
      }),
      entity({
        id: ID_BOX,
        name: "Red Tool Box",
        assetId: "000-007",
        parentId: ID_SHELF,
        tagIds: [TAG_TOOLS],
        description: "100% cotton",
        quantity: 1,
        purchasePrice: 50,
        createdAt: "2026-01-03T10:00:00Z",
        updatedAt: "2026-01-04T10:00:00Z",
        fields: [field("Condition", "Clean", "40000000-0000-4000-8000-000000000002")],
      }),
      entity({
        id: ID_BIT,
        name: "Бита для шуруповёрта",
        assetId: "000-003",
        parentId: ID_ATTIC,
        tagIds: [TAG_ELECTRONICS],
        description: "Café Électrónica",
        attachments: photoAttachments(),
        createdAt: "2026-01-04T10:00:00Z",
        updatedAt: "2026-01-06T10:00:00Z",
        fields: [field("Condition", "Dirty", "40000000-0000-4000-8000-000000000003")],
      }),
      entity({
        id: ID_BATTERY,
        name: "Battery pack",
        assetId: "000-004",
        parentId: ID_DRILL,
        tagIds: [TAG_TOOLS, TAG_CORDLESS, TAG_BATTERY],
        createdAt: "2026-01-05T10:00:00Z",
        updatedAt: "2026-01-07T10:00:00Z",
      }),
      entity({
        id: ID_SPARE,
        name: "Spare part",
        assetId: "000-005",
        parentId: ID_DRILL,
        locationId: ID_SHELF,
        tagIds: [TAG_ELECTRONICS],
        createdAt: "2026-01-06T10:00:00Z",
        updatedAt: "2026-01-08T10:00:00Z",
      }),
      entity({
        id: ID_ORPHAN,
        name: "a_b orphan",
        assetId: "000-006",
        description: "Ünïcode Straße",
        tagIds: [TAG_TOOLS, TAG_ELECTRONICS],
        createdAt: "2026-01-07T10:00:00Z",
        updatedAt: "2026-01-09T10:00:00Z",
      }),
      entity({
        id: ID_ARCHIVED,
        name: "Archived box",
        assetId: "000-008",
        archived: true,
        createdAt: "2026-01-08T10:00:00Z",
        updatedAt: "2026-01-10T10:00:00Z",
      }),
    ],
  };
}

function ids(snapshot: OfflineSnapshotV1, query: Parameters<ReturnType<typeof createOfflineSearchIndex>["query"]>[0]) {
  return createOfflineSearchIndex(snapshot)
    .query(query)
    .entities.map(entry => entry.id);
}

describe("offline search tokenizer and folding", () => {
  test("tokenizes phrases, dedupes and caps tokens like the database engine", () => {
    expect(tokenizeSearchQuery('red "tool box" red')).toEqual(["red", "tool box"]);
    expect(tokenizeSearchQuery('  "a b" c  ')).toEqual(["a b", "c"]);
    expect(tokenizeSearchQuery("")).toEqual([]);
    expect(tokenizeSearchQuery("1 2 3 4 5 6 7 8 9 10")).toEqual(["1", "2", "3", "4", "5", "6", "7", "8"]);
  });

  test("folds case and accents across scripts", () => {
    expect(foldSearchText("Electrónica de café")).toBe("electronica de cafe");
    expect(foldSearchText("ELECTRÓNICA")).toBe("electronica");
    expect(foldSearchText("Тестовий Запис")).toBe("тестовии запис");
    expect(foldSearchText("Υπολογιστής")).toBe("υπολογιστησ");
    expect(foldSearchText("Straße")).toBe("strasse");
    expect(foldSearchText("İstanbul")).toBe("istanbul");
  });

  test("parses asset IDs like the HTTP controller", () => {
    expect(parseAssetIdString('"000-042"')).toBe(42);
    expect(parseAssetIdString("000000")).toBe(0);
    expect(parseAssetIdString("abc")).toBeNull();
    expect(parseAssetIdString("")).toBeNull();
  });
});

describe("offline database search parity", () => {
  const snapshot = makeSearchSnapshot();

  test("default type filter returns items only; explicit type filter can include locations", () => {
    expect(ids(snapshot, {})).not.toContain(ID_ATTIC);
    expect(ids(snapshot, { entityTypeIds: [LOCATION_TYPE] })).toEqual([ID_GARAGE, ID_SHELF, ID_ATTIC]);
    expect(ids(snapshot, { isLocation: true })).toEqual([ID_GARAGE, ID_SHELF, ID_ATTIC]);
    expect(ids(snapshot, { entityTypeIds: [ITEM_TYPE, LOCATION_TYPE] })).toContain(ID_ATTIC);
  });

  test("search matches all fields, tags, custom field values, phrases and multiple tokens", () => {
    expect(ids(snapshot, { q: "998877" })).toEqual([ID_DRILL]);
    expect(ids(snapshot, { q: "mx-1000" })).toEqual([ID_DRILL]);
    expect(ids(snapshot, { q: "acme attic" })).toEqual([ID_DRILL]);
    expect(ids(snapshot, { q: "conrad electronic" })).toEqual([ID_DRILL]);
    expect(ids(snapshot, { q: "cordless" }).sort()).toEqual([ID_DRILL, ID_BATTERY].sort());
    expect(ids(snapshot, { q: "18 v" })).toEqual([ID_DRILL]);
    expect(ids(snapshot, { q: '"tool box"' })).toEqual([ID_BOX]);
    expect(ids(snapshot, { q: '"box tool"' })).toEqual([]);
    expect(ids(snapshot, { q: "red hammer" })).toEqual([]);
    expect(ids(snapshot, { q: "100%" })).toEqual([ID_BOX]);
    expect(ids(snapshot, { q: "a_b" })).toEqual([ID_ORPHAN]);
    expect(ids(snapshot, { q: "aXb" })).toEqual([]);
  });

  test("search is case- and accent-insensitive and supports Cyrillic", () => {
    expect(ids(snapshot, { q: "бита" })).toEqual([ID_BIT]);
    expect(ids(snapshot, { q: "БИТА" })).toEqual([ID_BIT]);
    expect(ids(snapshot, { q: "ШУРУПОВЁРТА" })).toEqual([ID_BIT]);
    expect(ids(snapshot, { q: "холодильник" })).toEqual([]);
    expect(ids(snapshot, { q: "cafe" })).toEqual([ID_BIT]);
    expect(ids(snapshot, { q: "CAFE" })).toEqual([ID_BIT]);
    expect(ids(snapshot, { q: "electrónica" })).toEqual([ID_BIT]);
    expect(ids(snapshot, { q: "straße" })).toEqual([ID_ORPHAN]);
    expect(ids(snapshot, { q: "unicode" })).toEqual([ID_ORPHAN]);
  });

  test("archive modes and includeArchived", () => {
    expect(ids(snapshot, {})).not.toContain(ID_ARCHIVED);
    expect(ids(snapshot, { includeArchived: true })).toContain(ID_ARCHIVED);
    expect(ids(snapshot, { archiveMode: "archived" })).toEqual([ID_ARCHIVED]);
    expect(ids(snapshot, { archiveMode: "all" })).toContain(ID_ARCHIVED);
    expect(() => ids(snapshot, { archiveMode: "active", includeArchived: true })).toThrow(/archiveMode/);
  });

  test("tag descendants, any/all and negation", () => {
    expect(ids(snapshot, { tags: [TAG_TOOLS] }).sort()).toEqual([ID_BOX, ID_DRILL, ID_BATTERY, ID_ORPHAN].sort());
    expect(ids(snapshot, { tags: [TAG_TOOLS], matchAllTags: true }).sort()).toEqual(
      [ID_BOX, ID_DRILL, ID_BATTERY, ID_ORPHAN].sort()
    );
    expect(ids(snapshot, { tags: [TAG_TOOLS, TAG_ELECTRONICS], matchAllTags: true }).sort()).toEqual(
      [ID_BATTERY, ID_ORPHAN].sort()
    );
    expect(ids(snapshot, { tags: [TAG_TOOLS, TAG_ELECTRONICS] }).sort()).toEqual(
      [ID_BOX, ID_DRILL, ID_BIT, ID_BATTERY, ID_SPARE, ID_ORPHAN].sort()
    );
    expect(ids(snapshot, { tags: [TAG_TOOLS], negateTags: true }).sort()).toEqual([ID_SPARE, ID_BIT].sort());
    expect(ids(snapshot, { tags: [TAG_BATTERY], matchAllTags: true })).toEqual([ID_BATTERY]);
  });

  test("location relations: effective location, overrides, direct parent and subtree", () => {
    expect(ids(snapshot, { parentIds: [ID_ATTIC] })).toEqual([ID_DRILL, ID_BIT]);
    expect(ids(snapshot, { parentIds: [ID_SHELF] })).toEqual([ID_BOX, ID_SPARE]);
    expect(ids(snapshot, { directParentIds: [ID_ATTIC] })).toEqual([ID_DRILL, ID_BIT]);
    expect(ids(snapshot, { locationSubtreeIds: [ID_ATTIC] }).sort()).toEqual(
      [ID_DRILL, ID_BIT, ID_BOX, ID_SPARE].sort()
    );
    expect(ids(snapshot, { parentItemIds: [ID_DRILL] })).toEqual([ID_BATTERY, ID_SPARE]);
  });

  test("custom field filter is exact equality on field name and text value", () => {
    expect(ids(snapshot, { fields: ["Condition=Clean"] })).toEqual([ID_BOX]);
    expect(ids(snapshot, { fields: ["Condition=clean"] })).toEqual([]);
    expect(ids(snapshot, { fields: ["Voltage=18 V", "Condition=Dirty"] }).sort()).toEqual([ID_DRILL, ID_BIT].sort());
    expect(ids(snapshot, { fields: ["Voltage=19 V"] })).toEqual([]);
  });

  test("photo filters use attachment metadata rather than downloaded files", () => {
    expect(ids(snapshot, { onlyWithPhoto: true })).toEqual([ID_BIT]);
    expect(ids(snapshot, { onlyWithoutPhoto: true })).not.toContain(ID_BIT);
    expect(ids(snapshot, { onlyWithoutPhoto: true })).toContain(ID_DRILL);
  });

  test("asset ID lookup and filter children", () => {
    expect(ids(snapshot, { q: "#000-042" })).toEqual([ID_DRILL]);
    expect(ids(snapshot, { q: "#000042" })).toEqual([ID_DRILL]);
    expect(ids(snapshot, { q: "#not-an-id" })).toEqual([]);
    expect(ids(snapshot, { isLocation: true, filterChildren: true })).toEqual([ID_GARAGE, ID_ATTIC]);
  });

  test("sorts by every field and direction with timestamp default desc", () => {
    expect(ids(snapshot, { orderBy: "name", orderDirection: "asc" }).slice(0, 2)).toEqual([ID_BATTERY, ID_DRILL]);
    expect(ids(snapshot, { orderBy: "name", orderDirection: "desc" }).slice(0, 2)).toEqual([ID_BIT, ID_ORPHAN]);
    expect(ids(snapshot, { orderBy: "createdAt" }).slice(0, 2)).toEqual([ID_ORPHAN, ID_SPARE]);
    expect(ids(snapshot, { orderBy: "createdAt", orderDirection: "asc" }).slice(0, 2)).toEqual([ID_DRILL, ID_BOX]);
    expect(ids(snapshot, { orderBy: "updatedAt" }).slice(0, 2)).toEqual([ID_ORPHAN, ID_SPARE]);
    expect(ids(snapshot, { orderBy: "assetId", orderDirection: "asc" }).slice(0, 2)).toEqual([ID_BIT, ID_BATTERY]);
    expect(ids(snapshot, { orderBy: "quantity", orderDirection: "desc" }).slice(0, 1)).toEqual([ID_DRILL]);
    expect(ids(snapshot, { orderBy: "purchasePrice", orderDirection: "desc" }).slice(0, 1)).toEqual([ID_DRILL]);
    expect(ids(snapshot, { orderBy: "insured", orderDirection: "desc" }).slice(0, 1)).toEqual([ID_DRILL]);
  });

  test("orders by nearest location name with nulls last and name tie-break in both directions", () => {
    // Like the backend CTE, location sorting walks the parent chain and ignores
    // the explicit location override, so the spare part groups under the Attic.
    expect(ids(snapshot, { orderBy: "location", orderDirection: "asc" })).toEqual([
      ID_BOX,
      ID_BATTERY,
      ID_DRILL,
      ID_SPARE,
      ID_BIT,
      ID_ORPHAN,
    ]);
    expect(ids(snapshot, { orderBy: "location", orderDirection: "desc" })).toEqual([
      ID_BATTERY,
      ID_DRILL,
      ID_SPARE,
      ID_BIT,
      ID_BOX,
      ID_ORPHAN,
    ]);
  });

  test("paginates locally with server page and pageSize semantics", () => {
    const index = createOfflineSearchIndex(snapshot);
    const page1 = index.query({ orderBy: "name", page: 1, pageSize: 2 });
    expect(page1.total).toBe(6);
    expect(page1.entities.map(entry => entry.id)).toEqual([ID_BATTERY, ID_DRILL]);
    const page2 = index.query({ orderBy: "name", page: 2, pageSize: 2 });
    expect(page2.entities.map(entry => entry.id)).toEqual([ID_BOX, ID_SPARE]);
    const page4 = index.query({ orderBy: "name", page: 4, pageSize: 2 });
    expect(page4.entities).toEqual([]);
    expect(page4.total).toBe(6);
  });
});

describe("offline collection reader mapping", () => {
  const snapshot = makeSearchSnapshot();
  const reader = createOfflineCollectionReader(snapshot);

  test("maps summaries with resolved location, parent, tags and primary photo metadata", () => {
    const result = reader.listEntities({ entityTypeIds: [ITEM_TYPE, LOCATION_TYPE], page: -1, pageSize: -1 });
    const drill = result.items.find(item => item.id === ID_DRILL)!;
    expect(drill.parent?.id).toBe(ID_ATTIC);
    expect(drill.location?.id).toBe(ID_ATTIC);
    expect(drill.entityType?.isLocation).toBe(false);
    expect(drill.tags.map(tag => tag.id)).toEqual([TAG_CORDLESS]);
    expect(drill.imageId).toBeUndefined();

    const bit = result.items.find(item => item.id === ID_BIT)!;
    expect(bit.imageId).toBe(ORIGINAL_ID);
    expect(bit.thumbnailId).toBe(THUMBNAIL_ID);
  });

  test("maps an unviewed entity card, path and child items", () => {
    const item = reader.getEntity(ID_DRILL)!;
    expect(item.name).toBe("Cordless drill");
    expect(item.serialNumber).toBe("SN-998877");
    expect(item.manufacturer).toBe("Acme Corp");
    expect(item.fields[0]?.name).toBe("Voltage");
    expect(item.children).toEqual([]);
    expect(reader.fullpath(ID_BATTERY).map(part => part.id)).toEqual([ID_ATTIC, ID_DRILL, ID_BATTERY]);

    const spare = reader.getEntity(ID_SPARE)!;
    expect(spare.location?.id).toBe(ID_SHELF);
    expect(spare.parent?.id).toBe(ID_DRILL);
  });

  test("maps location details with item counts and children", () => {
    const attic = reader.getEntity(ID_ATTIC)!;
    expect(attic.children.map(child => child.id)).toEqual([ID_SHELF]);
    expect(attic.itemCount).toBe(3);
    const locations = reader.getLocations({ filterChildren: false });
    expect(locations.map(location => location.id)).toEqual([ID_GARAGE, ID_SHELF, ID_ATTIC]);
  });

  test("builds the location tree with overridden items under their effective location", () => {
    const tree = buildOfflineTree(snapshot, true);
    const attic = tree.find(node => node.id === ID_ATTIC)!;
    const shelf = attic.children.find(node => node.id === ID_SHELF)!;
    expect(tree.map(node => node.id)).toEqual([ID_GARAGE, ID_ATTIC]);
    const shelfChildren = shelf.children.map(child => child.id);
    expect(shelfChildren).toEqual([ID_BOX, ID_SPARE]);
    const atticChildren = attic.children.map(child => child.id);
    expect(atticChildren).toEqual([ID_SHELF, ID_DRILL, ID_BIT]);
    const drill = attic.children.find(node => node.id === ID_DRILL)!;
    expect(drill.children.map(child => child.id)).toEqual([ID_BATTERY]);
  });

  test("maps tags, entity types, custom fields and assets", () => {
    expect(reader.getTags().map(tag => tag.name)).toEqual(["Battery", "Cordless", "Electronics", "Tools"]);
    const tools = reader.getTag(TAG_TOOLS)!;
    expect(tools.children.map(child => child.id)).toEqual([TAG_CORDLESS]);
    expect(reader.getEntityTypes().map(type => type.name)).toEqual(["Item", "Location"]);
    expect(reader.getCustomFieldNames()).toEqual(["Voltage", "Condition"]);
    expect(reader.getCustomFieldValues("Condition")).toEqual(["Clean", "Dirty"]);
    expect(reader.getAsset("000-042").items.map(item => item.id)).toEqual([ID_DRILL]);
    expect(reader.getAsset("42").items.map(item => item.id)).toEqual([ID_DRILL]);
  });

  test("maps the snapshot collection into group metadata with its currency", () => {
    expect(reader.getGroup()).toMatchObject({
      id: COLLECTION,
      name: "Home",
      currency: "RUB",
      legacyLabelOrigins: ["https://homebox.example.com"],
      labelSettings: { showDescription: false, showTags: false, showLocation: true },
    });
  });
});
