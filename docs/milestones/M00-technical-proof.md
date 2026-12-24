# M0: Repository audit and technical proof

| Acceptance criterion | State | Evidence |
|---|---|---|
| Upstream builds from a clean checkout | Done | `docs/UPSTREAM_OPENCLOUD.md`, build section |
| Baseline test results recorded | Done | same section |
| Storage POC works | Partial | upload, checksum, versions, trash and restore pass on `posix` and `decomposed`; **S3 not tested** |
| Identity integration POC works | Not started | tests so far used basic auth against LDAP |
| Tenant isolation analysis completed | Done | ADR-002; two-tenant live test on both drivers |
| ADRs approved | Waiting for owner | `docs/DECISIONS.md` |

## Remaining work, in order
1. Owner decisions on ADR-001 to ADR-005.
2. S3 proof: `decomposeds3` against an S3-compatible server, including a storage
   outage during upload.
3. Identity proof: external OIDC provider, login, and a DMS service acting for a
   user without holding their password.
4. Per-tenant provisioning proof: create, back up, restore and delete one
   instance by script; measure memory with real data.
5. Event proof: consume file events from NATS outside OpenCloud and reconcile
   after missed events.
6. SBOM and dependency licence report, including npm packages.
7. Architecture and threat-model documents, then M1.
