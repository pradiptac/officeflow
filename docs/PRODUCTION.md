# A real server

Why it is like this: ADR-048. This page is for the person who sets the server up and looks after it. `scripts/production-test.py` does
all of it on every change of the code, with an invented domain.

## What you need
| | |
|---|---|
| Server | Linux with systemd, Docker 28 or newer with Compose, git, python3, make. 4 cores, 16 GB of memory for a few organizations, 32 GB for 100 (`docs/LOAD.md`). An SSD large enough for all documents, on two mirrored disks |
| Domain | for example `dms.company.com`. That name and **all names below it** (`*.dms.company.com`) must lead to the server |
| Mail server | with STARTTLS, a sender address, and a login if it wants one |
| Place for backups | an S3 bucket at **another provider or in another building**, with an account of its own (`docs/BACKUP.md`) |
| Ports | open to the internet: only 80 and 443. SSH only for administrators |

Organizations get addresses such as `https://acme.dms.company.com`. Operators use `https://platform.dms.company.com`, and everybody signs in at `https://auth.dms.company.com`.

## Set up, once
Everything as root.

1. Docker must not fill the disk with logs. Write into `/etc/docker/daemon.json`, and restart Docker:

   ```json
   { "log-driver": "local" }
   ```
2. Get the version you want. `docs/RELEASE.md` says how one is made:

   ```bash
   git clone --branch v1.0.0 https://github.com/pradiptac/officeflow.git /srv/dms
   ```

   ```bash
   cd /srv/dms
   ```

   ```bash
   scripts/production.sh setup dms.company.com 1.0.0
   ```
3. Fill in what is empty in `.env`: the mail server, the place for backups, and what the next step needs.
4. Get the certificate for browsers (see “HTTPS”):

   ```bash
   scripts/production.sh https
   ```
5. Start:

   ```bash
   scripts/production.sh start
   ```
6. Make the keys for backups, **take `recovery.env` away from the server**, and make the first backup:

   ```bash
   scripts/backup.sh keys recovery.env
   ```

   ```bash
   scripts/backup.sh run
   ```
7. Let the server work by itself: backups every six hours, the list of destroyed documents every 15 minutes, the certificate every day, storage for new
   organizations every minute, and the start after a reboot:

   ```bash
   scripts/production.sh timers
   ```
8. Look whether everything is right:

   ```bash
   scripts/production.sh check
   ```
9. Invite the first operator. They set a password and a second factor, and then order organizations on `https://platform.dms.company.com`:

   ```bash
   docker compose run --rm tenantctl operator-add you@company.com
   ```

## Before the first customer
`check` looks at everything that a program can see. Only people can do the rest:

- [ ] `recovery.env` is in two safe places, and not on the server.
- [ ] A backup was restored on another computer, and somebody has opened documents there.
- [ ] The bucket keeps deleted objects for some days, `DMS_BACKUP_PROTECTED_DAYS` says how many, and no rule of the provider removes `audit/`.
- [ ] A service outside asks `https://platform.dms.company.com/api/v1/system/status` every minute and calls somebody if the answer is not `ok`. A dead server cannot send emails.
- [ ] Two people are operators, and an email about a problem has reached them.
- [ ] Somebody from outside has tested the security (`docs/PENETRATION_TEST.md`), and what was found is solved.
- [ ] A lawyer has looked at retention, destruction and the contracts for data protection.
- [ ] It is agreed how much may be lost at most, and how long a restore may take (`docs/BACKUP.md`).
- [ ] After the first day: ClamAV has got new signatures (`docker compose logs freshclam`), four backups are there, and “Health” is quiet.

## HTTPS
One certificate is good for the domain and all names below it. So a new organization works at once, and its name is in no public list of certificates.

**By itself.** Let's Encrypt gives such a certificate only to somebody who can change the DNS of the domain. Look for the company where the domain is managed in
<https://go-acme.github.io/lego/dns/>, and write its code into `.env` (`DMS_ACME_PROVIDER`, for example `cloudflare`) with an email address (`DMS_ACME_EMAIL`).
The account comes into the file `.env.dns`, one setting in each line, as that page says; it should be allowed to change only this domain:

```
CLOUDFLARE_DNS_API_TOKEN=...
```

```bash
chmod 600 .env.dns
```

The certificate is renewed when a third of its time is left. If that fails, operators get a warning ten days before the end.

**You bring one**, bought or from your company. It must be good for `dms.company.com` and `*.dms.company.com`. Do this again before it ends; operators are warned:

```bash
scripts/production.sh https certificate.pem key.pem
```

**An authority of your company**, for this certificate or that of your mail server, must be known to the programs:

```bash
scripts/production.sh authority company.pem
```

If the authority speaks ACME, write its address into `.env` as `DMS_ACME_SERVER`.

## Settings
All are in `.env`. After a change: `scripts/production.sh start`.

| Setting | Meaning |
|---|---|
| `DMS_OPERATOR_NETWORKS` | from where `platform.…` can be opened, such as `203.0.113.0/24 2001:db8::/32`. Everybody else gets “not found”. **Set it if operators have fixed addresses** |
| `DMS_TRUSTED_PROXIES` | addresses of a proxy in front of this server. It must pass encrypted connections to port 443. Without this setting all visitors count as one, and get locked out together |
| `DMS_POSTGRES_CACHE` | memory for the database, a quarter of the memory of the server |
| `DMS_IPV6` | `false` if Docker cannot use IPv6 on this server |
| `DMS_WEB_PROCESSES` | processes for the website, 2; more with more than 4 cores |

## Every day, and now and then
| | |
|---|---|
| Update | `scripts/production.sh update 1.0.1`: backup, new version, about a minute without pages. Back is the same with the old version (`docs/UPDATE.md`) |
| The server itself | security updates of Linux and Docker at least once a month. After a reboot everything starts by itself |
| Every month | read `docs/RELEASE.md`, “Every month”, and `systemctl list-timers 'dms-*'` |
| Every three months | restore a backup on another computer |
| Every year, or if somebody leaves | new passwords and keys: `scripts/secrets.sh` (`docs/SECURITY.md`) |
| Charts | `docs/MONITORING.md` |
| A problem | the page “Health”, then `docker compose ps`, `docker compose logs --tail 100 NAME`, `systemctl status 'dms-*'` |

## Limits
- One server. If it is dead, nobody can work until a new one is restored. That takes as long as in `docs/BACKUP.md`.
- The documents are on the disks of the server, not at a cloud provider. `docs/DECISIONS.md` ADR-048 says what would be different.
- Whoever is root on the server can read everything.
- Worker, platform and Keycloak can open connections to the internet, because the mail server is there. A firewall in front can restrict that to the mail server,
  the place for backups, the DNS company, Let's Encrypt, ClamAV and the image registry.
