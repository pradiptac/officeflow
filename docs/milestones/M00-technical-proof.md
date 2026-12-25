# M0: Repository audit and technical proof

| Acceptance criterion | State | Evidence |
|---|---|---|
| Upstream builds from a clean checkout | Done | `docs/UPSTREAM_OPENCLOUD.md`, build section |
| Baseline test results recorded | Done | same section |
| Storage POC works | Done | file semantics on `posix` and `decomposed`; S3 including outage and crash in `poc/s3-storage` |
| Identity integration POC works | Done | `poc/identity`: login, refused tokens, service accounts, disabled user |
| Tenant isolation analysis completed | Done | ADR-002; two-tenant live test on both drivers |
| ADRs approved | ADR-001 to 007 accepted; 008 and 009 waiting | `docs/DECISIONS.md` |

## Remaining work, in order
1. Owner decisions on ADR-008 and ADR-009.
2. Per-tenant provisioning proof: create, back up, restore and delete one
   instance by script; measure memory with real data.
3. Event proof: consume file events from NATS outside OpenCloud and reconcile
   after missed events.
4. SBOM and dependency licence report, including npm packages.
5. Architecture and threat-model documents, then M1.
