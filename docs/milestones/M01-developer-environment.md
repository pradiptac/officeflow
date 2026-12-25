# M1: Developer environment and CI

Not started. Begins after the owner's go-ahead.

| Acceptance criterion | State |
|---|---|
| A clean clone can start the development stack with one command | open |
| CI passes: format, lint, tests, race detector, image builds, scans | open |
| OpenCloud builds from the pinned commit, source unmodified | open |
| No secrets are committed; CI checks for them | open |

## Order of work
1. `services/dms`: Go module, configuration, logging, health endpoints, graceful stop.
2. First migration with tenants and the restricted database role for Row Level Security.
3. `apps/web`: Next.js skeleton that shows the API's health.
4. Compose stack: PostgreSQL, Valkey, NATS, Solr, Keycloak, S3 server, OpenCloud image
   without its web UI. Only the proxy is published.
5. CI in GitHub Actions, including vulnerability, secret and licence scans.
6. Developer guide in `README.md`.
