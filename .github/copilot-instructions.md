# ThingAtlas

Follow the repository [agent workflow](../AGENTS.md), including the [publication and contribution policy](../CONTRIBUTING.md#ai-assisted-contributions). Read the matching [path-specific instructions](instructions/) before editing.

- Use [`Taskfile.yml`](../Taskfile.yml) for development commands and [PR CI](workflows/pull-requests.yaml) for the checks that run on code changes. Read the current toolchain requirements in [`backend/go.mod`](../backend/go.mod) and [`frontend/package.json`](../frontend/package.json).
- Match checks to the change. `task pr` is a local convenience task that can modify files and does not cover the Playwright or PostgreSQL jobs. `task ui:fix` applies fixes; `pnpm run lint:ci` from `frontend/` checks without fixing.
- Use disposable databases for tests and migrations. If a port is occupied or SQLite is locked, identify the process and database first, then use an isolated port or database or stop a process you started.
