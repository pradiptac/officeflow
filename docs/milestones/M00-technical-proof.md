# M0: Repository audit and technical proof

| Acceptance criterion | State | Evidence |
|---|---|---|
| Upstream builds from a clean checkout | Done | `docs/UPSTREAM_OPENCLOUD.md`, build section |
| Baseline test results recorded | Done | same section |
| Storage POC works | Done | file semantics on `posix` and `decomposed`; S3 including outage and crash in `poc/s3-storage` |
| Identity integration POC works | Done | `poc/identity`: login, refused tokens, service accounts, disabled user |
| Tenant lifecycle POC works | Done | `poc/tenant-lifecycle`: create, back up, delete, restore |
| Event POC works | Done | `poc/events`: delivery, crash, lost events, reconciliation |
| Licence inventory | Done | `docs/licences/README.md`, including npm |
| Tenant isolation analysis completed | Done | ADR-002; two-tenant live test on both drivers |
| ADRs approved | ADR-001 to 011 accepted; 012 waiting | `docs/DECISIONS.md` |

## Remaining work, in order
1. Owner decision on ADR-012.
2. Architecture and threat-model documents, then M1.
