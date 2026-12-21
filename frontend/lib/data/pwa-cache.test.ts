import { describe, expect, test } from "vitest";
import { offlineApiRoutePattern, pwaColdStartGlobPatterns, pwaRuntimeCaching } from "./pwa-cache";

describe("PWA Workbox offline policy", () => {
  test("keeps snapshot and file routes out of the runtime cache", () => {
    const [offlineRule, apiRule] = pwaRuntimeCaching;
    expect(offlineRule?.handler).toBe("NetworkOnly");

    const offlinePaths = [
      "/api/v1/offline",
      "/api/v1/offline/collections/11111111-1111-4111-8111-111111111111/snapshot",
      "/api/v1/offline/collections/11111111-1111-4111-8111-111111111111/files/abc",
    ];
    for (const path of offlinePaths) {
      for (const url of [path, `https://atlas.example${path}`]) {
        expect(offlineApiRoutePattern.test(url), url).toBe(true);
        expect(offlineRule?.urlPattern.test(url), url).toBe(true);
      }
      expect(apiRule?.urlPattern.test(path), path).toBe(true);
    }
    expect(offlineApiRoutePattern.test("/api/v1/offlinex")).toBe(false);
    expect(offlineApiRoutePattern.test("https://atlas.example/api/v1/offlinex")).toBe(false);
    expect(offlineApiRoutePattern.test("/api/v1/items")).toBe(false);
    expect(offlineApiRoutePattern.test("https://atlas.example/api/v1/items")).toBe(false);
  });

  test("keeps the existing self-hosted API NetworkFirst opt-in cache for other routes", () => {
    const [, apiRule] = pwaRuntimeCaching;
    expect(apiRule?.handler).toBe("NetworkFirst");
    expect(apiRule?.method).toBe("GET");
    expect(apiRule?.options?.cacheableResponse.headers["X-ThingAtlas-Offline-Cache"]).toBe("allowed");
  });

  test("precaches the cold-start shell assets", () => {
    const patterns = pwaColdStartGlobPatterns.join(" ");
    for (const extension of ["html", "js", "css", "json", "webmanifest", "png", "svg", "wasm"]) {
      expect(patterns).toContain(extension);
    }
  });
});
