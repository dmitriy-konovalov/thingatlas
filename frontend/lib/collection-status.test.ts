import { describe, expect, test } from "vitest";
import {
  blockedClosureState,
  collectionClosureBodyKey,
  collectionClosureLabelKey,
  collectionClosureTitleKey,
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

  test("closure labels and messages come from one state map", () => {
    expect(collectionClosureLabelKey("open")).toBe("collection.status.closing");
    expect(collectionClosureTitleKey("open")).toBe("collection.status.closing_title");
    expect(collectionClosureBodyKey("open")).toBe("collection.status.closing_body");
    expect(collectionClosureLabelKey("expired")).toBe("collection.status.closed");
    expect(collectionClosureTitleKey("expired")).toBe("collection.status.closed_title");
    expect(collectionClosureBodyKey("expired")).toBe("collection.status.closed_body");
    expect(collectionClosureLabelKey("cancelled")).toBeNull();
    expect(collectionClosureLabelKey(undefined)).toBeNull();
  });
});
