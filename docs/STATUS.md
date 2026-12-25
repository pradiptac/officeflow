# Status

**Current milestone:** M0, technical proof (`docs/milestones/M00-technical-proof.md`)
**Last updated:** 2026-12-25
**Application code:** none yet, by design.

## Done
- OpenCloud source audited; pin proposed; clean build verified.
- File semantics and tenant isolation tested on a live instance.
- ADR-001 to ADR-010 accepted by the owner.
- S3 storage proven, including outage and crash recovery (`poc/s3-storage`).
- Identity proven with Keycloak, including service accounts (`poc/identity`).
- Tenant create, backup, delete and restore proven (`poc/tenant-lifecycle`).
- File events and reconciliation proven (`poc/events`).

## Blockers
- None. ADR-011 needs approval before the storage adapter (M3). The backup
  lifetime (ADR-010) must be chosen before production use.

## Next smallest task
SBOM and licence report including npm packages (item 2 in the milestone file).

## Environment notes
- Build OpenCloud with `GOTOOLCHAIN=go1.26.12`.
- The blueprint document itself is not in this repository.
