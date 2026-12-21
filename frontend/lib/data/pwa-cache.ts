/**
 * Workbox runtime cache rules for the PWA build.
 *
 * The offline snapshot/file/backup routes must never be answered from the
 * service worker cache: the client validates and stores snapshots explicitly
 * in IndexedDB. Other self-hosted API GET requests keep their existing
 * NetworkFirst cache, which only accepts responses that opt in with the
 * X-ThingAtlas-Offline-Cache header.
 */
export const offlineApiRoutePattern = /(?:^|\/\/[^/]+)\/api\/v1\/offline(?:\/|$)/;

export const pwaColdStartGlobPatterns = ["**/*.{js,css,html,png,svg,ico,json,webmanifest,woff,woff2,wasm}"];

export const pwaRuntimeCaching = [
  {
    urlPattern: offlineApiRoutePattern,
    handler: "NetworkOnly" as const,
  },
  {
    urlPattern: /^\/api/,
    handler: "NetworkFirst" as const,
    method: "GET" as const,
    options: {
      // The API opts in on self-hosted instances. Cloud inventory and
      // activity must come from the server, not an offline response.
      cacheName: "self-hosted-api-cache",
      cacheableResponse: {
        statuses: [200],
        headers: { "X-ThingAtlas-Offline-Cache": "allowed" },
      },
      expiration: { maxAgeSeconds: 60 * 60 * 24 },
    },
  },
];
