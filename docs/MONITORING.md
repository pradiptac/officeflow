# Monitoring

For the people who run the platform. The reasons are in ADR-039.

## What you must set up
1. **The mail server** (`DMS_SMTP_…`) for the program `platform`. All active operators get the emails; `tenantctl operator-add` adds one.
2. **A watcher outside.** If the server is down, it cannot tell you. Let a service at another place ask every minute for
   `https://platform.YOUR-DOMAIN/api/v1/system/status`. The answer must be status 200 with `{"status":"ok"}`. It should tell you by a way
   that does not need your mail server, such as a text message.
   | Answer | Meaning |
   |---|---|
   | `ok` | The database works, somebody looks for problems, and emails can be sent |
   | `degraded` | Nobody is told about problems: look at the page “Health” |
   | `unavailable`, or none | The database, the program or the server is down |

   Do the same for the address of one organization: its status shows whether people can work.
3. **The disk of the server.** The emails warn at 90 % of the disk on which the programs run. If the database or the storage has another disk, watch it as well.

## Emails
| Subject | When |
|---|---|
| “Urgent: …” | Something urgent has been there for two minutes; again after a day |
| “To look at: …” | Something else is new; at most one a day, again after a week |
| “Nothing urgent any more”, “Everything works again” | The urgent ones are over |

There are at least ten minutes between two emails. Each has everything that is open.

## Urgent alerts and what to do first
| Alert | First steps |
|---|---|
| A program gives no sign of life | `docker compose ps`, then `docker compose logs PROGRAM`. Does it start again and again? |
| A program cannot reach a service | Is that service running? The other parts go on; what needs it waits |
| A program answers with errors | Look for `"level":"ERROR"` in its log. Every entry has a `request_id`, which people see in the error message as well |
| A program is slow | The charts show which route and which service behind it. Many uploads or a full processor are usual reasons |
| The disk is almost full | Old images: `docker image prune`. Then the logs, the database, the storage. **A full disk stops the database** |
| The last backup is too old | `docs/BACKUP.md`; the log of the last run says why |
| A log was changed, or is not protected | `docs/SECURITY.md`, “When the logs do not fit” |
| The worker cannot reach “new virus signatures” | They are too old. `docker compose logs freshclam`; it must reach `database.clamav.net` |
| Certificates between the programs end soon | `scripts/secrets.sh certificates`, at night: everything starts again. **After the end nothing works any more** (`docs/SECURITY.md`) |
| The list of destroyed documents was not stored | The same place and account as the backups; probably backups are late soon |
| Many logins fail | Keycloak locks an account after some wrong passwords. Its log names the realm and the IP address. Block the address in front of the DMS if it goes on |
| Many wrong links, passwords or codes | One link is locked after ten wrong passwords. The audit log of the organization names the link. Many different ones: block the address |
| Uploads, storage, workflows, emails or search of an organization | `tenantctl problems` has the details |

## Charts
They are optional, and useful to see how something began.

```bash
make monitoring
```

This starts Prometheus and Grafana at <http://localhost:3300> (user `admin`, password `GRAFANA_ADMIN_PASSWORD` in `.env`). Both are only
reachable on the server itself. From another computer:

```bash
ssh -L 3300:localhost:3300 YOUR-SERVER
```

`make monitoring-stop` stops them and keeps the numbers, which are deleted after 30 days. `make test-monitoring` checks that every chart gets
its numbers.

CI does not scan these two programs for vulnerabilities. Update their versions in `deployments/monitoring/compose.yaml` about once a month.

You can use another monitoring system instead. It must reach port 9090 of `api`, `worker` and `platform` (`DMS_METRICS_ADDR`), and send
the header `Authorization: Bearer` with `DMS_METRICS_TOKEN`. Without this setting the port is closed.

| Numbers | From |
|---|---|
| `dms_http_request_duration_seconds`, `dms_http_body_bytes_total` | `api`, `platform`: requests, errors, bytes in and out |
| `dms_job_duration_seconds` | `worker`: duration and result of its work |
| `dms_service_request_duration_seconds`, `dms_service_up` | all: requests to storage, search and the other services |
| `dms_database_connections`, `dms_disk_used_ratio` | all |
| `dms_queue_waiting`, `dms_queue_oldest_seconds`, `dms_problems`, `dms_tenants…`, `dms_stored_bytes`, `dms_quota_bytes`, `dms_programs`, `dms_alerts`, `dms_backup_age_seconds`, `dms_destruction_list_age_seconds` | `platform`, from the database; the first three are counted once a minute |
| `dms_logins_failed_total`, `dms_links_refused_total` | `platform`, `api` |
| `dms_requests_refused_total` | `api`, `platform`: over the limit (ADR-041), by `address`, `guess` (unknown sessions), `person` or `tenant`. If `person` or `tenant` appear in normal work, the limits are too low |

## Logs
Every program writes one JSON object per line. `request_id` connects an entry with what a person saw. Logs have no content of documents, no
passwords, no tokens and no paths with secrets, but IDs of organizations and people. Decide how long to keep them.
