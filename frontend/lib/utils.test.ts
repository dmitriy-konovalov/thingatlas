import { describe, expect, test } from "vitest";
import type { EntitySummary, EntityTypeSummary } from "./api/types/data-contracts";
import { parentAsLocation } from "./utils";

function entity(overrides: Partial<EntitySummary> = {}): EntitySummary {
  return {
    archived: false,
    assetId: "000-001",
    createdAt: "",
    description: "",
    id: "entity",
    insured: false,
    itemCount: 0,
    name: "Entity",
    purchasePrice: 0,
    quantity: 1,
    soldDate: "",
    tags: [],
    updatedAt: "",
    ...overrides,
  };
}

function entityType(isLocation: boolean): EntityTypeSummary {
  return { isLocation } as EntityTypeSummary;
}

describe("parentAsLocation", () => {
  test("returns the parent when it is a location", () => {
    const location = entity({ id: "location", entityType: entityType(true) });

    expect(parentAsLocation(entity({ id: "item", parent: location }))).toBe(location);
  });

  test("ignores a parent that is another item", () => {
    const parent = entity({ id: "parent-item", entityType: entityType(false) });

    expect(parentAsLocation(entity({ id: "item", parent }))).toBeNull();
  });

  test("returns null without a parent", () => {
    expect(parentAsLocation(entity())).toBeNull();
  });

  test("returns null for a missing entity", () => {
    expect(parentAsLocation(null)).toBeNull();
  });
});
