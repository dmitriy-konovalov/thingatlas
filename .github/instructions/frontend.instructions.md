---
applyTo: "frontend/**/*"
---

# Frontend

- Follow nearby Vue components and pages. Use TypeScript in `<script setup>` and import application components explicitly: [`nuxt.config.ts`](../../frontend/nuxt.config.ts) disables the default component directory scan. Use Nuxt's configured composable imports and file-based routing.
- Use [`useUserApi()`](../../frontend/composables/use-api.ts) for authenticated requests and `usePublicApi()` for public ones. Check [the client](../../frontend/lib/api/user.ts) and the relevant endpoint wrapper for real method names and response shapes. For API type changes, update the backend contract and regenerate as described in [`AGENTS.md`](../../AGENTS.md).
- The offline PWA snapshot, command, file-bytes and backup kit transports in [`frontend/lib/offline/source.ts`](../../frontend/lib/offline/source.ts) and [`frontend/lib/offline/backup-kit.ts`](../../frontend/lib/offline/backup-kit.ts) are exempt: they use same-origin `fetch` with `cache: "no-store"` because [offline contract v1](../../docs/offline-pwa-v1.md) requires typed `401`/`403` outcomes without the global redirect/session interceptors. The file and backup kit routes are documented in OpenAPI, and the command routes in offline contract v1, but their transports stay in this typed module.
- Reuse [`components/ui/`](../../frontend/components/ui/) and the surrounding page's styling and accessibility patterns. Put user-facing strings in [`locales/`](../../frontend/locales/) and use the existing translation conventions.
- Use `task ui:check` for types and `pnpm run lint:ci` from `frontend/` for lint. Use the [Vitest configuration](../../frontend/test/vitest.config.ts) for client integration tests with a running backend and [Playwright](../../frontend/test/e2e/) for browser behavior. See [`Taskfile.yml`](../../Taskfile.yml) for test entry points and their server setup.
