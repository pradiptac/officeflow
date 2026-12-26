#!/usr/bin/env python3
"""Proves that a backup can be restored: makes some documents, makes backups, deletes the whole
development stack with its passwords, restores everything and looks whether it is right again.

Usage: make drill      (needs a running stack: make dev)
Exit code is the number of failed checks.
"""
import json, subprocess, sys, tempfile, time, uuid
from pathlib import Path

import stack
from stack import HOST, PASSWORD, ROOT, Browser, check, check_logs, compose, enter, sql, wait

if sys.argv[1:] != ["--yes"] and input('This deletes all development data and restores it. Type "delete" to continue: ') != "delete":
    sys.exit(1)
TENANT, EMAIL, MARK = "drill", "admin@drill.example", uuid.uuid4().hex[:8]


def run(*args, ok=True, **kw):
    r = subprocess.run(args, cwd=ROOT, capture_output=True, text=True, **kw)
    if ok and r.returncode:
        raise RuntimeError(f"{args}: {r.stdout[-1500:]} {r.stderr[-1500:]}")
    return r


backup = lambda *args, **kw: run("scripts/backup.sh", *args, **kw)
api = lambda *args: who.api(TENANT, *args)


def until(what, seconds=90):
    end = time.time() + seconds
    while not (got := what()) and time.time() < end:
        time.sleep(0.5)
    return got


def upload(content, name):
    code, u = api("POST", "/uploads", {"name": f"{MARK} {name}", "size": len(content)}, {"Idempotency-Key": str(uuid.uuid4())})
    assert code == 201, u
    api("POST", "/documents", {"upload_id": u["id"]})
    who.open(f"http://{TENANT}.{HOST}/api/v1/uploads/{u['id']}/content", content, {"Content-Type": "application/octet-stream"}, "PUT")
    check(who.code == 202, f"{name} is accepted", who.code)
    return u["id"]


def stored(upload):
    u = api("GET", f"/uploads/{upload}")[1]
    return u if u.get("state") == "stored" else None


def content(u):
    who.open(f"http://{TENANT}.{HOST}/api/v1/documents/{u['document_id']}/content")
    return who.raw if who.code == 200 else who.code


found = lambda word: [r["document"]["id"] for r in api("GET", f"/search?q={word}")[1].get("results", [])]

settings = lambda: [line for line in (ROOT / ".env").read_text().splitlines(True) if line.startswith("DMS_BACKUP_") and not line.startswith("DMS_BACKUP_PASSWORD=")]
if settings():
    sys.exit("Backups are set up here already. The drill needs keys of its own, so remove the lines DMS_BACKUP_... from .env first, except DMS_BACKUP_PASSWORD.")

print("## Before the disaster")
run("scripts/files.sh", "add", TENANT, "Drill", EMAIL)
who = enter(TENANT, EMAIL)
texts = {"stays.txt": f"This document stays walrus{MARK}".encode(), "goes.txt": f"This document goes penguin{MARK}".encode(), "large.bin": bytes(range(256)) * 40000}
docs = {name: until(lambda u=u: stored(u)) for name, u in {n: upload(t, n) for n, t in texts.items()}.items()}
check(all(docs.values()), "the documents are stored", docs)
check(until(lambda: found(f"walrus{MARK}")), "and can be found")
FILES = f"dms-files-{TENANT}-opencloud-1"
run("docker", "stop", FILES)
waiting = upload(f"It waited during the backup {MARK}".encode(), "waits.txt")
until(lambda: api("GET", f"/uploads/{waiting}")[1]["state"] == "waiting", 5)

print("\n## Backup")
with tempfile.TemporaryDirectory() as away:  # a place outside of the server
    recovery = str(Path(away) / "recovery.env")
    values = dict(line.split("=", 1) for line in (ROOT / ".env").read_text().splitlines() if "=" in line)
    backup("store")
    r = backup("run", ok=False)
    check(r.returncode and "DMS_BACKUP_DAYS is required" in r.stderr, "without a decision how long backups are kept there is none", r.stderr)
    with (ROOT / ".env").open("a") as f:
        f.write("DMS_BACKUP_DAYS=90\n")
    backup("keys", recovery)
    check("AGE-SECRET-KEY" in Path(recovery).read_text() and "AGE-SECRET-KEY" not in (ROOT / ".env").read_text(), "the key that can read backups is not on the server")
    check(Path(recovery).stat().st_mode & 0o077 == 0, "nobody else can read the file with the keys")
    begun = time.time()
    first = json.loads(backup("run").stdout.splitlines()[-1])
    print(f"      {first['files']} files, {first['bytes']} bytes, {time.time() - begun:.0f} seconds")
    # Other tests may have left more organizations, and files that they have damaged on purpose.
    check(str(first["tenants"]) == sql("SELECT count(*) FROM file_platforms") and first["new_files"] == first["files"] >= 4, "the first backup has everything", first)
    findings = lambda: set(sql("SELECT id FROM storage_findings").split())
    known = findings()
    session = json.loads(json.dumps(who.cookies))

    run("docker", "start", FILES)
    check(until(lambda: stored(waiting)), "the upload that waited is stored after the backup")
    goes = docs["goes.txt"]["document_id"]
    person = sql(f"SELECT id FROM users WHERE email = '{EMAIL}'")
    request, other = uuid.uuid4(), uuid.uuid4()
    # Two people and a period are needed for this; make smoke tests that way. Here only the result counts.
    sql(f"""INSERT INTO users (tenant_id, id, email, display_name) SELECT tenant_id, '{other}', 'second@drill.example', 'Second Person' FROM users WHERE id = '{person}';
        INSERT INTO destruction_requests (id, tenant_id, reason, requested_by, state, approved_by, approved_at, due_at) SELECT '{request}', tenant_id, 'Drill', id, 'approved', '{other}', now(), now() FROM users WHERE id = '{person}';
        UPDATE documents SET deleted_at = now() - interval '40 days', deleted_by = '{person}' WHERE id = '{goes}';
        INSERT INTO destruction_items (tenant_id, request_id, document_id, number, title, added_at) SELECT tenant_id, '{request}', id, number, title, now() FROM documents WHERE id = '{goes}'""")
    check(until(lambda: sql(f"SELECT count(*) FROM files WHERE id = '{docs['goes.txt']['file_id']}'") == "0"), "a document is destroyed after the backup")
    backup("note")
    second = json.loads(backup("run").stdout.splitlines()[-1])
    check(0 < second["new_files"] < first["files"], "the second backup stores only what is new", second)
    r = backup("check", "all")
    check("Backups: 2" in r.stdout and "damaged: 0" in r.stdout, "all backups are complete", r.stdout)
    check(backup("restore", recovery, ok=False).returncode == 1, "nothing is restored over a running system")
    stored_there = run("docker", "run", "--rm", "--entrypoint", "sh", "-v", "dms-backup_store:/data:ro", "dms-backup:dev", "-c",
                       f"grep -rlE 'walrus{MARK}|Drill|{values['DMS_SECRET']}|{EMAIL}' /data; true", ).stdout
    check(stored_there == "", "nothing in the store can be read", stored_there)

    print("\n## Disaster")
    run("make", "reset", input="delete\n")
    (ROOT / ".env").unlink()
    left = run("docker", "volume", "ls", "-q").stdout.split()
    check(not [v for v in left if v.startswith(("dms_", "dms-files-"))] and not (ROOT / ".tenants").exists(), "everything is gone", left)

    print("\n## Restore")
    begun = time.time()
    r = backup("restore", recovery, first["id"])
    print(f"      {time.time() - begun:.0f} seconds until everything runs again")
    check("Documents destroyed again: 1 of " in r.stdout, "what was destroyed after the backup is destroyed again", r.stdout[-1500:])
    check((ROOT / ".env").read_text().split("DMS_BACKUP_RECIPIENT")[0].count(values["DMS_SECRET"]) == 1, "the passwords are the same as before")
    check(wait("ok") == "ok", "the API reports ok")
    who.cookies = session
    check(who.me(TENANT)[0] == 401, "sessions from before are worthless")
    who = Browser().login(TENANT, EMAIL, PASSWORD)
    check(who.me(TENANT)[0] == 200, "the password works as before", who.url)
    for name in ("stays.txt", "large.bin"):
        got = content(docs[name])
        check(got == texts[name], f"{name} is the same", got if isinstance(got, int) else len(got))
    check(content(docs["goes.txt"]) == 404 and until(lambda: sql(f"SELECT count(*) FROM files WHERE id = '{docs['goes.txt']['file_id']}'") == "0"), "the destroyed document is gone, and so is its file")
    check(sql(f"SELECT q.reason || a.display_name FROM destruction_requests q JOIN users a ON a.id = q.approved_by WHERE q.id = '{request}'") == "DrillSecond Person", "its certificate is complete, with a person who joined after the backup")
    check(until(lambda: stored(waiting)) and content(stored(waiting)) == f"It waited during the backup {MARK}".encode(), "the upload that waited during the backup is stored")
    check(until(lambda: found(f"walrus{MARK}")) and not found(f"penguin{MARK}"), "the search works, and does not find what is destroyed")
    unchecked = lambda: sql(f"""SELECT t.slug FROM file_platforms p JOIN tenants t ON t.id = p.tenant_id WHERE NOT EXISTS (
        SELECT FROM storage_checks c WHERE c.tenant_id = p.tenant_id AND c.error = '' AND (c.compared > 0 OR t.slug <> '{TENANT}') AND c.started_at > to_timestamp({begun}))""")
    check(until(lambda: unchecked() == ""), "all files of all organizations are compared", unchecked())
    check(findings() <= known, "and they are where the database says", sql("SELECT * FROM storage_findings"))
    ok, said = check_logs()
    check(ok and "A new chain begins" in said, "the logs fit to their seals", said)
    new = until(lambda u=upload(b"after the disaster", "new.txt"): stored(u))
    check(new and content(new) == b"after the disaster", "new documents can be added")
    third = json.loads(backup("run").stdout.splitlines()[-1])
    check(0 < third["new_files"] < first["files"], "backups go on where they were", third)
    check("damaged: 0" in backup("check").stdout, "and are complete")
    check(sql("SELECT count(*) FROM audit_copies WHERE NOT differs") == "1", "copies of the new seals are stored, next to those from before")
    r = run("docker", "ps", "-aq", "--filter", "label=com.docker.compose.project=dms-backup", "--filter", "name=run")
    check(r.stdout == "", "no program with keys is left", r.stdout)

logs = compose("logs", "--no-log-prefix") + backup("list").stdout
check(not [k for k in ("DMS_SECRET", "S3_ROOT_SECRET_KEY", "DMS_BACKUP_PASSWORD") if values[k] in logs], "no password appears in the logs")

# The keys of this drill are gone, so its backups are worth nothing.
mine = settings()
(ROOT / ".env").write_text("".join(line for line in (ROOT / ".env").read_text().splitlines(True) if line not in mine))
run("docker", "compose", "-f", "deployments/backup/compose.yaml", "--profile", "store", "down", "--volumes")
print(f"\n{stack.failed} failed")
sys.exit(min(stack.failed, 100))
