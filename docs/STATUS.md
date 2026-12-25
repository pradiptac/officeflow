# Status

**Current milestone:** M1, developer environment (`docs/milestones/M01-developer-environment.md`), waiting for go-ahead
**Completed:** M0, technical proof
**Last updated:** 2026-12-25
**Application code:** none yet, by design.

## Done
- OpenCloud source audited; v9.1.2 pinned; clean build verified.
- File semantics and tenant isolation tested on a live instance.
- ADR-001 to ADR-012 accepted by the owner.
- S3 storage proven, including outage and crash recovery (`poc/s3-storage`).
- Identity proven with Keycloak, including service accounts (`poc/identity`).
- Tenant create, backup, delete and restore proven (`poc/tenant-lifecycle`).
- File events and reconciliation proven (`poc/events`).
- Licence inventory done, with a repeatable check (`docs/licences`).
- Architecture and threat model written (`docs/ARCHITECTURE.md`, `docs/SECURITY.md`).

## Blockers
- None for M1. The backup
  lifetime (ADR-010) must be chosen before production use.

## Next smallest task
M1 step 1: Go service skeleton in `services/dms`.

## Environment notes
- Build OpenCloud with `GOTOOLCHAIN=go1.26.12`.
- The blueprint document itself is not in this repository.
