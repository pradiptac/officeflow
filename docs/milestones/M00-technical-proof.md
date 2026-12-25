# M0: Repository audit and technical proof

| Acceptance criterion | State | Evidence |
|---|---|---|
| Upstream builds from a clean checkout | Done | `docs/UPSTREAM_OPENCLOUD.md`, build section |
| Baseline test results recorded | Done | same section |
| Storage POC works | Done | file semantics on `posix` and `decomposed`; S3 including outage and crash in `poc/s3-storage` |
| Identity integration POC works | Not started | tests so far used basic auth against LDAP |
| Tenant isolation analysis completed | Done | ADR-002; two-tenant live test on both drivers |
| ADRs approved | ADR-001 to 005 accepted; 006 and 007 waiting | `docs/DECISIONS.md` |

## Remaining work, in order
1. Owner decisions on ADR-006 and ADR-007.
2. Identity proof: external OIDC provider, login, and a DMS service acting for a
   user without holding their password.
3. Per-tenant provisioning proof: create, back up, restore and delete one
   instance by script; measure memory with real data.
4. Event proof: consume file events from NATS outside OpenCloud and reconcile
   after missed events.
5. SBOM and dependency licence report, including npm packages.
6. Architecture and threat-model documents, then M1.
