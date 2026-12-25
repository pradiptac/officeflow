# Status

**Current milestone:** M0, technical proof (`docs/milestones/M00-technical-proof.md`)
**Last updated:** 2026-12-25
**Application code:** none yet, by design.

## Done
- OpenCloud source audited; pin proposed; clean build verified.
- File semantics and tenant isolation tested on a live instance.
- ADR-001 to ADR-011 accepted by the owner.
- S3 storage proven, including outage and crash recovery (`poc/s3-storage`).
- Identity proven with Keycloak, including service accounts (`poc/identity`).
- Tenant create, backup, delete and restore proven (`poc/tenant-lifecycle`).
- File events and reconciliation proven (`poc/events`).
- Licence inventory done, with a repeatable check (`docs/licences`).

## Blockers
- None. ADR-012 needs approval before M1. The backup
  lifetime (ADR-010) must be chosen before production use.

## Next smallest task
Architecture and threat-model documents (item 2 in the milestone file), then M1.

## Environment notes
- Build OpenCloud with `GOTOOLCHAIN=go1.26.12`.
- The blueprint document itself is not in this repository.
