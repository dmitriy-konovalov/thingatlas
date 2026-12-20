import { describe, expect, test } from "vitest";
import { linkedCollectionId } from "./collection-link";

describe("linkedCollectionId", () => {
  test("accepts an exact UUID collection query", () => {
    const id = "9dfb0f74-932e-4ff7-b575-bf078b096131";
    expect(linkedCollectionId({ collection: id })).toBe(id);
  });

  test("rejects missing, repeated or invalid collection query values", () => {
    expect(linkedCollectionId({})).toBeNull();
    expect(linkedCollectionId({ collection: ["9dfb0f74-932e-4ff7-b575-bf078b096131"] })).toBeNull();
    expect(linkedCollectionId({ collection: "not-a-collection" })).toBeNull();
    expect(linkedCollectionId({ collection: "9dfb0f74-932e-4ff7-b575-bf078b096131/extra" })).toBeNull();
  });
});
