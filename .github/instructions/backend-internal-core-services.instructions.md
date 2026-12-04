---
applyTo: "backend/internal/core/services/**/*.go"
---

# Services

- Put orchestration and business rules here. Follow [`all.go`](../../backend/internal/core/services/all.go) for dependency wiring and [`service_entities.go`](../../backend/internal/core/services/service_entities.go) for an existing service.
- Use [`services.Context`](../../backend/internal/core/services/contexts.go) for operations that need the actor or request collection. Background work can use `context.Context` with an explicit collection ID when applicable. Carry that scope through collection-specific repository calls.
- Keep HTTP and data access details in the handlers and repositories, respectively. Use the repository's transaction pattern for changes that must succeed together. When an operation coordinates multiple writes or external side effects, account for partial failure and retries.
- Use the [service test setup](../../backend/internal/core/services/main_test.go) and [existing service tests](../../backend/internal/core/services/service_entities_test.go) for verification. Run the affected package tests, or `task go:test` for the whole backend.
