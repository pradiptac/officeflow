# Status

**Current milestone:** M0, technical proof (`docs/milestones/M00-technical-proof.md`)
**Last updated:** 2026-12-25
**Application code:** none yet, by design.

## Done
- OpenCloud source audited; pin proposed; clean build verified.
- File semantics and tenant isolation tested on a live instance.
- ADR-001 to ADR-007 accepted by the owner.
- S3 storage proven, including outage and crash recovery (`poc/s3-storage`).
- Identity proven with Keycloak, including service accounts (`poc/identity`).

## Blockers
- None. ADR-008 and ADR-009 need approval before M1.

## Next smallest task
Per-tenant provisioning proof (item 2 in the milestone file): create, back up,
restore and delete one instance by script.

## Environment notes
- Build OpenCloud with `GOTOOLCHAIN=go1.26.12`.
- The blueprint document itself is not in this repository.
