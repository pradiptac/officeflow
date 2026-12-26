# How much the DMS can carry

Measured on 2026-12-26 with `scripts/load.py` (ADR-046), on one computer with 4 cores and 16 GB. All programs ran on it, and the test itself too.

## Goal and result
The goal is one server of this size with 100 organizations and 1 million documents. The largest organization has a third of the documents and 5000 people.
300 people work at the same time, and each of them opens a page about every 10 seconds.

| | Goal | Measured |
|---|---|---|
| 95 of 100 pages are there after | 1 second | 0.43 seconds |
| 99 of 100 | 3 seconds | 0.69 seconds |
| Half of them | - | 0.13 seconds |
| Failed pages | 0 | 0 of 1186 |
| 100 files at once are accepted, stored, found | - | 1, 15 and 22 seconds |

The slowest pages of administrators are "retention is over" and "destroy documents", with 0.9 seconds in the largest organization.

| People at the same time | 95 of 100 pages after | Failed |
|---|---|---|
| 300 | 0.4 seconds | 0 |
| 450 | 1.3 seconds | 0 |
| 600 | 6.1 seconds | 0 |

With too many people the DMS gets slow, but nothing breaks. The first pages after a start take up to 5 seconds, because every program is slow in its first half minute.

## Repeat it
`scripts/load.py` fills the development stack with invented organizations. Only the organization `load` has real files. `make reset` removes everything again.

```bash
make dev
```

```bash
scripts/load.py prepare
```

The search index needs about 8 minutes more. Then:

```bash
make load
```

With `scripts/load.py prepare 30000` it is faster, but says less.

## What a server needs
| Part | Memory | Grows with |
|---|---|---|
| PostgreSQL | 1.5 GB (`DMS_POSTGRES_CACHE`, 1 GB) and free memory for its files | documents: 7.5 GB on disk for 1 million |
| Website | 450 MB for each process (`DMS_WEB_PROCESSES`, 2) | people |
| Search | 1 GB | documents: 1.8 GB on disk for 1 million |
| Virus scanner | 1 GB | - |
| Keycloak | 0.7 GB | organizations; measured with 3 |
| Reader of texts | 0.3 GB, more with large files | - |
| Each OpenCloud | 70 to 170 MB, one for each organization | organizations |
| All others | 0.3 GB | - |

100 organizations need 7 to 17 GB for their OpenCloud alone, so **a server for 100 organizations with files needs 32 GB, not 16**. This is calculated from 3 of them, not measured with 100.

## What limits it, and what to do
1. **Processor cores.** The website uses a third of them, then PostgreSQL, then the API. With more cores raise `DMS_WEB_PROCESSES` (about half of the cores), and the
   connections to the database with `pool_max_conns=…` in `DMS_DATABASE_URL`. Without it each program has as many as there are cores, but at least 4.
2. **Memory for the database.** `DMS_POSTGRES_CACHE` should be a quarter of what the server has.
3. **PostgreSQL on a server of its own** is the next step after that.

The limits for requests (ADR-041) and the alerts (ADR-039) fit: 300 people at work did not reach any of them, and waiting files are far below one hour.

## Known limits
- Files were 200 kB of text. Large files and scans take the virus scanner and the reader longer.
- Looking for a part of a title reads all titles of the organization: 0.3 seconds with 330,000 documents. The search is the better way.
- The check for problems reads some large tables every 30 seconds: 1.6 seconds with 1 million documents.
- A backup of 1 million documents was not measured.
