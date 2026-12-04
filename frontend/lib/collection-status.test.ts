import { describe, expect, test } from "vitest";
import {
  blockedClosureState,
  collectionClosureBodyKey,
  collectionClosureLabelKey,
  collectionClosureTitleKey,
  isCollectionBlocked,
  isCollectionClosureBlocked,
  isCollectionExportAvailable,
  isSubscriptionActivityBlocked,
} from "./collection-status";

describe("collection closure access", () => {
  test("an open or ended closure blocks ordinary access independently of activity", () => {
    expect(isCollectionBlocked({ subscriptionActivity: "active", closure: { state: "open" } })).toBe(true);
    expect(isCollectionBlocked({ subscriptionActivity: "active", closure: { state: "expired" } })).toBe(true);
    expect(isCollectionBlocked({ subscriptionActivity: "inactive", closure: { state: "cancelled" } })).toBe(true);
    expect(isCollectionBlocked({ subscriptionActivity: "active", closure: { state: "cancelled" } })).toBe(false);
    expect(isCollectionBlocked({ subscriptionActivity: "active" })).toBe(false);
    expect(isCollectionBlocked({ subscriptionActivity: "unconfirmed" })).toBe(true);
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

  test("subscription activity keeps its existing meaning", () => {
    expect(isSubscriptionActivityBlocked("inactive")).toBe(true);
    expect(isSubscriptionActivityBlocked("unconfirmed")).toBe(true);
    expect(isSubscriptionActivityBlocked("active")).toBe(false);
    expect(isSubscriptionActivityBlocked(undefined)).toBe(false);
  });

  test("exports stay available until the closure window ends", () => {
    expect(isCollectionExportAvailable({ closure: { state: "open" } })).toBe(true);
    expect(isCollectionExportAvailable({ closure: { state: "cancelled" } })).toBe(true);
    expect(isCollectionExportAvailable({ subscriptionActivity: "inactive" })).toBe(true);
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
