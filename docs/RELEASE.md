# Making a version

A version is a tag in git, such as `v1.0.0`. GitHub then builds the images, checks them again, stores them in its registry and makes a draft of a release with the lists
of all parts (`.github/workflows/release.yml`). Servers get the scripts from the tag and the images from the registry.

## Numbers
`1.2.3`: the last number for corrections, the middle one for something new. The first one changes only when going back needs a backup (ADR-047).

## Steps
1. `docs/STATUS.md` says what is new, and what must be done on servers (“Servers from before need …”).
2. All checks are green for this commit; the workflow refuses it otherwise. The long ones must be started (about 25 minutes):

   ```bash
   gh workflow run ci.yml
   ```
3. Tag it:

   ```bash
   git tag v1.0.0
   ```

   ```bash
   git push origin v1.0.0
   ```
4. After about 20 minutes there is a draft under “Releases”. Write in plain words what is new, and publish it. The files in it (`sbom-….json`, `licences.csv`, `images.txt`) stay
   with the version: with them you can say years later what was in it.
5. The first time only: under “Packages” of the repository, make each package public, or give the server an account that can read them (`docker login ghcr.io`).
6. Try it on a test server first, then `scripts/production.sh update`.

## Every month
- New versions of everything that is pinned: base images, Go, npm, PostgreSQL 17, Keycloak, Solr, Caddy, Valkey, ClamAV, lego; PDFium, Prometheus and Grafana too. CI looks every
  Monday for known vulnerabilities in our images and libraries, but not in unmodified images of others.
- A new OpenCloud: `docs/UPDATE.md`.

## If a vulnerability is known
Correct it, make a version with a new last number, update the servers the same day. If there is no correction yet, close the way to it, for example with `DMS_OPERATOR_NETWORKS`, or stop
the program concerned: without `reader` or `solr` the rest goes on, and without `clamav` too, but uploads wait.
