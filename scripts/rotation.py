#!/usr/bin/env python3
"""Changes all passwords, keys and certificates of the running development stack, and looks whether everything
still works and the old ones do not.

Usage: make rotation      (needs a running stack: make dev). It takes about five minutes.
Exit code is the number of failed checks.
"""
import json, subprocess, sys, time, uuid

import stack
from stack import HOST, PASSWORD, ROOT, Browser, check, check_logs, compose, enter, s3_check, sql, wait

TENANT, EMAIL, MARK = "rotation", "admin@rotation.example", uuid.uuid4().hex[:8]
settings = lambda: dict(line.split("=", 1) for line in (ROOT / ".env").read_text().splitlines() if "=" in line)


def run(*args, ok=True, **kw):
    r = subprocess.run(args, cwd=ROOT, capture_output=True, text=True, **kw)
    if ok and r.returncode:
        raise RuntimeError(f"{args}: {r.stdout[-1500:]} {r.stderr[-1500:]}")
    return r


def secrets(*args, ok=True):
    begun = time.time()
    r = run("scripts/secrets.sh", *args, ok=ok)
    print(f"      secrets.sh {' '.join(args)}: {time.time() - begun:.0f} seconds", flush=True)
    return r


def store(who, name):
    """Uploads a file and waits until it is stored. This needs every program."""
    text = f"{name} {MARK}".encode()
    code, u = who.api(TENANT, "POST", "/uploads", {"name": f"{name}.txt", "size": len(text)}, {"Idempotency-Key": str(uuid.uuid4())})
    who.api(TENANT, "POST", "/documents", {"upload_id": u.get("id")})
    who.open(f"http://{TENANT}.{HOST}/api/v1/uploads/{u.get('id')}/content", text, {"Content-Type": "application/octet-stream"}, "PUT")
    end = time.time() + 60
    while time.time() < end:
        u = who.api(TENANT, "GET", f"/uploads/{u.get('id')}")[1]
        if u.get("state") == "stored":
            docs[u["document_id"]] = text
            return True
        time.sleep(0.5)
    return False


def readable(who):
    for document, text in docs.items():
        who.open(f"http://{TENANT}.{HOST}/api/v1/documents/{document}/content")
        if who.raw != text:
            return False
    return True


def works(who, name):
    check(who.me(TENANT)[0] == 200, "who was signed in still is", who.code)
    check(store(who, name) and readable(who), "files are stored and read, new and old ones")
    check(wait("ok", 60) == "ok", "all programs reach each other")
    good, said = check_logs()
    check(good, "the logs fit to their seals", said)


def in_container(service, *command, env={}):
    r = run("docker", "compose", "exec", "-T", *(x for k in env for x in ("-e", k)), service, *command, ok=False, env={**__import__("os").environ, **env})
    return (r.stdout + r.stderr).strip()


def accepted(old):
    """Which of these passwords still open something."""
    roles = {"DMS_OWNER_PASSWORD": "dms_owner", "DMS_APP_PASSWORD": "dms_app", "DMS_WORKER_PASSWORD": "dms_worker", "DMS_PLATFORM_PASSWORD": "dms_platform", "DMS_BACKUP_PASSWORD": "dms_backup", "KEYCLOAK_DB_PASSWORD": "keycloak", "POSTGRES_PASSWORD": "postgres"}
    out = [n for n, role in roles.items() if in_container("postgres", "psql", "-Atc", "SELECT 'in'", f"host=postgres user={role} dbname={'keycloak' if role == 'keycloak' else 'dms'} sslmode=require", env={"PGPASSWORD": old[n]}) == "in"]
    if in_container("valkey", "valkey-cli", "ping", env={"REDISCLI_AUTH": old["VALKEY_PASSWORD"]}).endswith("PONG"):
        out.append("VALKEY_PASSWORD")
    for name, user in (("SOLR_SEARCH_PASSWORD", "dms_search"), ("SOLR_INDEX_PASSWORD", "dms_index")):
        if '"responseHeader"' in in_container("solr", "wget", "-qO-", "--auth-no-challenge", "--user", user, "--password", old[name], "http://127.0.0.1:8983/solr/documents/select?q=*:*&rows=0&fq=tenant:x"):
            out.append(name)
    if "ROLE" in in_container("s3", "sh", "-c", 'ADMIN_ACCESS_KEY=root ADMIN_SECRET_KEY="$OLD" ADMIN_ENDPOINT_URL=https://localhost:7070 versitygw admin list-users', env={"OLD": old["S3_ROOT_SECRET_KEY"]}).upper():
        out.append("S3_ROOT_SECRET_KEY")
    manage = Browser()
    manage.at = "http://127.0.0.1:8081"
    token = "http://localhost:8081/realms/master/protocol/openid-connect/token"
    if manage.open(token, {"grant_type": "client_credentials", "client_id": "tenantctl", "client_secret": old["KEYCLOAK_TENANTCTL_SECRET"]}).code == 200:
        out.append("KEYCLOAK_TENANTCTL_SECRET")
    if manage.open(token, {"grant_type": "password", "client_id": "admin-cli", "username": "admin", "password": old["KEYCLOAK_ADMIN_PASSWORD"]}).code == 200:
        out.append("KEYCLOAK_ADMIN_PASSWORD")
    return out


NAMES = 13  # passwords that accepted() tries


def s3_keys():
    return {"tenant-" + t: (ROOT / ".tenants" / f"{t}.env").read_text().strip().partition("=")[2] for t in (TENANT, "dev")}


def confirm(who):
    """Lets the API ask Keycloak about all logins now, not only every five minutes."""
    sql("UPDATE sessions SET next_check_at = now()")
    return who.me(TENANT)[0]


docs = {}
print("## Before")
run("scripts/files.sh", "add", TENANT, "Rotation", EMAIL)
anna, away = enter(TENANT, EMAIL), Browser().login(TENANT, EMAIL, PASSWORD)
works(anna, "before")
before, files = settings(), s3_keys()
check(len(accepted(before)) == NAMES, "the passwords in .env are the right ones", accepted(before))

print("\n## Passwords")
secrets("passwords")
now = settings()
same = [n for n in before if now.get(n) == before[n] and ("PASSWORD" in n or n in ("KEYCLOAK_TENANTCTL_SECRET", "S3_ROOT_SECRET_KEY", "STAGING_SECRET_KEY", "DMS_METRICS_TOKEN")) and n != "TEST_PASSWORD" and not n.startswith("DMS_BACKUP_")]
check(not same and now["DMS_BACKUP_PASSWORD"] != before["DMS_BACKUP_PASSWORD"] and now["DMS_SECRET"] == before["DMS_SECRET"], "every password is another one", same)
check(accepted(before) == [], "the old ones do not open anything", accepted(before))
check(len(accepted(now)) == NAMES, "the new ones do", accepted(now))
check(s3_check(files) == {"own": 403, "other": 403, "write": 403} and s3_check(s3_keys()) == {"own": 200, "other": 403, "write": 403}, "the same for the files of the organizations", [s3_check(files), s3_check(s3_keys())])
works(anna, "after the passwords")

print("\n## Keys")
old = settings()
secrets("keys")
now = settings()
check(all(now[n] != old[n] for n in ("DMS_SECRET", "DMS_FILES_SECRET", "DMS_DESTRUCTION_SECRET", "DMS_PLATFORM_SECRET", "DMS_AUDIT_SECRET")) and now["DMS_SECRET_PREVIOUS"] == old["DMS_SECRET"], "every key is another one")
check(confirm(anna) == 200, "Keycloak and the DMS know who is signed in with the old key")
works(anna, "after the keys")
check(secrets("keys", ok=False).returncode != 0 and secrets("finish", ok=False).returncode != 0 and settings() == now, "nobody can lose the old keys too early")
secrets("finish", "now")
check(not any(n.endswith("_PREVIOUS") for n in settings()), "at the end the old keys are gone")
check(confirm(anna) == 200, "who has worked meanwhile stays signed in")
check(confirm(away) == 401, "somebody with a login from before the change does not", away.code)
works(anna, "without the old keys")

print("\n## Certificates")
serial = lambda: in_container("s3", "sh", "-c", "sha256sum < /certificates/tls.pem")
first = serial()
secrets("certificates")
check(first != serial(), "there are new certificates")
works(anna, "after the certificates")
listed = secrets("list").stdout
check(all(w in listed for w in ("passwords", "keys", "finish", "certificates")) and sql("SELECT count(*) FROM platform_logs WHERE action = 'secrets.changed'") != "0", "the log says what was changed", listed)

print(f"\n{stack.failed} failed")
sys.exit(min(stack.failed, 100))
