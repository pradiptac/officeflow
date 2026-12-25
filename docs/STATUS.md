# Status

**Current milestone:** M0, technical proof (`docs/milestones/M00-technical-proof.md`)
**Last updated:** 2026-12-25
**Application code:** none yet, by design.

## Done
- OpenCloud source audited; pin proposed; clean build verified.
- File semantics and tenant isolation tested on a live instance.
- ADR-001 to ADR-009 accepted by the owner.
- S3 storage proven, including outage and crash recovery (`poc/s3-storage`).
- Identity proven with Keycloak, including service accounts (`poc/identity`).
- Tenant create, backup, delete and restore proven (`poc/tenant-lifecycle`).

## Blockers
- None. ADR-010 needs approval, including a backup lifetime, before production use.

## Next smallest task
Event proof (item 2 in the milestone file): consume file events from NATS outside
OpenCloud and reconcile after missed events.

## Environment notes
- Build OpenCloud with `GOTOOLCHAIN=go1.26.12`.
- The blueprint document itself is not in this repository.
