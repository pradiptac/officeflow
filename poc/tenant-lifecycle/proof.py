#!/usr/bin/env python3
"""M0 proof: create, back up, destroy and restore one tenant without touching another.

Usage:  ./proof.py [work-dir]      (needs Docker, boto3, root to set directory ownership)

Starts throwaway PostgreSQL, Keycloak and an S3 server, then manages three tenants with
tenantctl.py. All fixed credentials below exist only inside this proof.
PASS/FAIL compare with what the DMS needs. INFO is measured. Exit code is the number of FAILs.
"""
import atexit, base64, hashlib, html, json, os, re, secrets, shutil, signal, subprocess, sys, tempfile, threading, time
import concurrent.futures as cf
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

from botocore.exceptions import ClientError

import tenantctl
from tenantctl import Error, Platform, Tenant, http, run

WORK = Path(sys.argv[1] if len(sys.argv) > 1 else tempfile.mkdtemp(prefix="dms-tenants-"))
NET, KC, T0, fails = f"dms-poc-{os.getpid()}", "http://127.0.0.1:8080", time.time(), 0
SHARED = [f"{NET}-{n}" for n in ("db", "keycloak", "s3")]
DB = ["-e", "KC_DB=postgres", "-e", f"KC_DB_URL=jdbc:postgresql://{SHARED[0]}/keycloak", "-e", "KC_DB_USERNAME=keycloak",
      "-e", "KC_DB_PASSWORD=poc-db"]


def report(verdict, name, detail=""):
    global fails
    fails += verdict == "FAIL"
    print(f"{verdict:4}  {name}" + (f"  [{detail}]" if detail != "" else ""), flush=True)


def check(ok, name, detail=""):
    report("PASS" if ok else "FAIL", name, detail)


def section(name):
    print(f"\n## {name}  (t+{time.time() - T0:.0f}s)", flush=True)


def refused(name, f):
    try:
        f()
        check(False, name, "it was allowed")
    except (Error, ClientError) as e:
        check(True, name, str(e)[:110])


signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))


@atexit.register
def cleanup():
    for name in run("docker", "ps", "-aq", "--filter", f"network={NET}").split():
        run("docker", "rm", "-f", "-v", name, ok=(0, 1))
    run("docker", "network", "rm", NET, ok=(0, 1))


def until(f, seconds=60, what="condition"):
    end = time.time() + seconds
    while not f():
        if time.time() > end:
            raise SystemExit(f"timeout: {what}")
        time.sleep(0.3)


def path(t, name):
    return f"/dav/spaces/{urllib.parse.quote(t.state['space'])}/{name}"


def upload(t, token, name, data):
    """Upload and read back, as ADR-007 requires. Returns the SHA-256, or None if it was not confirmed."""
    if t.call("PUT", path(t, name), data, token=token)[0] not in (201, 204):
        return None
    end = time.time() + 30
    while time.time() < end:
        s, b = t.call("GET", path(t, name), token=token)
        if s == 200:
            return hashlib.sha256(b).hexdigest() if b == data else None
        time.sleep(0.05)


def fill(t, prefix, count):
    token = t.token()
    with cf.ThreadPoolExecutor(8) as ex:
        jobs = {f"{prefix}-{i}.txt": ex.submit(upload, t, token, f"{prefix}-{i}.txt", f"{t.name} {i} ".encode() + os.urandom(2000))
                for i in range(count)}
    return {n: j.result() for n, j in jobs.items()}


def file_ids(t):
    b = t.call("PROPFIND", path(t, ""), None, {"Depth": "1"})[1].decode()
    return {urllib.parse.unquote(h.rsplit("/", 1)[1]): i for h, i in
            re.findall(r"<d:href>([^<]+[^/<])</d:href>.*?<oc:id>([^<]+)</oc:id>", b, re.S)}


def damaged(t, files):
    """Files whose content no longer has the recorded checksum, with the reason."""
    token = t.token()

    def look(name):
        s, b = t.call("GET", path(t, name), token=token)
        if s != 200:
            return f"{name}: status {s}"
        return None if hashlib.sha256(b).hexdigest() == files[name] else f"{name}: content differs, {len(b)} bytes, recorded {files[name]}"
    with cf.ThreadPoolExecutor(8) as ex:
        return [r for r in ex.map(look, files) if r]


def trash(t):
    b = t.call("PROPFIND", f"/dav/spaces/trash-bin/{urllib.parse.quote(t.state['space'])}", None, {"Depth": "1"})[1]
    return b.count(b"<d:response>") - 1


def memory(t):
    """Memory of the OpenCloud process in MiB, without files mapped from disk. Includes garbage not yet collected."""
    pid = run("docker", "inspect", "-f", "{{.State.Pid}}", t.container)
    return int(re.search(r"RssAnon:\s+(\d+)", Path(f"/proc/{pid}/status").read_text()).group(1)) >> 10


def human_login(t, client_secret, username, password):
    """Authorization code flow with PKCE; returns the subject or None."""
    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, *a):
            return None
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect)

    def go(url, data=None, cookie=""):
        req = urllib.request.Request(url.replace("http://keycloak:8080", KC),
                                     data=urllib.parse.urlencode(data).encode() if data else None, headers={"Cookie": cookie})
        try:
            r = opener.open(req, timeout=20)
        except urllib.error.HTTPError as e:
            r = e
        return r.read().decode(), r.headers
    verifier = secrets.token_urlsafe(48)
    oidc, redirect = f"{KC}/realms/{t.realm}/protocol/openid-connect", "http://localhost:3000/callback"
    b, h = go(f"{oidc}/auth?" + urllib.parse.urlencode({
        "client_id": "dms-web", "redirect_uri": redirect, "response_type": "code", "scope": "openid", "code_challenge_method": "S256",
        "code_challenge": base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()}))
    action = html.unescape(re.search(r'action="([^"]+)"', b).group(1))
    _, h = go(action, {"username": username, "password": password}, "; ".join(c.split(";")[0] for c in h.get_all("Set-Cookie")))
    code = urllib.parse.parse_qs(urllib.parse.urlparse(h.get("Location") or "").query).get("code")
    if not code:
        return None
    b, _ = go(f"{oidc}/token", {"grant_type": "authorization_code", "code": code[0], "redirect_uri": redirect,
                                "code_verifier": verifier, "client_id": "dms-web", "client_secret": client_secret})
    p = json.loads(b)["access_token"].split(".")[1]
    return json.loads(base64.urlsafe_b64decode(p + "=" * (-len(p) % 4)))["sub"]


def consistency(t):
    r = subprocess.run(["docker", "run", "--rm", "--network", NET, "--env-file", str(t.dir / "env"),
                        "-v", f"{t.dir}/config:/etc/opencloud", "-v", f"{t.dir}/data:/var/lib/opencloud", tenantctl.OPENCLOUD,
                        "backup", "consistency", "-p", "/var/lib/opencloud/storage/users", "-b", "decomposeds3", "--fail"],
                       capture_output=True, text=True)
    kinds = re.findall(r"\[([a-z ]+)\]", r.stdout + r.stderr)
    return r.returncode, ", ".join(f"{k}: {kinds.count(k)}" for k in sorted(set(kinds))) or "no inconsistency"


# shared infrastructure
run("docker", "network", "create", NET)
(WORK / "s3").mkdir(parents=True, exist_ok=True)
(WORK / "iam").mkdir(exist_ok=True)
run("docker", "run", "-d", "--name", SHARED[0], "--network", NET, "-e", "POSTGRES_USER=keycloak", "-e", "POSTGRES_PASSWORD=poc-db",
    "postgres:17-alpine")
run("docker", "run", "-d", "--name", SHARED[2], "--network", NET, "--network-alias", "s3", "-p", "127.0.0.1:7070:7070",
    "-v", f"{WORK}/s3:/data", "-v", f"{WORK}/iam:/iam", "-e", "ROOT_ACCESS_KEY=poc-root", "-e", "ROOT_SECRET_KEY=poc-root-secret",
    "versity/versitygw:v1.12.0", "--port", ":7070", "--iam-dir", "/iam", "posix", "/data")
until(lambda: "accepting" in run("docker", "exec", SHARED[0], "pg_isready", "-h", "127.0.0.1", "-U", "keycloak", ok=(0, 1, 2)), what="PostgreSQL")
run("docker", "run", "-d", "--name", SHARED[1], "--network", NET, "--network-alias", "keycloak", "-p", "127.0.0.1:8080:8080", *DB,
    "-e", "KC_HOSTNAME=http://keycloak:8080", "-e", "KC_BOOTSTRAP_ADMIN_USERNAME=admin", "-e", "KC_BOOTSTRAP_ADMIN_PASSWORD=poc-admin",
    tenantctl.KEYCLOAK, "start-dev")
until(lambda: http("GET", f"{KC}/realms/master")[0] == 200, 90, "Keycloak")
P = Platform(WORK / "tenants", NET, KC, "poc-admin", "http://127.0.0.1:7070", SHARED[2], ("poc-root", "poc-root-secret"), DB)
print(f"# {tenantctl.OPENCLOUD.split('@')[0]}, work dir {WORK}")

section("create")
a, b, full = (Tenant(P, n) for n in ("tenant-a", "tenant-b", "tenant-full"))
t = time.time()
with cf.ThreadPoolExecutor(3) as ex:
    for f in [ex.submit(a.create, 9201), ex.submit(b.create, 9202), ex.submit(full.create, 9203, "web,idp")]:
        f.result()
check(True, "three tenants created by script at the same time", f"{time.time() - t:.0f}s")
before = json.dumps(a.state)
Tenant(P, "tenant-a").create(9201)
check(json.dumps(Tenant(P, "tenant-a").state) == before, "running create again changes nothing")
refused("tenant A's S3 key cannot list tenant B's bucket", lambda: a.s3().list_objects_v2(Bucket=b.bucket))
check(b.call("GET", "/graph/v1.0/me", token=a.token())[0] == 401, "tenant B's instance refuses tenant A's service token")
web_secret, password = secrets.token_urlsafe(16), secrets.token_urlsafe(12)
P.kc("POST", f"/{a.realm}/clients", {"clientId": "dms-web", "secret": web_secret, "publicClient": False, "redirectUris": ["http://localhost:3000/callback"],
                                   "attributes": {"pkce.code.challenge.method": "S256"}})
P.kc("POST", f"/{a.realm}/users", {"username": "maria", "enabled": True, "email": "maria@example.org", "emailVerified": True, "firstName": "Maria",
                                 "lastName": "Test", "credentials": [{"type": "password", "value": password, "temporary": False}]})
subject = human_login(a, web_secret, "maria", password)
check(bool(subject), "a person can log in to tenant A's realm")

section("load and memory")
t = time.time()
with cf.ThreadPoolExecutor(2) as ex:
    fa, fb = ex.submit(fill, a, "doc", 500), ex.submit(fill, b, "doc", 60)
    files_a, files_b = fa.result(), fb.result()
check(None not in {*files_a.values(), *files_b.values()}, "560 uploads confirmed by read-back, 16 at a time", f"{time.time() - t:.1f}s")
big = os.urandom(40 << 20)
files_a["big.bin"] = upload(a, a.token(), "big.bin", big)
check(files_a["big.bin"] is not None, "40 MB upload confirmed by read-back")
upload(a, a.token(), "trashed.txt", b"in trash")
a.call("DELETE", path(a, "trashed.txt"))
ids_a, ids_b = file_ids(a), file_ids(b)
check(len(ids_a) == len(files_a) and len(ids_b) == 60, "all files are listed", f"{len(ids_a)}, {len(ids_b)}")

section("backup")
confirmed, times, stop = {}, {}, threading.Event()


def writer(n):
    token, i = a.token(), 0
    while not stop.is_set():
        name = f"during-{n}-{i}.txt"
        confirmed[name] = upload(a, token, name, os.urandom(3000))
        times[name] = time.time()
        i += 1


writers = [threading.Thread(target=writer, args=(n,), daemon=True) for n in range(8)]
for w in writers:
    w.start()
time.sleep(2)  # uploads are in flight when the copy starts
start = time.time()
with cf.ThreadPoolExecutor(2) as ex:
    hot, cold = ex.submit(a.backup, WORK / "backup/a"), ex.submit(b.backup, WORK / "backup/b", True)
    time.sleep(6)  # the instance copy is done by then, the rest is the realm export
    stop.set()
    hot, cold = hot.result(), cold.result()
for w in writers:
    w.join()
check(None not in confirmed.values(), "tenant A keeps accepting uploads during its backup", f"{len(confirmed)} files")
report("INFO", "backup of the running tenant A", f"{hot['seconds']:.0f}s, {hot['objects']} objects, no downtime")
report("INFO", "backup of the stopped tenant B", f"{cold['seconds']:.0f}s, {cold['objects']} objects, down {cold['downtime']:.0f}s")

report("INFO", "memory, reduced services: A with load / B restarted, 60 files", f"{memory(a)} / {memory(b)} MiB")
report("INFO", "memory, all services except web and idp, no files", f"{memory(full)} MiB")

section("guards")
refused("delete without the exact tenant name", lambda: a.delete("tenant-b"))
refused("restore over an existing tenant", lambda: Tenant.restore(P, "tenant-b", WORK / "backup/b"))
refused("restore into another tenant's name", lambda: Tenant.restore(P, "tenant-c", WORK / "backup/b"))
shutil.copytree(WORK / "backup/b", WORK / "backup/damaged")
victim = next(p for p in (WORK / "backup/damaged/objects").rglob("*") if p.is_file())
victim.write_bytes(victim.read_bytes()[:-1] + b"?")
refused("restore from a damaged backup", lambda: Tenant.restore(P, "tenant-b", WORK / "backup/damaged"))
bad = damaged(b, files_b)
check(not bad, "tenant B is unchanged after the refused actions", "; ".join(bad[:3]))

section("delete")
t = time.time()
a.delete("tenant-a")
full.delete("tenant-full")
check(not a.leftovers() and not full.leftovers(), "container, directory, bucket, S3 user and realm are gone", f"{time.time() - t:.0f}s")
found = subprocess.run(["grep", "-rlaE", "^tenant-a [0-9]+ ", WORK / "s3", WORK / "tenants", WORK / "iam"], capture_output=True, text=True).stdout.split()
control = subprocess.run(["grep", "-rlaE", "^tenant-b [0-9]+ ", WORK / "s3"], capture_output=True, text=True).stdout.split()
check(not found and len(control) == 60, "no file content of tenant A is left on disk", f"A {len(found)}, B (control) {len(control)}")
bad = damaged(b, files_b)
check(not bad, "tenant B still has all its files", "; ".join(bad[:3]))

section("restore")
b.delete("tenant-b")
t = time.time()
with cf.ThreadPoolExecutor(2) as ex:
    a, b = ex.map(lambda n: Tenant.restore(P, n, WORK / "backup" / n[-1]), ["tenant-a", "tenant-b"])
report("INFO", "both tenants restored", f"{time.time() - t:.0f}s")
early = {n: h for n, h in confirmed.items() if times[n] < start}
bad = damaged(a, {**files_a, **early})
check(not bad, "tenant A: every file confirmed before the backup has the same content",
      "; ".join(bad[:3]) or f"{len(files_a) + len(early)} files")
bad = damaged(b, files_b)
check(not bad, "tenant B: same", "; ".join(bad[:3]) or "60 files")
new = file_ids(a)
check(all(new.get(n) == i for n, i in ids_a.items()) and file_ids(b) == ids_b, "file IDs are unchanged, so DMS references stay valid")
late = {n: confirmed[n] for n in confirmed if n not in early and n in new}
bad = damaged(a, late)
report("INFO", "uploads that overlapped the backup: total / in the backup / not readable after restore",
       f"{len(confirmed) - len(early)} / {len(late)} / {len(bad)}" + (f": {bad[0]}" if bad else ""))
check(trash(a) == 1, "trash is restored", trash(a))
check(human_login(a, web_secret, "maria", password) == subject, "the person logs in with the same password and subject")
check(upload(a, a.token(), "after.txt", b"after restore") is not None, "the restored tenant accepts new files")
for x in (a, b):
    code, line = consistency(x)
    report("INFO", f"`opencloud backup consistency` on {x.name}", f"exit {code}: {line}")
print(f"\n# {fails} FAIL, {time.time() - T0:.0f}s")
sys.exit(fails)
