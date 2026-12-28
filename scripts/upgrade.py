#!/usr/bin/env python3
"""Rehearses changing versions with real documents (ADR-047, docs/UPDATE.md). It deletes all development data.
  upgrade.py dms [OLD]             start the DMS as it was at a commit or tag, use it, update to this one, go back, update again.
                                   Without OLD it is the newest tag v…, or the last commit before there were any.
  upgrade.py opencloud OLD NEW     the same with two versions of OpenCloud in a running stack; their images must be there
With --yes at the end nobody is asked. Exit code is the number of failed checks."""
import hashlib, os, shutil, subprocess, sys, threading, time, uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
OLD = ROOT / ".build/upgrade"
FIRST = "673e51629d61558d111a3433b4d58670a29cf067"  # before it, connections were not encrypted
TENANT, EMAIL, COLLEAGUE = "update", "admin@update.example", "colleague@update.example"


def run(*args, at=ROOT, ok=True):
    env = dict(os.environ)
    if "COMPOSE_FILE" in env:  # private additions to compose.yaml
        env["COMPOSE_FILE"] = env["COMPOSE_FILE"].replace(f"{ROOT}/", f"{at}/")
    r = subprocess.run(args, cwd=at, capture_output=True, text=True, env=env)
    if ok and r.returncode:
        raise RuntimeError(f"{args}: {r.stdout[-1500:]} {r.stderr[-2500:]}")
    return r.stdout.strip()


def settings(source, target):
    """.env and .tenants belong to the data, not to a version."""
    shutil.copy2(source / ".env", target / ".env")
    shutil.copytree(source / ".tenants", target / ".tenants", dirs_exist_ok=True)


class Away:
    """Measures how long nobody can load the file of a document."""
    def __init__(self, document):
        self.address = f"http://{TENANT}.{stack.HOST}/api/v1/documents/{document}/content"
        self.browser = stack.Browser()
        self.browser.cookies = {host: dict(jar) for host, jar in who.cookies.items()}

    def works(self):
        try:
            return self.browser.open(self.address).code == 200
        except OSError:
            return False

    def __enter__(self):
        self.seconds, self.done = 0.0, threading.Event()
        self.thread = threading.Thread(target=self.look)
        self.thread.start()
        return self

    def look(self):
        while not self.done.wait(0.5):
            begun = time.time()
            if not self.works():
                self.seconds += time.time() - begun + 0.5

    def __exit__(self, *_):
        self.done.set()
        self.thread.join()


def until(what, seconds=90):
    end = time.time() + seconds
    while not (got := what()) and time.time() < end:
        time.sleep(0.5)
    return got


api = lambda *args: who.api(TENANT, *args)


def send(name, document=None):
    """A file on its way; whether it is stored is asked later."""
    content = f"{name} {uuid.uuid4()}\n".encode() * 5000
    code, u = api("POST", "/uploads", {"name": f"{name}.txt", "size": len(content)}, {"Idempotency-Key": str(uuid.uuid4())})
    code2 = api("POST", f"/documents/{document}/versions" if document else "/documents", {"upload_id": u.get("id")})[0]
    who.open(f"http://{TENANT}.{stack.HOST}/api/v1/uploads/{u.get('id')}/content", content, {"Content-Type": "application/octet-stream"}, "PUT")
    check((code, code2, who.code) == (201, 202, 202), f"{name} is accepted", (code, code2, who.code))
    return u["id"], hashlib.sha256(content).hexdigest()


def stored(upload):
    u = api("GET", f"/uploads/{upload}")[1]
    return u if u.get("state") == "stored" else None


def everything():
    """All documents with every version, and what their files contain."""
    result = {}
    for path in ("/documents?limit=200", "/documents?limit=200&trash=true"):
        for d in api("GET", path)[1]["documents"]:
            d = api("GET", f"/documents/{d['id']}")[1]
            versions = api("GET", f"/documents/{d['id']}/versions")[1]["versions"]
            hashes = []
            for v in versions:
                who.open(f"http://{TENANT}.{stack.HOST}/api/v1/documents/{d['id']}/versions/{v['number']}/content")
                hashes.append((v["number"], hashlib.sha256(who.raw).hexdigest() if who.code == 200 else who.code))
            result[d["id"]] = (d["number"], d["title"], d["deleted_at"], sorted(hashes))
    return result


def begin():
    global who, colleague
    who = stack.enter(TENANT, EMAIL)
    who.api(TENANT, "POST", "/users/invitations", {"email": COLLEAGUE})  # refused if they are there already
    colleague = stack.enter(TENANT, COLLEAGUE)


def messages():
    """The page with the messages of a version works, whatever others have written there."""
    return colleague.api(TENANT, "GET", "/notifications")[0] == 200 == colleague.api(TENANT, "GET", "/notifications/count")[0]


def folders(step, document):
    """Only from this version on: a new folder, and everything that was sorted before is still found through the search."""
    if api("GET", "/folders")[0] != 200:
        return
    code, folder = api("POST", "/folders", {"name": f"{step} {uuid.uuid4()}"})
    moved = api("POST", "/documents/move", {"document_ids": [document], "folder_id": folder.get("id")})
    sorted_.append((folder.get("id"), document))
    check((code, moved) == (201, (200, {"moved": [document], "refused": []})), f"{step}: a document goes into a folder", moved)
    inside = lambda f: [r["document"]["id"] for r in api("GET", f"/search?folder={f}")[1].get("results", [])]
    check(until(lambda: all(inside(f) == [d] for f, d in sorted_)), f"{step}: the search finds {len(sorted_)} in their folders", [(d, inside(f)) for f, d in sorted_])


sorted_ = []  # folders with their only document


def use(step):
    """What people do: a new document, a new version, one into the trash. Afterwards one more is on its way."""
    first, h1 = send(f"{step} one")
    u = until(lambda: stored(first))
    check(u, f"{step}: a file is stored", api("GET", f"/uploads/{first}"))
    for _, d in sorted_:  # also a version that knows no folders writes what the search knows about them
        check(api("PATCH", f"/documents/{d}", {"revision": api("GET", f"/documents/{d}")[1]["revision"], "description": step})[0] == 204, f"{step}: a document in a folder can be changed")
    second, h2 = send(f"{step} two", u["document_id"])
    check(until(lambda: stored(second)), f"{step}: a new version is stored")
    third, _ = send(f"{step} three")
    t = until(lambda: stored(third))
    check(api("DELETE", f"/documents/{t['document_id']}")[0] == 204, f"{step}: one goes into the trash", who.body[:200])
    check(until(lambda: api("GET", f"/search?q={step}")[1].get("results")), f"{step}: the search finds them")
    check(api("POST", f"/documents/{u['document_id']}/shares", {"user_id": colleague.me(TENANT)[1]["user"]["id"]})[0] == 204 and messages(), f"{step}: a colleague gets it", colleague.body[:200])
    folders(step, u["document_id"])
    all_ = everything()
    check((2, h2) in all_[u["document_id"]][3] and (1, h1) in all_[u["document_id"]][3], f"{step}: both versions have the right content", all_[u["document_id"]])
    return all_


def same(before, step, waiting):
    """After a change of versions: still signed in, everything is there, and the file on its way arrives."""
    check(who.me(TENANT)[0] == 200, f"{step}: people are still signed in", who.body[:200])
    check(stack.Browser().login(TENANT, EMAIL, stack.PASSWORD).me(TENANT)[0] == 200, f"{step}: others can sign in")
    check(messages(), f"{step}: the messages of a colleague can be read", colleague.body[:200])
    upload, h = waiting
    u = until(lambda: stored(upload))
    check(u, f"{step}: the file that was on its way is stored", api("GET", f"/uploads/{upload}"))
    now = everything()
    check(before.items() <= now.items(), f"{step}: all {len(before)} documents are the same", {k: (v, now.get(k)) for k, v in before.items() if now.get(k) != v})
    check(u and (1, h) in now[u["document_id"]][3], f"{step}: its content is right")


def change(step, to):
    """Uses this version, then changes to another, and compares."""
    before, waiting = use(step), send(f"{step} waiting")
    begun = time.time()
    with Away(next(id for id, d in before.items() if d[2] is None)) as away:
        name = to()
    print(f"      {name}: {time.time() - begun:.0f} seconds, of which nobody could open files for {away.seconds:.0f}", flush=True)
    same(before, name, waiting)


def dms(old):
    run("git", "worktree", "remove", "--force", str(OLD), ok=False)
    run("git", "worktree", "add", "--force", "--detach", str(OLD), old)
    if (ROOT / ".env").exists():
        subprocess.run(["make", "reset"], cwd=ROOT, input="delete\n", text=True, check=True, capture_output=True)
        shutil.copy2(ROOT / ".env", OLD / ".env")
    run("make", "dev", at=OLD)
    settings(OLD, ROOT)
    print(f"      the DMS of {run('git', 'log', '-1', '--format=%h, %as', old)} runs", flush=True)
    global stack, check
    import stack
    from stack import check
    stack.ROOT = OLD
    run("scripts/files.sh", "add", TENANT, "Update", EMAIL, at=OLD)
    begin()

    def new():
        settings(OLD, ROOT)
        run("make", "dev")
        stack.ROOT = ROOT
        return "update"

    def back():
        settings(ROOT, OLD)
        run("make", "dev", at=OLD)
        stack.ROOT = OLD
        return "going back"

    # What really runs. The ID of an image can change although everything in it is the same.
    program = lambda: hashlib.sha256(subprocess.run(["docker", "cp", "dms-api-1:/api", "-"], check=True, capture_output=True).stdout).hexdigest()
    settings(OLD, ROOT)
    first = program()
    change("old", new)
    second = program()
    change("new", back)
    check(first != second and program() == first, "the old programs ran again", (first, second, program()))
    change("back", new)
    use("again")
    fine, said = stack.check_logs()
    check(fine, "nobody has changed the logs", said[-500:])
    run("git", "worktree", "remove", "--force", str(OLD))


def opencloud(old, new):
    global stack, check
    import stack
    from stack import check
    run("scripts/files.sh", "add", TENANT, "Update", EMAIL)
    begin()

    def to(version):
        run("scripts/files.sh", "opencloud", TENANT, version)
        runs = run("docker", "exec", f"dms-files-{TENANT}-opencloud-1", "opencloud", "version", "--skip-services")
        check(version in runs, f"OpenCloud {version} runs", runs)
        return f"OpenCloud {version}"

    to(old)
    change("old", lambda: to(new))
    change("new", lambda: to(old))
    change("back", lambda: to(new))
    use("again")
    run("scripts/files.sh", "opencloud", TENANT, "pinned")


yes = sys.argv[-1] == "--yes"
args = sys.argv[1:-1] if yes else sys.argv[1:]
if not args or args[0] not in ("dms", "opencloud") or (args[0] == "opencloud" and len(args) != 3):
    sys.exit(__doc__)
if not yes and input('This deletes all development data. Type "delete" to continue: ') != "delete":
    sys.exit(1)
if args[0] == "dms":
    dms(args[1] if len(args) > 1 else run("git", "tag", "--list", "v*", "--sort=-version:refname").partition("\n")[0] or FIRST)
else:
    opencloud(args[1], args[2])
sys.exit(stack.failed)
