# M1: Developer environment and CI

| Acceptance criterion | State | Evidence |
|---|---|---|
| A clean clone starts the development stack with one command | Done | `make dev`; CI job `stack` does the same |
| CI passes: format, lint, tests, race detector, image builds, scans | Done; all four jobs green on 2026-12-25 | `.github/workflows/ci.yml` |
| OpenCloud builds from the pinned commit, source unmodified | Done | `deployments/docker/opencloud.Dockerfile` checks both; `poc/s3-storage` and `poc/identity` pass with it |
| No secrets are committed; CI checks for them | Done | `.env` is generated and ignored; `make secrets` |

## Deliberately not in M1
| Item | Where it belongs |
|---|---|
| Worker and scheduler processes | with their first real job (M3 and later); empty programs would be fake |
| Outbox and NATS streams | with the first event (M2 or M3) |
| Content Security Policy, rate limits | M2, together with login |
| Login for Solr, encrypted connections between services | before production; development uses private networks |
| Production deployment, secret manager, image registry | M11 |
| Automatic update proposals for dependencies | owner decision; opens pull requests |
| Company fork of OpenCloud | not needed while the source is unmodified (ADR-001) |
