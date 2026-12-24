# Status

**Current milestone:** M0, technical proof (`docs/milestones/M00-technical-proof.md`)
**Last updated:** 2026-12-24
**Application code:** none yet, by design.

## Done
- OpenCloud source audited; pin proposed; clean build verified.
- File semantics and tenant isolation tested on a live instance.
- Five ADRs drafted, all awaiting owner approval.

## Blockers
- Approval of the ADRs, above all ADR-002 (instance topology).

## Next smallest task
S3 storage proof (item 2 in the milestone file). It does not depend on ADR-002.

## Environment notes
- Build OpenCloud with `GOTOOLCHAIN=go1.26.12`.
- The blueprint document itself is not in this repository.
