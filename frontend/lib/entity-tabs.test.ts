import { describe, expect, test } from "vitest";
import { isEntityTabActive, itemTabs, locationTabs, normalizeEntityTabPath } from "./entity-tabs";

describe("entity tabs", () => {
  test("orders item tabs with history last and omits edit in read-only mode", () => {
    const editable = itemTabs("item-1", false);
    expect(editable.map(tab => tab.id)).toEqual(["details", "maintenance", "edit", "history"]);
    expect(editable.map(tab => tab.to)).toEqual([
      "/item/item-1",
      "/item/item-1/maintenance",
      "/item/item-1/edit",
      "/item/item-1/history",
    ]);
    expect(editable.at(-1)?.id).toBe("history");

    const readOnly = itemTabs("item-1", true);
    expect(readOnly.map(tab => tab.id)).toEqual(["details", "maintenance", "history"]);
    expect(readOnly.map(tab => tab.to)).toEqual(["/item/item-1", "/item/item-1/maintenance", "/item/item-1/history"]);
    expect(readOnly.at(-1)?.id).toBe("history");
  });

  test("orders location tabs with history last", () => {
    const tabs = locationTabs("location-1");
    expect(tabs.map(tab => tab.id)).toEqual(["details", "history"]);
    expect(tabs.map(tab => tab.to)).toEqual(["/location/location-1", "/location/location-1/history"]);
    expect(tabs.at(-1)?.id).toBe("history");
  });

  test("matches the active tab against the current route path", () => {
    expect(isEntityTabActive("/item/item-1", "/item/item-1")).toBe(true);
    expect(isEntityTabActive("/item/item-1/", "/item/item-1")).toBe(true);
    expect(isEntityTabActive("/item/item-1/history?filter=all", "/item/item-1/history")).toBe(true);
    expect(isEntityTabActive("/item/item-1/history", "/item/item-1")).toBe(false);
    expect(isEntityTabActive("/location/location-1/history", "/location/location-1/history")).toBe(true);
    expect(normalizeEntityTabPath("/")).toBe("/");
  });
});
