import { defineNuxtConfig } from "nuxt/config";
import { pwaManifest } from "./lib/data/pwa-manifest";
import { pwaColdStartGlobPatterns, pwaRuntimeCaching } from "./lib/data/pwa-cache";

// https://v3.nuxtjs.org/api/configuration/nuxt.config
export default defineNuxtConfig({
  ssr: false,

  components: {
    dirs: [],
  },

  build: {
    transpile: ["vue-i18n"],
  },

  modules: [
    "@nuxtjs/tailwindcss",
    "@pinia/nuxt",
    "@vueuse/nuxt",
    "@vite-pwa/nuxt",
    "unplugin-icons/nuxt",
    "shadcn-nuxt",
    "@nuxt/eslint",
  ],

  eslint: {
    config: {},
  },

  // Runtime config for OpenTelemetry
  // Note: otelEnabled is determined automatically by querying the backend status endpoint.
  // When the backend has telemetry enabled, the frontend will automatically enable it.
  runtimeConfig: {
    public: {
      // OpenTelemetry configuration (can be overridden by environment variables)
      otelServiceName: process.env.NUXT_PUBLIC_OTEL_SERVICE_NAME || "homebox-frontend",
      otelServiceVersion: process.env.NUXT_PUBLIC_OTEL_SERVICE_VERSION || "1.0.0",
      otelSampleRate: process.env.NUXT_PUBLIC_OTEL_SAMPLE_RATE || "1.0",
      otelDebug: process.env.NUXT_PUBLIC_OTEL_DEBUG || "false",
    },
  },

  nitro: {
    devProxy: {
      "/api": {
        target: "http://localhost:7745/api",
        ws: true,
        changeOrigin: true,
      },
    },
  },

  app: {
    head: {
      script: [{ src: "/set-theme.js" }],
      // The SPA shell carries the icon links so the browser reads them before
      // any client-side code runs. Versioned filenames keep a previously cached
      // Grid/HomeBox icon from masking the current artwork.
      link: [
        { rel: "icon", type: "image/svg+xml", href: "/favicon-address.svg", sizes: "any" },
        { rel: "mask-icon", href: "/mask-icon-address.svg", color: pwaManifest.theme_color },
        { rel: "apple-touch-icon", sizes: "180x180", href: "/apple-touch-icon.png" },
      ],
    },
  },

  css: ["@/assets/css/main.css"],

  pwa: {
    workbox: {
      // Keep the SPA shell and its build assets precached for cold offline start.
      globPatterns: pwaColdStartGlobPatterns,
      // The main app shell chunk is slightly over Workbox's 2 MiB default after
      // the offline forms and templates modules; keep precaching the cold-start shell.
      maximumFileSizeToCacheInBytes: 3 * 1024 * 1024,
      navigateFallbackDenylist: [/^\/api/],
      cleanupOutdatedCaches: true,
      // The first NetworkOnly rule keeps /api/v1/offline/* out of runtime cache.
      runtimeCaching: pwaRuntimeCaching,
    },
    registerType: "autoUpdate",
    injectRegister: "script",
    injectManifest: {
      swSrc: "sw.js",
    },
    devOptions: {
      // Enable to troubleshoot during development
      enabled: false,
    },
    manifest: pwaManifest,
  },
  postcss: {
    plugins: {
      tailwindcss: {},
      autoprefixer: {},
    },
  },

  compatibilityDate: "2024-11-29",
});
