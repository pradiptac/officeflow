# Corporate DMS Engineering Rules

## Product
A multi-tenant corporate DMS built with Go and Next.js, using a pinned
OpenCloud Community release as the file platform.

## Session continuity
Read `docs/STATUS.md` and `docs/DECISIONS.md` before continuing. Update them
after meaningful work. The repository, not chat history, is the source of truth.
Do not start a milestone while the current one has failing acceptance criteria.

## Documents that must always be current
- `docs/API.md`: every change of the API changes it in the same commit. Change the
  OpenAPI file, run `make api-docs`, and correct the hand-written part if a rule changed.
- `docs/FEATURES.md`: every change of what people can do changes it in the same
  commit, also the list "Not there yet".
- Work is not finished while one of them is out of date. Tests compare what they can.

## Architecture
- Go DMS modular monolith plus independent workers.
- PostgreSQL is authoritative for DMS business data.
- OpenCloud owns its file metadata and storage. Never write to its storage tree.
- Next.js is the presentation layer; the backend enforces all security.
- Solr is a search index, never the authorization source of truth.
- Valkey (instead of Redis, ADR-012) is cache/coordination, never the only store of workflow state.

## Multi-tenancy
- Every tenant-owned query requires tenant context.
- Never trust a client-supplied tenant ID without membership validation.
- Tenant ID is part of cache keys and search filters.
- Add cross-tenant negative tests for every resource domain.
- OpenCloud's Admin and Space Admin roles are platform-wide. Never give them to
  a tenant's users, including tenant administrators.

## Security
- No secrets in source control.
- Validate and authorize every API action. Deny overrides allow.
- External links use random tokens and support revocation and expiry.
- Legal hold blocks destruction. Audit sensitive actions.
- Do not log file contents, credentials or signed URLs.
- Do not write unpatched upstream vulnerabilities into this repository.

## Engineering
- Add tests and migrations with each feature. Never modify an applied migration.
- Use context cancellation, timeouts, and idempotency for retryable operations.
- Use a transactional outbox for event publication.
- No fake implementations: no TODO endpoints, mock auth or hard-coded tenants.

## Workflow
- Definitions are versioned; running instances pin an immutable version.
- Every task action is auditable. Restarts must not lose tasks or timers.
- Concurrent decisions are protected against duplicate transitions.

## OpenCloud upstream
- Pin, build commands and verified behaviour: `docs/UPSTREAM_OPENCLOUD.md`.
- Build the pinned release with Go 1.26.x (`GOTOOLCHAIN=go1.26.12`). Go 1.27
  breaks its code generator.
- Prefer configuration and public APIs. Record any patch in the upstream doc.
