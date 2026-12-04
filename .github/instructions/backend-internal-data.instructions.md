---
applyTo: "backend/internal/data/**/*"
---

# Data layer

- Change the [Ent schemas](../../backend/internal/data/ent/schema/) and regenerate as described in [`AGENTS.md`](../../AGENTS.md). Make generator or template changes at their sources.
- Ent generation does not write the application's Goose migrations. For deployed schema changes, follow the [database guide](../../docs/src/content/docs/en/contribute/development/backend/database.mdx#database-migrations) and add the required [SQLite](../../backend/internal/data/migrations/sqlite3/) and [PostgreSQL](../../backend/internal/data/migrations/postgres/) migrations. Verify the upgrade with existing data on both engines.
- Scope collection-owned reads and writes to the authorized collection, using its own predicate or a relationship to a collection-owned record. Follow the scoped methods in [`repo_entities.go`](../../backend/internal/data/repo/repo_entities.go). Confirm the ownership model before applying a collection predicate to a global or user-owned record.
- Follow the [repository test setup](../../backend/internal/data/repo/main_test.go), and use the existing transaction and mapping patterns in the affected repository.
