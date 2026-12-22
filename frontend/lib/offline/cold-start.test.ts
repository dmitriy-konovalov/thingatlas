import { describe, expect, test } from "vitest";
import { checkOfflineColdStartReadiness } from "./cold-start";

function cacheStorageFor(entries: Record<string, string[]>) {
  return {
    async keys() {
      return Object.keys(entries);
    },
    async open(name: string) {
      return {
        async keys() {
          return (entries[name] ?? []).map(url => ({ url }));
        },
      };
    },
  };
}

describe("offline cold-start readiness", () => {
  test("explains that insecure origins cannot register a service worker", async () => {
    expect(
      await checkOfflineColdStartReadiness({
        isSecureContext: false,
        serviceWorker: null,
        caches: null,
      })
    ).toEqual({ state: "insecure_context", cachedEntries: 0 });
  });

  test("reports unsupported when service workers are unavailable", async () => {
    expect(
      await checkOfflineColdStartReadiness({
        isSecureContext: true,
        serviceWorker: null,
        caches: cacheStorageFor({}),
      })
    ).toEqual({ state: "unsupported", cachedEntries: 0 });
  });

  test("waits while the service worker is not activated yet", async () => {
    expect(
      await checkOfflineColdStartReadiness({
        isSecureContext: true,
        serviceWorker: { getRegistration: async () => ({ active: { state: "activating" } }) },
        caches: cacheStorageFor({}),
      })
    ).toEqual({ state: "pending", cachedEntries: 0 });

    expect(
      await checkOfflineColdStartReadiness({
        isSecureContext: true,
        serviceWorker: { getRegistration: async () => undefined },
        caches: cacheStorageFor({}),
      })
    ).toEqual({ state: "pending", cachedEntries: 0 });
  });

  test("reports missing shell when the precache has no root document", async () => {
    const readiness = await checkOfflineColdStartReadiness({
      isSecureContext: true,
      serviceWorker: { getRegistration: async () => ({ active: { state: "activated" } }) },
      caches: cacheStorageFor({
        "workbox-precache-v2-https://example.test/": [
          "https://example.test/_nuxt/entry.js",
          "https://example.test/home",
        ],
        "other-cache": ["https://example.test/"],
      }),
    });
    expect(readiness).toEqual({ state: "shell_missing", cachedEntries: 2 });
  });

  test("is ready when the active worker precached the revisioned root shell", async () => {
    const readiness = await checkOfflineColdStartReadiness({
      isSecureContext: true,
      serviceWorker: { getRegistration: async () => ({ active: { state: "activated" } }) },
      caches: cacheStorageFor({
        "workbox-precache-v2-https://example.test/": [
          "https://example.test/?__WB_REVISION__=abc123",
          "https://example.test/_nuxt/entry.js",
        ],
      }),
    });
    expect(readiness).toEqual({ state: "ready", cachedEntries: 2 });
  });
});
