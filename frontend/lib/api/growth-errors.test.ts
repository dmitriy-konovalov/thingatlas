import { describe, expect, test, vi } from "vitest";
import { commercialErrorMessageKey, uploadPhotosUntilCommercialLimit } from "./growth-errors";

describe("commercial error message mapping", () => {
  test("maps every stable code to its shared translation key", () => {
    expect(commercialErrorMessageKey(403, { code: "itemLimitReached", error: "commercial usage limit reached" })).toBe(
      "api.errors.commercial.itemLimitReached"
    );
    expect(commercialErrorMessageKey(403, { code: "attachmentLimitReached" })).toBe(
      "api.errors.commercial.attachmentLimitReached"
    );
    expect(commercialErrorMessageKey(403, { code: "collectionSlotLimitReached" })).toBe(
      "api.errors.commercial.collectionSlotLimitReached"
    );
    expect(commercialErrorMessageKey(403, { code: "guestLimitReached" })).toBe(
      "api.errors.commercial.guestLimitReached"
    );
    expect(commercialErrorMessageKey(403, { code: "collectionUnavailable" })).toBe(
      "api.errors.commercial.collectionUnavailable"
    );
  });

  test("returns null for a missing or unknown code so callers keep the generic toast", () => {
    expect(commercialErrorMessageKey(403, { error: "commercial usage limit reached" })).toBeNull();
    expect(commercialErrorMessageKey(403, { code: "someFutureCode" })).toBeNull();
    expect(commercialErrorMessageKey(403, { code: "" })).toBeNull();
    expect(commercialErrorMessageKey(403, null)).toBeNull();
    expect(commercialErrorMessageKey(403, "itemLimitReached")).toBeNull();
  });

  test("only a forbidden response is a commercial growth rejection", () => {
    expect(commercialErrorMessageKey(200, { code: "itemLimitReached" })).toBeNull();
    expect(commercialErrorMessageKey(413, { code: "attachmentLimitReached" })).toBeNull();
    expect(commercialErrorMessageKey(507, { code: "attachmentLimitReached" })).toBeNull();
  });
});

describe("photo upload retry after a commercial limit", () => {
  test("keeps the failed photo and the rest, and a retry sends only those", async () => {
    const photos = ["first.jpg", "second.jpg", "third.jpg"];
    const calls: string[] = [];
    const responses: Record<string, { error: boolean; status: number; data: unknown }> = {
      "first.jpg": { error: false, status: 201, data: {} },
      "second.jpg": { error: true, status: 403, data: { code: "attachmentLimitReached" } },
      "third.jpg": { error: false, status: 201, data: {} },
    };
    const upload = vi.fn(async (photo: string) => {
      calls.push(photo);
      return responses[photo]!;
    });

    const firstAttempt = await uploadPhotosUntilCommercialLimit(photos, upload);

    expect(firstAttempt.limitMessageKey).toBe("api.errors.commercial.attachmentLimitReached");
    expect(firstAttempt.remaining).toEqual(["second.jpg", "third.jpg"]);
    expect(calls).toEqual(["first.jpg", "second.jpg"]);

    calls.length = 0;
    responses["second.jpg"] = { error: false, status: 201, data: {} };
    const retry = await uploadPhotosUntilCommercialLimit(firstAttempt.remaining, upload);

    expect(retry.limitMessageKey).toBeNull();
    expect(retry.remaining).toEqual([]);
    expect(calls).toEqual(["second.jpg", "third.jpg"]);
  });

  test("does not stop on non-commercial failures", async () => {
    const calls: string[] = [];
    const result = await uploadPhotosUntilCommercialLimit(["one", "two"], async photo => {
      calls.push(photo);
      return photo === "one" ? { error: true, status: 507, data: {} } : { error: false, status: 201, data: {} };
    });

    expect(calls).toEqual(["one", "two"]);
    expect(result.remaining).toEqual([]);
    expect(result.failures).toHaveLength(1);
    expect(result.failures[0]!.status).toBe(507);
  });
});
