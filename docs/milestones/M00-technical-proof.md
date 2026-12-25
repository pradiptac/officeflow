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
| Architecture and threat model | Done | `docs/ARCHITECTURE.md`, `docs/SECURITY.md` |
| ADRs approved | Done; ADR-001 to 012 accepted | `docs/DECISIONS.md` |

**M0 is complete (2026-12-25).** Next: `docs/milestones/M01-developer-environment.md`.

## Carried forward
| Item | Due |
|---|---|
| Two upstream test packages (OpenSearch) could not run here | not needed, the DMS uses Solr |
| Check against the real S3 provider | before production |
| Large data sets, many tenants, upgrade between OpenCloud versions | M11 |
| Backup lifetime, RPO and RTO | owner, before production |
| Legal review of licences and retention | owner, before the first customer |
| Release path for OpenCloud after April 2027 | owner, before April 2027 |
