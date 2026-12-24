import { describe, expect, test } from "vitest";
import {
  blockedClosureState,
  collectionAvailability,
  isCollectionBlocked,
  isCollectionClosureBlocked,
  isCollectionExportAvailable,
  isCommercialStatusBlocked,
} from "./collection-status";

describe("collection closure access", () => {
  test("an open or ended closure blocks ordinary access independently of commercial status", () => {
    expect(isCollectionBlocked({ commercialStatus: "active", closure: { state: "open" } })).toBe(true);
    expect(isCollectionBlocked({ commercialStatus: "active", closure: { state: "expired" } })).toBe(true);
    expect(isCollectionBlocked({ commercialStatus: "inactive", closure: { state: "cancelled" } })).toBe(true);
    expect(isCollectionBlocked({ commercialStatus: "active", closure: { state: "cancelled" } })).toBe(false);
    expect(isCollectionBlocked({ commercialStatus: "active" })).toBe(false);
    expect(isCollectionBlocked({ commercialStatus: "unconfirmed" })).toBe(true);
    expect(isCollectionBlocked({})).toBe(false);
  });

  test("cancelled and absent closures stop blocking", () => {
    expect(isCollectionClosureBlocked("open")).toBe(true);
    expect(isCollectionClosureBlocked("expired")).toBe(true);
    expect(isCollectionClosureBlocked("cancelled")).toBe(false);
    expect(isCollectionClosureBlocked(null)).toBe(false);
    expect(blockedClosureState("cancelled")).toBeNull();
    expect(blockedClosureState("open")).toBe("open");
  });

  test("commercial status blocks until it is active", () => {
    expect(isCommercialStatusBlocked("inactive")).toBe(true);
    expect(isCommercialStatusBlocked("unconfirmed")).toBe(true);
    expect(isCommercialStatusBlocked("active")).toBe(false);
    expect(isCommercialStatusBlocked(undefined)).toBe(false);
  });

  test("exports stay available until the closure window ends", () => {
    expect(isCollectionExportAvailable({ closure: { state: "open" } })).toBe(true);
    expect(isCollectionExportAvailable({ closure: { state: "cancelled" } })).toBe(true);
    expect(isCollectionExportAvailable({ commercialStatus: "inactive" })).toBe(true);
    expect(isCollectionExportAvailable({ closure: { state: "expired" } })).toBe(false);
  });

  test("maps technical status and closure states to user-facing availability", () => {
    expect(collectionAvailability(null)).toEqual({ kind: "ready" });
    expect(collectionAvailability({ commercialStatus: "active" })).toEqual({ kind: "ready" });
    expect(collectionAvailability({ commercialStatus: "active", closure: { state: "cancelled" } })).toEqual({
      kind: "ready",
    });
    expect(collectionAvailability({ commercialStatus: "unconfirmed" })).toEqual({
      kind: "unavailable",
      reason: "unconfirmed",
      labelKey: "collection.availability.unconfirmed",
      bodyKey: "collection.availability.unconfirmed_body",
    });
    expect(collectionAvailability({ commercialStatus: "inactive" })).toEqual({
      kind: "unavailable",
      reason: "inactive",
      labelKey: "collection.availability.inactive",
      bodyKey: "collection.availability.inactive_body",
    });
    expect(collectionAvailability({ commercialStatus: "active", closure: { state: "open" } })).toEqual({
      kind: "unavailable",
      reason: "closing",
      labelKey: "collection.availability.closing",
      bodyKey: "collection.availability.closing_body",
    });
    expect(collectionAvailability({ commercialStatus: "active", closure: { state: "expired" } })).toEqual({
      kind: "forbidden",
      reason: "closed",
      labelKey: "collection.availability.closed",
      bodyKey: "collection.availability.closed_body",
    });
    // A closure hides the commercial status while the download window is open.
    expect(collectionAvailability({ commercialStatus: "inactive", closure: { state: "open" } })).toMatchObject({
      kind: "unavailable",
      reason: "closing",
    });
  });
});
