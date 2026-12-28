# Making a version

A version is a tag in git, such as `v1.0.0`. A button on GitHub builds the images, checks them again, stores them in the registry of GitHub and makes a draft of a release with the lists
of all parts (`.github/workflows/release.yml`). Publishing the draft makes the tag. Servers get the scripts from the tag and the images from the registry.

## Numbers
`1.2.3`: the last number for corrections, the middle one for something new. The first one changes only when going back needs a backup (ADR-047).

## Steps
1. `docs/STATUS.md` says what is new, and what must be done on servers (“Servers from before need …”).
   `docs/releases/NUMBER.md` says the same in plain words, for the people who get the version. It becomes the text of the release.
2. All checks must be green. On <https://github.com/pradiptac/officeflow/actions>: “CI”, “Run workflow”, `all`, about 25 minutes. This is not needed again if only documents
   have changed since the last time.
3. On the same page: “Release”, “Run workflow”, the number such as `1.0.0`. It stops if a check is not green or the number is used already.
4. After about 10 minutes there is a draft under “Releases”. Read its text, and click “Publish release”. Versions that begin with 0 are marked as
   “pre-release” by themselves. Now servers can get it. The files in it (`sbom-….json`, `licences.csv`,
   `images.txt`) stay with the version: with them you can say years later what was in it.
   If you do not want the version: delete the draft. Its number can then be used again.
5. The first time only: under “Packages” of the repository, make each package public, or give the server an account that can read them (`docker login ghcr.io`).
6. Try it on a test server first, then `scripts/production.sh update`.

## Every month
- New versions of everything that is pinned: base images, Go, npm, PostgreSQL 17, Keycloak, Solr, Caddy, Valkey, ClamAV, lego; PDFium, Prometheus and Grafana too. CI looks
  for known vulnerabilities in our images and libraries, but not in unmodified images of others. It does not start by itself (ADR-054): “CI”, “Run workflow”, `all`.
- A new OpenCloud: `docs/UPDATE.md`.

## If a vulnerability is known
Correct it, make a version with a new last number, update the servers the same day. If there is no correction yet, close the way to it, for example with `DMS_OPERATOR_NETWORKS`, or stop
the program concerned: without `reader` or `solr` the rest goes on, and without `clamav` too, but uploads wait.
