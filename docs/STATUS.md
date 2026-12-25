# Status

**Current milestone:** M0, technical proof (`docs/milestones/M00-technical-proof.md`)
**Last updated:** 2026-12-25
**Application code:** none yet, by design.

## Done
- OpenCloud source audited; pin proposed; clean build verified.
- File semantics and tenant isolation tested on a live instance.
- ADR-001 to ADR-005 accepted by the owner.
- S3 storage proven, including outage and crash recovery (`poc/s3-storage`).

## Blockers
- None. ADR-006 and ADR-007 need approval before the storage adapter (M3).

## Next smallest task
Identity proof (item 2 in the milestone file): external OIDC provider, login, and
a DMS service acting for a user without holding their password.

## Environment notes
- Build OpenCloud with `GOTOOLCHAIN=go1.26.12`.
- The blueprint document itself is not in this repository.
