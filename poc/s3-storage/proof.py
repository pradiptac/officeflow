#!/usr/bin/env python3
"""M0 proof: OpenCloud `decomposeds3` driver against an S3-compatible server.

Usage:  OPENCLOUD_SRC=/path/to/built/opencloud VERSITYGW=/path/to/versitygw ./proof.py [work-dir]
        DRIVER=posix|decomposed runs only the destruction checks on a local driver.

Starts a throwaway S3 server (versitygw) and one OpenCloud instance on localhost,
without the OpenCloud web UI, and drives them through the public WebDAV and Graph
APIs, including S3 outages. The credentials below exist only inside this proof.

PASS/FAIL compare with what the DMS needs. INFO is recorded behaviour.
Exit code is the number of FAILs.
"""
import atexit, base64, hashlib, json, os, re, signal, socket, ssl, subprocess, sys, tempfile, time
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

BIN = os.path.join(os.environ["OPENCLOUD_SRC"], "opencloud/bin/opencloud")
GW = os.environ.get("VERSITYGW", "versitygw")
WORK = Path(sys.argv[1] if len(sys.argv) > 1 else tempfile.mkdtemp(prefix="oc-s3-"))
DRIVER = os.environ.get("DRIVER", "decomposeds3")
BASE, BUCKET = "https://localhost:9200", "tenant-one"
S3DATA = WORK / "s3"
CTX = ssl._create_unverified_context()  # local proof, self-signed certificate
AUTH = "Basic " + base64.b64encode(b"admin:poc-admin").decode()
ENV = dict(os.environ, OC_BASE_DATA_PATH=str(WORK / "data"), OC_CONFIG_DIR=str(WORK / "config"),
           OC_URL=BASE, OC_INSECURE="true", OC_LOG_LEVEL="error", PROXY_ENABLE_BASIC_AUTH="true",
           IDM_ADMIN_PASSWORD="poc-admin", OC_EXCLUDE_RUN_SERVICES="web,idp",
           STORAGE_USERS_DRIVER=DRIVER,
           STORAGE_USERS_DECOMPOSEDS3_ENDPOINT="http://127.0.0.1:7070",
           STORAGE_USERS_DECOMPOSEDS3_REGION="us-east-1", STORAGE_USERS_DECOMPOSEDS3_BUCKET=BUCKET,
           STORAGE_USERS_DECOMPOSEDS3_ACCESS_KEY="poc-access", STORAGE_USERS_DECOMPOSEDS3_SECRET_KEY="poc-secret")
procs, fails = {}, 0


def start(name, cmd, env=None):
    log = open(WORK / f"{name}.log", "ab")
    procs[name] = subprocess.Popen(cmd, stdout=log, stderr=log, env=env, start_new_session=True)


def stop(name, sig=signal.SIGTERM):
    p = procs.pop(name, None)
    if p and p.poll() is None:
        p.send_signal(sig)
        try:
            p.wait(5)
        except subprocess.TimeoutExpired:
            p.kill()
            p.wait()


atexit.register(lambda: [stop(n) for n in list(procs)])


def s3_up():
    start("s3", [GW, "--access", "poc-access", "--secret", "poc-secret", "--port", "127.0.0.1:7070",
                 "--region", "us-east-1", "posix", str(S3DATA)])
    for _ in range(50):
        with socket.socket() as s:
            if s.connect_ex(("127.0.0.1", 7070)) == 0:
                return
        time.sleep(0.1)
    sys.exit("S3 server did not start")


def call(method, path, body=None, headers=None, timeout=20):
    h = {"Authorization": AUTH, **(headers or {})}
    try:
        req = urllib.request.Request(BASE + path, data=body, method=method, headers=h)
        with urllib.request.urlopen(req, context=CTX, timeout=timeout) as r:
            return r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        return e.code, e.read(), e.headers
    except (OSError, ValueError) as e:  # refused, reset, timed out, or truncated body
        return 0, repr(e).encode(), {}


def oc_up():
    start("opencloud", [BIN, "server"], ENV)
    for _ in range(80):
        s, b, _ = call("GET", "/graph/v1.0/me/drives", timeout=5)
        d = [x["id"] for x in json.loads(b)["value"] if x["driveType"] == "personal"] if s == 200 else []
        if d:
            return d[0]
        time.sleep(0.5)
    sys.exit(f"OpenCloud did not start, see {WORK}/opencloud.log")


def report(verdict, name, detail=""):
    global fails
    fails += verdict == "FAIL"
    print(f"{verdict:4}  {name}" + (f"  [{detail}]" if detail != "" else ""), flush=True)


def check(ok, name, detail=""):
    report("PASS" if ok else "FAIL", name, detail)


def url(name):
    return f"/dav/spaces/{urllib.parse.quote(HOME)}/{urllib.parse.quote(name)}"


def blobs():
    return {str(p.relative_to(S3DATA / BUCKET)): p for p in (S3DATA / BUCKET).rglob("*")
            if p.is_file() and not str(p.relative_to(S3DATA / BUCKET)).startswith(".")}


def sha(b):
    return hashlib.sha256(b).hexdigest()


def until(fn, seconds):
    end = time.time() + seconds
    while True:
        v = fn()
        if v or time.time() > end:
            return v
        time.sleep(0.25)


def readable(name, want, seconds=15):
    """True once a GET returns exactly the wanted bytes."""
    return until(lambda: (lambda r: r[0] == 200 and r[1] == want)(call("GET", url(name))), seconds)


def sessions(*flags):
    r = subprocess.run([BIN, "storage-users", "uploads", "sessions", "--json", *flags],
                       env=ENV, capture_output=True, text=True, timeout=30)
    out = [json.loads(l) for l in r.stdout.splitlines() if l.startswith("[")]
    return r.returncode, (out[0] or []) if out else []


def stored(marker):
    """Files anywhere in the work dir (bucket or data path) that still hold the marker."""
    hits = []
    for p in WORK.rglob("*"):
        try:
            if p.is_file() and not p.is_symlink() and p.suffix != ".log" and p.stat().st_size < 1 << 20 \
                    and marker in p.read_bytes():
                hits.append(p)
        except OSError:
            pass  # removed while scanning
    return hits


def purge(name):
    """Delete a file and purge it from trash; returns the purge status."""
    fid = call("PROPFIND", url(name), None, {"Depth": "0"})[1].decode()
    node = re.search(r"<oc:id>[^<]*!([^<]+)</oc:id>", fid).group(1)
    call("DELETE", url(name))
    b = call("PROPFIND", f"/dav/spaces/trash-bin/{urllib.parse.quote(HOME)}", None, {"Depth": "1"})[1].decode()
    item = [m for m in re.findall(r"<d:href>([^<]+)</d:href>", b) if node in m]
    return call("DELETE", item[0])[0] if item else 0


def destruction():
    print("\n## destruction (delete, then purge from trash)")
    one = b"single-" + os.urandom(8).hex().encode()
    call("PUT", url("single.txt"), one)
    readable("single.txt", one)
    control = len(stored(one))
    s = purge("single.txt")
    left = 0 if until(lambda: not stored(one), 5) else len(stored(one))
    check(control >= 1 and s == 204 and not left, "file with one version: content is gone", f"{s}, copies {control} -> {left}")
    old, cur = b"old-" + os.urandom(8).hex().encode(), b"cur-" + os.urandom(8).hex().encode()
    call("PUT", url("multi.txt"), old)
    readable("multi.txt", old)
    call("PUT", url("multi.txt"), cur)
    readable("multi.txt", cur)
    s = purge("multi.txt")
    until(lambda: not stored(cur) and not stored(old), 5)
    report("INFO", "file with two versions: copies left of current / old version", f"{s}, {len(stored(cur))} / {len(stored(old))}")
    if stored(old):
        r = subprocess.run([BIN, "revisions", "purge", "-p", str(WORK / "data/storage/users"), "-b", DRIVER,
                            "--dry-run=false"], env=ENV, capture_output=True, text=True, timeout=30)
        report("INFO", "copies of the old version after `opencloud revisions purge`", f"exit {r.returncode}, {len(stored(old))}")


(S3DATA / BUCKET).mkdir(parents=True, exist_ok=True)
s3_up()
if not (WORK / "config/opencloud.yaml").exists():
    subprocess.run([BIN, "init", "--insecure", "true"], env=ENV, check=True, capture_output=True)
HOME = oc_up()
until(lambda: call("PUT", url("ready.txt"), b"ok")[0] in (201, 204), 30)
readable("ready.txt", b"ok")
print(f"# driver {DRIVER}, work dir {WORK}")
if DRIVER != "decomposeds3":
    destruction()
    sys.exit(fails)
print("\n## normal operation")
report("INFO", "root URL without the web UI", call("GET", "/")[0])

before = set(blobs())
small, big = b"invoice " + os.urandom(16), os.urandom(40 * 1024 * 1024)
s, _, h = call("PUT", url("small.txt"), small)
check(s == 201 and readable("small.txt", small), "small file round-trips", s)
new = {k: v for k, v in blobs().items() if k not in before}
check(len(new) == 1 and next(iter(new.values())).read_bytes() == small, "bytes are in the bucket", list(new)[:1])
report("INFO", "object key contains the file name", any("small" in k for k in new))
t = time.time()
s, _, _ = call("PUT", url("big.bin"), big, timeout=60)
check(s == 201 and readable("big.bin", big, 30), "40 MB file (multipart) round-trips", f"{s}, {time.time()-t:.1f}s")

n0 = len(blobs())
v2 = b"version two"
call("PUT", url("small.txt"), v2)
readable("small.txt", v2)
check(len(blobs()) == n0 + 1, "a new version adds an object and keeps the old one", f"{n0} -> {len(blobs())}")
call("DELETE", url("small.txt"))
check(len(blobs()) == n0 + 1, "moving to trash keeps the objects", len(blobs()))
destruction()

print("\n## integrity")
call("PUT", url("tamper.txt"), b"amount: 100")
readable("tamper.txt", b"amount: 100")
blob = next(p for p in blobs().values() if p.stat().st_size == 11 and p.read_bytes() == b"amount: 100")
with open(blob, "r+b") as f:
    f.write(b"amount: 999")
s, b, _ = call("GET", url("tamper.txt"))
report("INFO", "same-size tampering in the bucket is detected by OpenCloud", f"{b != b'amount: 999'}, {s}")

print("\n## S3 outage")
kept = b"stored before the outage"
call("PUT", url("kept.txt"), kept)
readable("kept.txt", kept)
stop("s3", signal.SIGKILL)
t = time.time()
s, b, _ = call("GET", url("kept.txt"), timeout=30)
check(s != 200, "reading during the outage is an error, not wrong data", f"{s} after {time.time()-t:.1f}s")
during = b"uploaded during the outage"
s, _, h = call("PUT", url("during.txt"), during, timeout=30)
report("INFO", "status of an upload during the outage", s)
time.sleep(8)
s2, b2, _ = call("GET", url("during.txt"), timeout=30)
check(s2 != 200, "that file is not served while its bytes are not in S3", s2)
s3, b3, _ = call("PROPFIND", url("during.txt"), None, {"Depth": "0"})
report("INFO", "but it is visible in listings", s3 == 207)
rc, ses = sessions()
report("INFO", "upload sessions held by OpenCloud", [(x["filename"], x["processing"]) for x in ses])
s3_up()
check(readable("kept.txt", kept), "existing file is readable after S3 returns")
healed = readable("during.txt", during, 10)
report("INFO", "interrupted upload completes by itself within 10s", bool(healed))
if not healed:
    for flag in ("--resume", "--restart"):
        rc, _ = sessions(flag)
        healed = readable("during.txt", during, 6)
        report("INFO", f"after `uploads sessions {flag}`", f"exit {rc}, readable={bool(healed)}")
        if healed:
            break
check(healed, "interrupted upload can be recovered without re-uploading")
s, _, _ = call("PUT", url("during.txt"), during)
check(readable("during.txt", during), "client retry with the same name succeeds", s)

print("\n## crash of OpenCloud with S3 down")
stop("s3", signal.SIGKILL)
crash = b"in flight at the crash"
s, _, _ = call("PUT", url("crash.txt"), crash, timeout=30)
stop("opencloud", signal.SIGKILL)
s3_up()
HOME = oc_up()
check(until(lambda: readable("kept.txt", kept, 1), 20), "stored files survive")
healed = readable("crash.txt", crash, 6)
if not healed:
    sessions("--restart")
    healed = readable("crash.txt", crash, 8)
    report("INFO", "needed `uploads sessions --restart`", bool(healed))
check(healed, f"acknowledged upload survives the crash", f"PUT was {s}, GET now {call('GET', url('crash.txt'))[0]}")
print(f"\n# {fails} FAIL")
sys.exit(fails)
