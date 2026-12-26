# Backup and restore

What is copied, why and how safe it is: ADR-038. This page is for the people who run the servers.

## Set up, once
1. Get a bucket at another place, with an account of its own that can do nothing else. It must not belong to the same provider account
   as the servers. Turn on what the provider has against deletion (versions or object lock), so that somebody who takes the server
   over cannot delete the backups.
2. Write into `.env`:

   | Setting | Meaning |
   |---|---|
   | `DMS_BACKUP_URL` | address of the bucket, such as `https://s3.example/dms-backup` |
   | `DMS_BACKUP_ACCESS_KEY`, `DMS_BACKUP_SECRET_KEY` | its account |
   | `DMS_BACKUP_DAYS` | after so many days nothing of a backup is left. The worker prints it on certificates of destruction, so restart it |
   | `DMS_BACKUP_PROTECTED_DAYS` | how many of these days the provider keeps deleted objects; leave it out if it keeps none |

   In development `scripts/backup.sh store` does steps 1 and 2 on this computer, except for `DMS_BACKUP_DAYS`.
3. Make the keys:

   ```bash
   scripts/backup.sh keys recovery.env
   ```

   **Take `recovery.env` away from the server** and keep it in two safe places, for example a password manager and a printed copy in a
   safe. With it everybody can read all backups. Without it nobody can, not even we.
4. Let the server do this by itself, for example with cron. Several backups a day cost little, because files are stored only once:

   ```
   5 */6 * * *   cd /srv/dms && scripts/backup.sh run
   */15 * * * *  cd /srv/dms && scripts/backup.sh note
   ```

   The second line stores the list of destroyed documents, and copies of the seals of the logs under `audit/` (ADR-042). If the provider
   can remove old objects by itself, `audit/` must be left out. A document that was destroyed after the last list comes back with a restore.

## Look after it
- The page "Health" for operators says when the last backup was made, and warns after 27 hours; for the list after 70 minutes.
- `scripts/backup.sh list` shows all backups, `scripts/backup.sh check` looks whether anything is missing. `check all` reads everything
  and compares it; do this every month.
- Restore a backup on another computer **every three months** and after every large change. A backup that was never restored is only a hope.
- If a backup fails, old ones are not removed. So after a long failure backups are older than `DMS_BACKUP_DAYS` says.

## Restore
On a computer with Docker and **the same or a newer version** of this repository, on which nothing of the DMS exists:

```bash
scripts/backup.sh restore /path/to/recovery.env
```

This takes the newest backup. An ID from `scripts/backup.sh list` as a second word takes another one; without `.env` this command shows them:

```bash
docker compose --env-file /path/to/recovery.env -f deployments/backup/compose.yaml run --rm reader list
```

The images must be there already: from the image registry, or in development from an earlier `make dev`. The script brings back the
passwords, databases, OpenClouds and files, destroys again what was destroyed after the backup, and starts everything. It ends all
sessions and has the search index written again. If it stops in the middle, delete what it made (`make reset`, then `.env`) and begin again.
It never writes over something that exists.

### Afterwards
Everything is as it was when the backup began. What happened later is lost, so:
1. Tell the organizations from when the data is. Documents that were uploaded later must be uploaded again. Numbers that they had
   may be given again.
2. Rights that were taken away later are back: people who were disabled, shares, links for people outside. Ask the administrators to look at
   them. The worker sends reminders that are due once more.
3. If somebody has broken into the old server, change everything with `scripts/secrets.sh` before you open the new one (`docs/SECURITY.md`, “After a theft”), and
   make new keys for the backups with a new bucket.
4. The worker now compares all files with OpenCloud. Look at the page "Health" and at `tenantctl problems` when it has finished;
   until then the page may say that the last check was not complete. `tenantctl check-all` starts it again.
5. Remove `recovery.env` from the server, and check that the backups go on.

### On another computer, as a test or for one organization
- Do not set up the two cron lines there: the copy knows the account of the backups and would write to the same place.
- Keep it away from the real mail server; its worker would send reminders to real people.
- One organization alone cannot be restored over the running one. Restore everything at another place, and take the documents that
  are needed from there. Afterwards delete the copy with its volumes: it holds the documents of everybody.

## How long it takes
`make drill` proves all this on every change: it deletes the whole development stack with its passwords and restores it. That takes
about one minute with three organizations and little data. With much data the connection to the bucket decides: 1 TB takes about two and a half hours at 1 Gbit/s.

| | Goal, to be confirmed by the owner before production | What it depends on |
|---|---|---|
| Lost at most (RPO) | the last 6 hours | how often `run` is started |
| Running again after (RTO) | 4 hours and the time for copying | a computer that is ready, and `recovery.env` at hand |
