#!/usr/bin/env python3
"""M0 proof: file events from OpenCloud reach the DMS, and lost events are repaired.

Usage:  ./proof.py [work-dir]      (needs Docker and nats-py, root to set directory ownership)
        OUTAGE=30 adds seconds to the first NATS outage, to outlast OpenCloud's 30s service registration.

One NATS server outside OpenCloud holds an isolated account per tenant. OpenCloud uses it
for everything; the DMS has a second user that can only read through one durable
consumer. A dict stands in for the DMS version table in PostgreSQL. All fixed
credentials below exist only inside this proof.
PASS/FAIL compare with what the DMS needs. INFO is measured. Exit code is the number of FAILs.
"""
import asyncio, atexit, base64, json, os, re, signal, ssl, subprocess, sys, tempfile, time
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

import nats
from nats.js.api import AckPolicy, ConsumerConfig, DeliverPolicy

OPENCLOUD = "opencloudeu/opencloud:9.1.2@sha256:f0ca354de614f4196ce67e9a2bd896baf3b08e77fe5794ba3c7905b056cf0d66"
NATS = "nats:2-alpine@sha256:fa092d225d8f01cf6a2e8dd0cb51f2dc9457a4cabc47996c18eb1c0bd79aa523"
UNUSED = "web,idp,search,thumbnails,sse,ocm,ocs,webfinger,app-provider,app-registry,auth-app,activitylog,userlog,clientlog,eventhistory"
WORK = Path(sys.argv[1] if len(sys.argv) > 1 else tempfile.mkdtemp(prefix="dms-events-"))
NET, T0, fails = f"dms-ev-{os.getpid()}", time.time(), 0
refused = []  # status codes of failed listings
BUS, STREAM = "nats://127.0.0.1:4222", "main-queue"
OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(
    context=ssl._create_unverified_context()))  # local proof, self-signed certificate
JS = "$JS.API"
DMS_ONLY = f"""permissions: {{
  publish: ["{JS}.CONSUMER.INFO.{STREAM}.dms", "{JS}.CONSUMER.MSG.NEXT.{STREAM}.dms", "{JS}.STREAM.INFO.{STREAM}", "$JS.ACK.{STREAM}.dms.>"]
  subscribe: ["_INBOX.>"] }}"""
CONF = "jetstream { store_dir: /data }\naccounts {\n" + "".join(f"""  {t} {{ jetstream: enabled, users: [
    {{ user: "oc-{t}", password: "poc-oc-{t}" }},
    {{ user: "dms-{t}", password: "poc-dms-{t}", {DMS_ONLY} }} ] }}\n""" for t in ("a", "b")) + "}\n"


def report(verdict, name, detail=""):
    global fails
    fails += verdict == "FAIL"
    print(f"{verdict:4}  {name}" + (f"  [{detail}]" if detail != "" else ""), flush=True)


def check(ok, name, detail=""):
    report("PASS" if ok else "FAIL", name, detail)


def section(name):
    print(f"\n## {name}  (t+{time.time() - T0:.0f}s)", flush=True)


def run(*cmd, ok=(0,)):
    r = subprocess.run([str(c) for c in cmd], capture_output=True, text=True)
    if r.returncode not in ok:
        raise SystemExit(f"{cmd[:3]} failed: {(r.stderr or r.stdout).strip()[-400:]}")
    return r.stdout.strip()


signal.signal(signal.SIGTERM, lambda *_: sys.exit(143))


@atexit.register
def cleanup():
    names = run("docker", "ps", "-aq", "--filter", f"network={NET}").split()
    if names:
        run("docker", "rm", "-f", "-v", *names, ok=(0, 1))
    run("docker", "network", "rm", NET, ok=(0, 1))


def call(method, path, body=None, headers=None, port=9200):
    req = urllib.request.Request(f"https://127.0.0.1:{port}{path}", data=body, method=method, headers={
        "Authorization": "Basic " + base64.b64encode(b"admin:poc-admin").decode(), **(headers or {})})
    try:
        with OPENER.open(req, timeout=40) as r:
            return r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        return e.code, e.read(), e.headers
    except OSError as e:
        return 0, repr(e).encode(), {}


def opencloud(name, port, extra):
    for d in ("config", "data"):
        (WORK / name / d).mkdir(parents=True)
        os.chown(WORK / name / d, 1000, 1000)
    mounts = ["-v", f"{WORK}/{name}/config:/etc/opencloud", "-v", f"{WORK}/{name}/data:/var/lib/opencloud"]
    env = {"OC_URL": f"https://127.0.0.1:{port}", "PROXY_HTTP_ADDR": "0.0.0.0:9200", "OC_INSECURE": "true", "OC_LOG_LEVEL": "error",
           "PROXY_ENABLE_BASIC_AUTH": "true", "IDM_ADMIN_PASSWORD": "poc-admin", "STORAGE_USERS_DRIVER": "decomposed", **extra}
    run("docker", "run", "--rm", *mounts, "-e", "IDM_ADMIN_PASSWORD=poc-admin", OPENCLOUD, "init", "--insecure", "true")
    run("docker", "run", "-d", "--name", f"{NET}-{name}", "--network", NET, "-p", f"127.0.0.1:{port}:9200", *mounts,
        *(x for k, v in env.items() for x in ("-e", f"{k}={v}")), OPENCLOUD)


def wait_ready(port=9200, seconds=60):
    end = time.time() + seconds
    while time.time() < end:
        s, b, _ = call("GET", "/graph/v1.0/me/drive", port=port)
        if s == 200:
            drive = json.loads(b)["id"]
            if call("PROPFIND", f"/dav/spaces/{urllib.parse.quote(drive)}", None, {"Depth": "0"}, port)[0] == 207:
                return drive
        time.sleep(0.3)
    raise SystemExit("OpenCloud is not ready: " + run("docker", "logs", "--tail", "4", f"{NET}-a"))


def url(name):
    return f"/dav/spaces/{urllib.parse.quote(DRIVE)}/{name}"


def put(name, data):
    s, _, h = call("PUT", url(name), data)
    return s, (h.get("OC-FileId") or "").split("!")[-1]


def readable(name, seconds=10):
    end = time.time() + seconds
    while time.time() < end:
        if call("GET", url(name))[0] == 200:
            return True
        time.sleep(0.05)
    return False


def listing():
    """What OpenCloud holds: {file id: (name, size)}."""
    for _ in range(40):
        s, b, _ = call("PROPFIND", url(""), None, {"Depth": "1"})
        if s == 207:
            break
        refused.append(s)
        time.sleep(0.5)
    else:  # an error must never look like an empty store
        raise SystemExit(f"listing failed: {s} {b[:200]}")
    b, found = b.decode(), {}
    for r in b.split("<d:response>")[2:]:
        size = re.search(r"<d:getcontentlength>(\d+)<", r)
        if size:
            found[re.search(r"<oc:id>[^<]*!([^<]+)</oc:id>", r).group(1)] = (
                urllib.parse.unquote(re.search(r"<d:href>[^<]*/([^</]+)</d:href>", r).group(1)), int(size.group(1)))
    return found


def reconcile(register):
    """Differences between the DMS register and OpenCloud, by immutable file ID."""
    now = listing()
    return {"missing": sorted(register[i][0] for i in register.keys() - now.keys()),
            "unknown": sorted(now[i][0] for i in now.keys() - register.keys()),
            "renamed": sorted(f"{register[i][0]}>{now[i][0]}" for i in register.keys() & now.keys() if register[i][0] != now[i][0]),
            "resized": sorted(now[i][0] for i in register.keys() & now.keys() if register[i][1] != now[i][1])}


def decode(msg):
    e = json.loads(msg.data)
    p = json.loads(base64.b64decode(e["Payload"]))
    ref = p.get("ResourceID") or p.get("ID") or (p.get("Ref") or {}).get("resource_id") or {}
    return {"type": e["Metadata"]["eventtype"].removeprefix("events."), "id": e["Metadata"]["eventid"], "file": ref.get("opaque_id"),
            "failed": p.get("Failed"), "path": (p.get("Ref") or {}).get("path"), "seq": msg.metadata.sequence.stream, "deliveries": msg.metadata.num_delivered, "keys": sorted(p)}


async def connect(user, **kw):
    async def quiet(_):
        pass
    return await nats.connect(BUS, user=user, password=f"poc-{user}", error_cb=quiet, connect_timeout=3, max_reconnect_attempts=0,
                              allow_reconnect=False, **kw)


async def drain(sub, want=lambda seen: False, seconds=4, ack=True):
    """Reads events until want(seen) holds or no more arrive."""
    seen, end = [], time.time() + seconds
    while time.time() < end and not want(seen):
        try:
            for m in await sub.fetch(50, timeout=0.5):
                seen.append(decode(m))
                if ack:
                    await m.ack()
        except (nats.errors.TimeoutError, asyncio.TimeoutError):
            pass
    return seen


def has(kind, file=None, path=None):
    return lambda seen: any(e["type"] == kind and (e["file"] == file if file else e["path"] == path) for e in seen)


async def denied(aw):
    try:
        await asyncio.wait_for(aw, 2)
        return False
    except Exception:  # noqa: BLE001  a missing permission shows up as a timeout or an API error
        return True


async def main():
    global DRIVE
    run("docker", "network", "create", NET)
    (WORK / "nats").mkdir(parents=True)
    (WORK / "nats.conf").write_text(CONF)
    run("docker", "run", "-d", "--name", f"{NET}-nats", "--network", NET, "--network-alias", "nats", "-p", "127.0.0.1:4222:4222",
        "-v", f"{WORK}/nats.conf:/nats.conf:ro", "-v", f"{WORK}/nats:/data", NATS, "-c", "/nats.conf")
    bus = {}
    for prefix, addr in (("OC_EVENTS", "ENDPOINT"), ("OC_CACHE", "STORE_NODES"), ("OC_PERSISTENT_STORE", "NODES"), ("MICRO_REGISTRY", "ADDRESS")):
        bus |= {f"{prefix}_{addr}": "nats:4222", f"{prefix}_AUTH_USERNAME": "oc-a", f"{prefix}_AUTH_PASSWORD": "poc-oc-a"}
    opencloud("a", 9200, {**bus, "OC_EXCLUDE_RUN_SERVICES": UNUSED + ",nats"})
    opencloud("builtin", 9201, {"NATS_NATS_HOST": "0.0.0.0", "OC_EXCLUDE_RUN_SERVICES": UNUSED})
    DRIVE = wait_ready()
    print(f"# {OPENCLOUD.split('@')[0]}, {NATS.split('@')[0]}, work dir {WORK}")

    section("OpenCloud on an external NATS account")
    check(True, "OpenCloud starts and serves files without its built-in NATS")
    admin = await connect("oc-a")
    info = await admin.jetstream().stream_info(STREAM)
    report("INFO", "events are kept for", f"{info.config.max_age / 86400:.0f} days")
    await admin.jetstream().add_consumer(STREAM, ConsumerConfig(durable_name="dms", ack_policy=AckPolicy.EXPLICIT, ack_wait=2,
                                                                deliver_policy=DeliverPolicy.NEW, filter_subject=STREAM))
    dms = await connect("dms-a")
    sub = await dms.jetstream().pull_subscribe_bind(durable="dms", stream=STREAM)

    section("isolation")
    n = (await admin.jetstream().stream_info(STREAM)).state.messages
    await dms.publish(STREAM, b"{}")
    await asyncio.sleep(0.5)
    check((await admin.jetstream().stream_info(STREAM)).state.messages == n, "the DMS user cannot publish into OpenCloud's queue")
    check(await denied(dms.jetstream().purge_stream(STREAM)), "the DMS user cannot purge the queue")
    other = await connect("oc-b")
    check(await denied(other.jetstream().stream_info(STREAM)), "tenant B's account does not see tenant A's queue")
    try:
        await nats.connect(BUS, connect_timeout=2, allow_reconnect=False, max_reconnect_attempts=0)
        check(False, "a connection without credentials is refused")
    except Exception as e:  # noqa: BLE001
        check(True, "a connection without credentials is refused", type(e).__name__)
    wait_ready(9201)
    ip = run("docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", f"{NET}-builtin")
    try:
        c = await nats.connect(f"nats://{ip}:9233", connect_timeout=3, allow_reconnect=False, max_reconnect_attempts=0)
        open_bus = (await c.jetstream().stream_info(STREAM)).config.name == STREAM
        await c.close()
    except Exception as e:  # noqa: BLE001
        open_bus = f"no, {type(e).__name__}"
    report("INFO", "control: built-in NATS, opened to the network, accepts anyone", open_bus)
    run("docker", "rm", "-f", "-v", f"{NET}-builtin")

    section("events for normal work")
    register = {}
    t = time.time()
    s, fid = put("one.txt", b"first")
    seen = await drain(sub, has("UploadReady", fid))
    ev = next((e for e in seen if e["type"] == "UploadReady" and e["file"] == fid), None)
    check(s == 201 and ev and ev["failed"] is False, "UploadReady arrives with the file ID that the upload returned", f"{time.time() - t:.2f}s")
    check(call("GET", url("one.txt"))[1] == b"first", "the file is readable when the event arrives")
    register[fid] = ("one.txt", 5)
    call("MOVE", url("one.txt"), None, {"Destination": f"https://127.0.0.1:9200{url('two.txt')}"})
    moved = await drain(sub, has("ItemMoved", path="/two.txt"))
    call("DELETE", url("two.txt"))
    trashed = await drain(sub, has("ItemTrashed", fid))
    check(has("ItemMoved", path="/two.txt")(moved), "ItemMoved arrives with the new path")
    report("INFO", "ItemMoved carries the file ID", has("ItemMoved", fid)(moved))
    check(has("ItemTrashed", fid)(trashed), "ItemTrashed carries the same file ID")
    call("DELETE", f"/dav/spaces/trash-bin/{urllib.parse.quote(DRIVE)}/{fid}")
    purged = await drain(sub, lambda seen: any(e["type"] == "ItemPurged" for e in seen))
    p = next((e for e in purged if e["type"] == "ItemPurged"), None)
    report("INFO", "ItemPurged arrives / its reference is the file ID", f"{p is not None} / {bool(p) and p['file'] == fid}")
    register.clear()
    report("INFO", "event types seen", ", ".join(sorted({e["type"] for e in seen + moved + trashed + purged})))

    section("DMS consumer stops and crashes")
    await dms.close()
    ids = [put(f"off-{i}.txt", b"x" * (i + 1))[1] for i in range(20)]
    assert all(readable(f"off-{i}.txt") for i in range(20))
    dms = await connect("dms-a")
    sub = await dms.jetstream().pull_subscribe_bind(durable="dms", stream=STREAM)
    first = await drain(sub, lambda seen: sum(e["type"] == "UploadReady" for e in seen) >= 20, ack=False)
    await dms.close()  # crash: events were read but never acknowledged
    check({e["file"] for e in first if e["type"] == "UploadReady"} >= set(ids), "events sent while the DMS was down are delivered later", f"{len(ids)} files")
    await asyncio.sleep(2.2)
    dms = await connect("dms-a")
    sub = await dms.jetstream().pull_subscribe_bind(durable="dms", stream=STREAM)
    again = await drain(sub, lambda seen: sum(e["type"] == "UploadReady" for e in seen) >= 20)
    check({e["id"] for e in again} >= {e["id"] for e in first} and all(e["deliveries"] > 1 for e in again),
          "unacknowledged events come again with the same event ID", f"{len(again)} events")
    for i, f in enumerate(ids):
        register[f] = (f"off-{i}.txt", i + 1)
    last = max(e["seq"] for e in again)
    check(not any(reconcile(register).values()), "register and OpenCloud agree")

    section("NATS is down while files change")
    await dms.close()
    await admin.close()
    await other.close()
    run("docker", "stop", "-t", "2", f"{NET}-nats")

    def timed(*a):
        t = time.time()
        s = call(*a)[0]
        return f"{s} after {time.time() - t:.1f}s"
    loop = asyncio.get_running_loop()
    results = await asyncio.gather(
        loop.run_in_executor(None, timed, "DELETE", url("off-0.txt")),
        loop.run_in_executor(None, timed, "MOVE", url("off-1.txt"), None, {"Destination": f"https://127.0.0.1:9200{url('moved.txt')}"}),
        loop.run_in_executor(None, timed, "PUT", url("down.txt"), b"uploaded without NATS"),
        loop.run_in_executor(None, timed, "GET", url("off-2.txt")))
    for name, r in zip(("delete", "rename", "upload", "download"), results):
        report("INFO", f"{name} during the outage", r)
    longer = int(os.environ.get("OUTAGE", 0))
    await asyncio.sleep(longer)
    run("docker", "start", f"{NET}-nats")
    back, codes, good = time.time(), {}, None
    while good is None or time.time() < good + 4:  # until listing works for four seconds in a row
        s = call("PROPFIND", url(""), None, {"Depth": "1"})[0]
        if s == 207:
            good = good or time.time()
        else:
            good, codes[s] = None, codes.get(s, 0) + 1
        if time.time() > back + 45:
            break
        await asyncio.sleep(0.2)
    report("INFO", f"file listing works again after an outage of {10 + longer}s, without restarting OpenCloud",
           f"{good - back:.1f}s after NATS returned, errors before that {codes or 'none'}" if good else f"not within 45s, {codes}")
    dms = await connect("dms-a")
    sub = await dms.jetstream().pull_subscribe_bind(durable="dms", stream=STREAM)
    after = await drain(sub, seconds=5)
    diff = reconcile(register)
    report("INFO", "events of the outage arrive afterwards: delete / rename",
           f"{has('ItemTrashed', ids[0])(after)} / {has('ItemMoved', path='/moved.txt')(after)}")
    check("off-0.txt" in diff["missing"] and "off-1.txt>moved.txt" in diff["renamed"], "reconciliation finds both changes", json.dumps(diff))
    ok = readable("down.txt", 5)
    report("INFO", "the upload made during the outage is readable 5s after NATS returns", ok)
    t = time.time()
    s, fid = put("recovered.txt", b"ok")
    got = await drain(sub, has("UploadReady", fid), seconds=15)
    check(has("UploadReady", fid)(got), "events flow again without restarting OpenCloud", f"{s}, {time.time() - t:.1f}s")
    if not ok:
        r = subprocess.run(["docker", "exec", f"{NET}-a", "opencloud", "storage-users", "uploads", "sessions", "--processing=true", "--restart"],
                           capture_output=True, text=True)
        report("INFO", "after `uploads sessions --restart`", f"exit {r.returncode}, readable={readable('down.txt', 8)}")

    section("OpenCloud crashes while NATS is down")
    register = listing()
    await dms.close()
    run("docker", "stop", "-t", "2", f"{NET}-nats")
    job = loop.run_in_executor(None, timed, "DELETE", url("off-6.txt"))
    await asyncio.sleep(3)  # the file is gone from the tree, its event is still waiting to be sent
    run("docker", "kill", f"{NET}-a")
    await job
    run("docker", "start", f"{NET}-nats")
    run("docker", "start", f"{NET}-a")
    wait_ready()
    dms = await connect("dms-a")
    sub = await dms.jetstream().pull_subscribe_bind(durable="dms", stream=STREAM)
    after = await drain(sub, has("ItemTrashed", ids[6]), seconds=6)
    diff = reconcile(register)
    report("INFO", "the delete happened / its event arrived", f"{'off-6.txt' in diff['missing']} / {has('ItemTrashed', ids[6])(after)}")
    check("off-6.txt" in diff["missing"], "reconciliation finds the change", json.dumps(diff))

    section("events expired or lost")
    now = listing()
    register = dict(now)
    last = (await dms.jetstream().consumer_info(STREAM, "dms")).delivered.stream_seq
    call("DELETE", url("off-3.txt"))
    call("MOVE", url("off-4.txt"), None, {"Destination": f"https://127.0.0.1:9200{url('late.txt')}"})
    _, new = put("unknown.txt", b"not from the DMS")
    readable("unknown.txt")
    s = call("PUT", url("off-5.txt"), b"overwritten outside the DMS")[0]
    t = time.time()
    while call("GET", url("off-5.txt"))[1] != b"overwritten outside the DMS" and time.time() < t + 20:
        time.sleep(0.1)
    report("INFO", "an overwritten file serves its new content after", f"{s}, {time.time() - t:.1f}s")
    admin = await connect("oc-a")
    await admin.jetstream().purge_stream(STREAM)  # same effect as the seven-day limit
    state = (await dms.jetstream().stream_info(STREAM)).state
    left = await drain(sub, seconds=1.5)
    check(state.first_seq > last + 1 and not has("ItemTrashed", ids[3])(left), "the gap is detectable from sequence numbers",
          f"last read {last}, first kept {state.first_seq}")
    diff = reconcile(register)
    check(diff == {"missing": ["off-3.txt"], "unknown": ["unknown.txt"], "renamed": ["off-4.txt>late.txt"], "resized": ["off-5.txt"]},
          "reconciliation finds exactly the four changes", json.dumps(diff))
    report("INFO", "listings refused with an error and repeated", refused or "none")
    await dms.close()
    await admin.close()


asyncio.run(main())
print(f"\n# {fails} FAIL, {time.time() - T0:.0f}s")
sys.exit(fails)
