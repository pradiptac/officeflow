# Architecture decisions

Status values: Proposed (needs owner approval), Accepted, Superseded.
Baseline decisions come from the product blueprint, section 2.

## ADR-001: Pin OpenCloud v9.1.2 — Proposed
**Decision.** Develop against `v9.1.2` unmodified, consumed as a separate clone
or image, not as a submodule or a fork with patches.
**Why.** Newest tag on the current stable branch, with the December 2026
security fixes, and it builds and runs cleanly. `v9.3.0` is a rolling release on
a new storage-engine major version.
**Consequence.** Free fixes for this line stop around April 2027, before the
planned M11 release. By then choose one: buy a subscription, follow the rolling
channel, or maintain a fork. Keep the adapter thin so that any of them works.

## ADR-002: One OpenCloud instance per tenant — Proposed
**Decision.** Give each tenant its own OpenCloud instance behind the shared DMS
control plane. The adapter resolves tenant to instance endpoint, so a shared
instance for small tenants can be added later.
**Why.** A live two-tenant test on a shared instance separated ordinary users
correctly (users, files, spaces, sharing, search). The blueprint also requires
separation of administration, groups, quota and recovery:
- OpenCloud's administrative roles are platform-wide, not per tenant.
- Groups are not available in multi-tenant mode (startup requires the null driver).
- Upstream scopes the feature to small tenants and says storage isolation
  between tenants is not a goal (upstream ADR 0001).
- Upstream's multi-tenancy acceptance suite is two user-search scenarios.
**Cost.** About 160 MB RAM per idle instance, plus provisioning, upgrades,
monitoring and backup for each one.
**Benefit.** Per-tenant backup, restore, deletion, storage bucket and region.

## ADR-003: External OIDC provider (Keycloak) — Proposed
**Decision.** One external OIDC provider for DMS and OpenCloud. Do not use the
OpenCloud built-in IDP. DMS maps `issuer` + `subject`, never email.
**Why.** MFA, federation with customer directories and tenant claims are needed
in both systems. **Open.** Realm per tenant or shared realm; proof not done.

## ADR-004: Users never call OpenCloud directly — Proposed
**Decision.** OpenCloud is on a private network. Browsers talk to the DMS API,
which authorizes each request and calls OpenCloud. Tenant users, including
tenant administrators, get no OpenCloud administrative role.
**Why.** DMS policy (workflow state, classification, legal hold) is unknown to
OpenCloud, so any direct path would bypass it.
**Consequence.** Desktop and mobile sync clients are out of scope for the MVP,
and file bytes pass through the DMS.

## ADR-005: Do not ship the OpenCloud web UI — Proposed
**Decision.** Disable the `web` service in deployments; use the DMS frontend.
**Why.** The UI is AGPL-3.0 and would bypass DMS policy.
**Open.** The assets are embedded in the stock binary. Legal review decides
whether distributed images must be built without them.
