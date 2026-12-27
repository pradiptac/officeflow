# Changing versions, and going back

Why it works like this: ADR-047. This page is for the people who run the servers.

## Before every update
1. Read `docs/STATUS.md` for "Servers from before need …".
2. Make a backup: `scripts/backup.sh run`. It is the last way back if everything else fails.
3. Keep the images of the version that runs now.

## Update the DMS
On a real server this does everything, with a backup first. In development `make dev` does it with the code that is there. The database is changed first, then the programs start again.

```bash
scripts/production.sh update 1.0.1
```

- People stay signed in. The pages are away for about a minute.
- Files that were on their way are stored afterwards.

## Go back
Start the previous version again, with the same command and its number, with **the database as it is now**. Nothing is lost, not even what people did in between. This works for one version back,
because every change of the database must also suit the version before.

Never change the database back by hand. If the database itself is damaged, restore the backup (`docs/BACKUP.md`). Then everything since the backup is lost.

`.env` and `.tenants` belong to the data, not to a version. Take them along in both directions.

## Another OpenCloud
Each organization has its own OpenCloud, so a new version can be tried with one organization first.

1. Put the version and its commit into `deployments/docker/opencloud.Dockerfile`, and build the image. To only try it, without changing the file:

   ```bash
   OPENCLOUD_VERSION=9.3.0 OPENCLOUD_COMMIT=c7e987da9836e5542db0efd81ea54cc2ccba8b4d docker compose --profile images build opencloud-image
   ```

2. Rehearse it on a computer without real data. The first command deletes nothing but makes an organization; the second needs `dev` and `demo` on the new version:

   ```bash
   scripts/upgrade.py opencloud 9.1.2 9.3.0
   ```

   ```bash
   make contract
   ```

3. Change one organization, and look at it for some days:

   ```bash
   scripts/files.sh opencloud SLUG 9.3.0
   ```

   This first copies the data of this OpenCloud on the same computer. Its files are away for a few seconds, longer if it has many.
4. Go back, if needed, with the old version as the last word. Nothing is lost.
5. When it is good for all, change the version in `compose.yaml` and `deployments/opencloud/compose.yaml`, and give `pinned` as the version for the first organization.

If the old version cannot read the data any more, `scripts/files.sh opencloud SLUG copy` brings back the copy from step 3. **Files that were stored since then are
lost for the DMS**: the page "Storage" shows them as missing. So use it only if step 4 does not work, and soon.

## Another Keycloak
Change the version in `compose.yaml`. Our page `deployments/keycloak/dms/login/info.ftl` replaces `theme/base/login/info.ftl` in Keycloak's `keycloak-themes` archive: if that one has changed, take
the change over. Then look at the pages: signing in, a wrong password, a forgotten one, and an invitation. `make smoke e2e` tests that they work, not how they look.

## What was tried
`scripts/upgrade.py` signs in, stores files, versions and one in the trash, leaves one file on its way, changes the version, and compares every document and every
file. Then it goes back and forward again, with new files each time.

| From | To | Forward | Back | Files away for |
|---|---|---|---|---|
| DMS of 2026-12-26, before the load tests | this version | yes | yes | 50 seconds |
| OpenCloud 9.1.1 | 9.1.2 | yes | yes | 3 seconds |
| OpenCloud 9.1.2 | 9.3.0 (rolling) | yes, also `make contract` | yes | 3 seconds |

CI repeats the first two rows every week and before every version.
