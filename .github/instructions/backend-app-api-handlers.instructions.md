---
applyTo: "backend/app/api/handlers/**/*.go,backend/app/api/routes.go"
---

# API handlers

- Read the route registration in [`routes.go`](../../backend/app/api/routes.go) and an existing handler with the same request shape, such as [`v1_ctrl_entities.go`](../../backend/app/api/handlers/v1/v1_ctrl_entities.go) or [`v1_ctrl_tags.go`](../../backend/app/api/handlers/v1/v1_ctrl_tags.go). Use the [HTTP adapters](../../backend/internal/web/adapters/) for ordinary JSON, path and query parameters. For multipart uploads or streaming, follow the existing handler with the same request shape.
- Match middleware to the endpoint's authentication, collection selection and role requirements. In collection-scoped handlers, resolve the collection from `services.NewContext(r.Context()).GID` after the route middleware runs. Pass that scope to the service or repository. See the root workflow for collection isolation checks.
- Keep HTTP parsing and responses in the handler. Call a collection-scoped repository for simple data access; use a service when the operation coordinates business rules or side effects.
- Keep Swagger annotations in sync with the route, request, response, status codes and security requirements. For API contract changes, follow the generation and verification steps in [`AGENTS.md`](../../AGENTS.md).
