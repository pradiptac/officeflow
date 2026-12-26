#!/usr/bin/env python3
"""Rehearses docs/PRODUCTION.md on this computer: a server from a registry and a tag, with HTTPS from a test authority, a mail
server with a password, backups, an update and going back, the start after a reboot, and restoring on an empty server.
Usage: scripts/production-test.py --yes      as root, with the images of "make dev", and nothing else running. It deletes all development data.
DMS_RESTART_DOCKER is the command that restarts Docker, as a reboot would do. Exit code is the number of failed checks."""
import http.client, http.server, json, os, re, shutil, socket, ssl, subprocess, sys, threading, time, urllib.error, urllib.request, uuid
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
if sys.argv[1:] != ["--yes"]:
    sys.exit(__doc__)
WORK = ROOT / ".build/production"
ORIGIN, SERVER = WORK / "origin", WORK / "dms"
DOMAIN, REGISTRY, SMTP = "dms.company.test", "localhost:5005", "smtp.company.test"
PEBBLE = "ghcr.io/letsencrypt/pebble@sha256:0c81f05db371f436c97fb894bd6d2ab8fc9c8e2ce40f8bef8a8e15941bcd75ef"
CHALLTESTSRV = "ghcr.io/letsencrypt/pebble-challtestsrv@sha256:0152c8cb506e2ecba2900ed47d23932e27e3e6575a7d2c8ef93c7719ee3dea4c"
REGISTRY_IMAGE = "registry@sha256:b16f50434f3fc0f545c4b340b166b0d80f229c027859729bff1407396d006586"
MAILPIT = "axllent/mailpit:v1.35.1@sha256:1f1a10999bb1ff72519f4d2693b1e08d878dd90f3beeb6abb5ecf1889f960721"
HELPERS = ["rehearsal-registry", "rehearsal-acme", "rehearsal-dns", "rehearsal-mail"]
os.environ["DMS_REHEARSAL"] = "yes"
os.environ.pop("COMPOSE_FILE", None)  # .env has it
SYSTEMD = Path("/run/systemd/system").exists()


def run(*args, at=SERVER, ok=True, **kw):
    r = subprocess.run([str(a) for a in args], cwd=at, capture_output=True, text=True, **kw)
    if ok and r.returncode:
        raise RuntimeError(f"{args}: {r.stdout[-2500:]} {r.stderr[-2500:]}")
    return r if not ok else r.stdout.strip()


def clean():
    for name in HELPERS:
        run("docker", "rm", "-fv", name, at=ROOT, ok=False)
    if (SERVER / ".env").exists():
        run("docker", "compose", "--env-file", ".env", "-f", "deployments/backup/compose.yaml", "--profile", "store", "down", "--volumes", ok=False)
        run("make", "reset", ok=False, input=f"{DOMAIN}\n")
    shutil.rmtree(WORK, ignore_errors=True)


production = lambda *args, **kw: run("scripts/production.sh", *args, **kw)


def authority(name):
    """A certificate authority as a company has one."""
    run("openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-days", "30", "-subj", f"/CN={name}", "-addext", "keyUsage=critical,keyCertSign", "-keyout", f"{name}.key", "-out", f"{name}.pem", at=WORK)


def certificate(by, file, *names):
    (WORK / "names").write_text("subjectAltName=" + ",".join(f"DNS:{n}" for n in names))
    run("openssl", "req", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:P-256", "-nodes", "-subj", f"/CN={names[0]}", "-keyout", f"{file}.key", "-out", f"{file}.csr", at=WORK)
    run("openssl", "x509", "-req", "-in", f"{file}.csr", "-CA", f"{by}.pem", "-CAkey", f"{by}.key", "-days", "30", "-extfile", "names", "-out", f"{file}.pem", at=WORK)


class Names(http.server.BaseHTTPRequestHandler):
    """The company where the domain is managed: it writes what lego asks for into the DNS of the test authority."""
    def do_POST(self):
        wish = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        todo = {"host": wish["fqdn"], **({"value": wish["value"]} if self.path == "/present" else {})}
        urllib.request.urlopen(urllib.request.Request("http://127.0.0.1:8055/" + ("set-txt" if self.path == "/present" else "clear-txt"), json.dumps(todo).encode()), timeout=10)
        self.send_response(200)
        self.end_headers()

    def log_message(self, *_):
        pass


def until(what, seconds=60):
    end = time.time() + seconds
    while not (got := what()) and time.time() < end:
        time.sleep(0.5)
    return got


def answers(url, context=None):
    try:
        return urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(context=context)).open(url, timeout=5).read().decode()
    except OSError:
        return ""


def setting(**values):
    """Fills in .env, as a person would do with an editor."""
    lines = (SERVER / ".env").read_text().splitlines()
    for name, value in values.items():
        lines = [line for line in lines if not line.startswith(f"{name}=")] + [f"{name}={value}"]
    (SERVER / ".env").write_text("\n".join(lines) + "\n")


clean()
if run("docker", "ps", "-q", "--filter", "name=^dms-", at=ROOT):
    sys.exit("The development stack runs. First: make stop")
if run("docker", "volume", "ls", "-q", "--filter", "name=^dms_postgres$", at=ROOT):
    run("make", "reset", at=ROOT, input="delete\n")
WORK.mkdir(parents=True)

# The release: version 1.0.0 is what is here; 1.0.1 has another setting in a file that a container only reads when it starts.
run("docker", "run", "-d", "--name", "rehearsal-registry", "-p", "127.0.0.1:5005:5000", REGISTRY_IMAGE, at=ROOT)
until(lambda: answers("http://127.0.0.1:5005/v2/") != "")
for version in ("1.0.0", "1.0.1"):
    run("scripts/release.sh", version, REGISTRY, at=ROOT)


def forget_images():
    """The server has to get them from the registry."""
    for line in run("docker", "images", "--format", "{{.Repository}}:{{.Tag}}", at=ROOT).splitlines():
        if line.startswith(REGISTRY):
            run("docker", "rmi", "--force", line, at=ROOT)


forget_images()
git = lambda *args, at=ORIGIN: run("git", "-c", "user.name=Rehearsal", "-c", "user.email=rehearsal@example.org", "-c", "advice.detachedHead=false", *args, at=at)
ORIGIN.mkdir()
files = run("git", "-c", f"safe.directory={ROOT}", "ls-files", "-z", "--cached", "--others", "--exclude-standard", at=ROOT).split("\0")
for file in filter(None, files):
    if (ROOT / file).is_file():
        (ORIGIN / file).parent.mkdir(parents=True, exist_ok=True)
        shutil.copy2(ROOT / file, ORIGIN / file)
git("init", "-q"), git("add", "-A"), git("commit", "-qm", "1.0.0"), git("tag", "v1.0.0")
sites = ORIGIN / "deployments/proxy/sites"
sites.write_text(sites.read_text().replace("nosniff", "nosniff\n\t\tX-Rehearsal new", 1))
git("commit", "-qam", "1.0.1"), git("tag", "v1.0.1")
run("git", "clone", "-q", "-c", "advice.detachedHead=false", "--branch", "v1.0.0", ORIGIN, SERVER, at=WORK)

# Setting up
production("setup", DOMAIN, "1.0.0")
sys.path.insert(0, str(SERVER / "scripts"))
import stack
from stack import check

r = production("start", ok=False)
check(r.returncode and "DMS_SMTP_HOST" in r.stderr, "without a mail server it does not start", r.stderr[-300:])
r = run("make", "dev", ok=False)
check(r.returncode and "real server" in r.stdout, "nobody starts the development stack here by mistake", r.stdout[-300:])
r = run("scripts/smoke.py", ok=False, env={k: v for k, v in os.environ.items() if k != "DMS_REHEARSAL"})
check(r.returncode and "real server" in r.stderr, "nor a test", r.stderr[-300:])

authority("company"), authority("stranger")
certificate("company", "mail", SMTP)
os.chmod(WORK / "mail.key", 0o644)  # for the user of the test mail server
production("authority", WORK / "company.pem")
run("docker", "run", "-d", "--name", "rehearsal-dns", "--network", "host", CHALLTESTSRV, "-defaultIPv6", "", "-doh", "", "-tlsalpn01", "", "-http01", "", "-https01", "", "-dnsserver", ":8053", at=ROOT)
run("docker", "run", "-d", "--name", "rehearsal-acme", "--network", "host", "-e", "PEBBLE_VA_NOSLEEP=1", "-e", "PEBBLE_WFE_NONCEREJECT=0", PEBBLE, "-dnsserver", "127.0.0.1:8053", at=ROOT)
run("docker", "cp", "rehearsal-acme:/test/certs/pebble.minica.pem", WORK / "pebble.pem", at=ROOT)
production("authority", WORK / "pebble.pem")
acme = ssl.create_default_context(cafile=WORK / "pebble.pem")
(WORK / "internet.pem").write_text(until(lambda: answers("https://localhost:15000/roots/0", acme)))
production("authority", WORK / "internet.pem")
names = http.server.ThreadingHTTPServer(("127.0.0.1", 8056), Names)
threading.Thread(target=names.serve_forever, daemon=True).start()
setting(DMS_IMAGES=f"{REGISTRY}/", DMS_SMTP_HOST=SMTP, DMS_SMTP_PORT=1025, DMS_SMTP_FROM="dms@company.test", DMS_SMTP_USER="dms", DMS_SMTP_PASSWORD="'a$ecret#word'", DMS_POSTGRES_CACHE="1GB", DMS_SIGNATURES_DAYS="0",
        DMS_ACME_PROVIDER="httpreq", DMS_ACME_EMAIL="it@company.test", DMS_ACME_SERVER="https://localhost:14000/dir", DMS_IPV6=str(Path("/proc/sys/net/ipv6").exists()).lower(),
        DMS_BACKUP_URL="https://store:7070/dms-backup", DMS_BACKUP_ACCESS_KEY="backup", DMS_BACKUP_SECRET_KEY=uuid.uuid4().hex)
(SERVER / ".env.dns").write_text("HTTPREQ_ENDPOINT=http://127.0.0.1:8056\nLEGO_CA_CERTIFICATES=/authorities/pebble.pem\nLEGO_DNS_PROPAGATION_WAIT=1s\nLEGO_DNS_RESOLVERS=127.0.0.1:8053\nLEGO_PROFILE=default\n")
os.chmod(SERVER / ".env.dns", 0o600)
r = production("start", ok=False)
check(r.returncode and "no certificate" in r.stderr, "without a certificate it does not start", r.stderr[-300:])
check("uses the new certificate" in production("https"), "the authority gives a certificate for all names")
check("still good" in production("https"), "it is not asked for one every day")
begun = time.time()
production("start")
print(f"      the server started within {time.time() - begun:.0f} seconds, with getting the images", flush=True)
check(REGISTRY in run("docker", "inspect", "-f", "{{.Config.Image}}", "dms-api-1"), "its programs come from the registry")


# Using it, as people do
class Connection(http.client.HTTPSConnection):
    def connect(self):
        self.sock = trust.wrap_socket(socket.create_connection(("127.0.0.1", 443), self.timeout), server_hostname=self.host)


class Handler(urllib.request.HTTPSHandler):
    def https_open(self, request):
        return self.do_open(Connection, request)


def mail_server():
    run("docker", "run", "-d", "--name", "rehearsal-mail", "-p", "127.0.0.1:8025:8025", "-v", f"{WORK}:/work:ro", "-e", "MP_SMTP_AUTH=dms:a$ecret#word", "-e", "MP_SMTP_TLS_CERT=/work/mail.pem", "-e", "MP_SMTP_TLS_KEY=/work/mail.key",
        "-e", "MP_SMTP_REQUIRE_STARTTLS=true", MAILPIT, at=ROOT)
    run("docker", "network", "connect", "--alias", SMTP, "dms_mail", "rehearsal-mail", at=ROOT)
    until(lambda: answers("http://127.0.0.1:8025/api/v1/info"))


def invitation(email):
    def look():
        found = json.loads(answers(f"http://127.0.0.1:8025/api/v1/search?query=to:{email}") or '{"messages": []}')["messages"]
        return found and re.search(r"https?://\S+", json.loads(answers(f"http://127.0.0.1:8025/api/v1/message/{found[0]['ID']}"))["Text"]).group(0)
    return until(look, 20)


trust = ssl.create_default_context(cafile=WORK / "internet.pem")  # a browser knows only the authorities of the internet
stack.WEB, stack.HOST, stack.AUTH, stack.ROOT, stack.invitation = "https", DOMAIN, f"auth.{DOMAIN}", SERVER, invitation
stack.Browser.at, stack.Browser.opener = None, urllib.request.build_opener(urllib.request.ProxyHandler({}), stack.NoRedirect, Handler())
mail_server()
run("scripts/files.sh", "add", "acme", "Acme", "admin@acme.example")
link = invitation("admin@acme.example")
check(link and link.startswith(f"https://auth.{DOMAIN}/"), "the invitation comes through the mail server with a password, with an address in the internet", link)
who = stack.enter("acme", "admin@acme.example")
api = lambda *args: who.api("acme", *args)
strict = who.headers.get("Strict-Transport-Security")
check(strict, "browsers are told to use HTTPS only", dict(who.headers))
request = urllib.request.Request(f"https://acme.{DOMAIN}/api/v1/auth/login", headers={"X-Forwarded-For": "203.0.113.99"})
try:
    first = stack.Browser.opener.open(request, timeout=10)
except urllib.error.HTTPError as e:
    first = e
cookies = first.headers.get_all("Set-Cookie") or []
check(cookies and all("secure" in c.lower() and "httponly" in c.lower() for c in cookies), "cookies are only sent with encryption", cookies)
keys = run("docker", "compose", "exec", "-T", "valkey", "valkey-cli", "--scan", "--pattern", "limit:*")
check(keys and "203.0.113" not in keys, "nobody can pretend to come from another address", keys)


def upload(name):
    content = f"{name} {uuid.uuid4()}\n".encode() * 3000
    u = api("POST", "/uploads", {"name": f"{name}.txt", "size": len(content)}, {"Idempotency-Key": str(uuid.uuid4())})[1]
    api("POST", "/documents", {"upload_id": u["id"]})
    who.open(f"https://acme.{DOMAIN}/api/v1/uploads/{u['id']}/content", content, {"Content-Type": "application/octet-stream"}, "PUT")
    stored = until(lambda: (s := api("GET", f"/uploads/{u['id']}")[1]).get("state") == "stored" and s, 90)
    check(stored, f"a file is stored: {name}", api("GET", f"/uploads/{u['id']}"))
    return stored["document_id"], content


def loads(document, content):
    who.open(f"https://acme.{DOMAIN}/api/v1/documents/{document}/content")
    return who.code == 200 and who.raw == content


documents = [upload("first")]
run("scripts/backup.sh", "store")
run("scripts/backup.sh", "keys", WORK / "recovery.env")
run("scripts/backup.sh", "run"), run("scripts/backup.sh", "note")

# What scripts/production.sh check says. A test computer cannot have everything right.
if SYSTEMD:
    production("timers")
    run("systemctl", "start", "dms-note.service", "dms-https.service")
    check(run("systemctl", "show", "-p", "Result", "--value", "dms-note.service", "dms-https.service").split() == ["success", "success"], "the server does its work by itself")
    check(until(lambda: run("systemctl", "show", "-p", "ExecMainExitTimestampMonotonic", "--value", "dms-storage.service") != "0", 90) and run("systemctl", "show", "-p", "Result", "--value", "dms-storage.service") == "success", "also starting storage")
else:
    (WORK / "units").mkdir()
    for file in (SERVER / "deployments/production/systemd").glob("*"):
        (WORK / "units" / file.name).write_text(file.read_text().replace("@FOLDER@", str(SERVER)))
    said = run("systemd-analyze", "verify", *(WORK / "units").glob("*"), ok=False).stderr
    check(not [line for line in said.splitlines() if "dms" in line], "systemd understands the units", said)
state = lambda: json.loads(stack.Browser().open(f"https://platform.{DOMAIN}/api/v1/system/status").body).get("status")
check(until(lambda: state() == "ok", 120), "after some minutes nothing is wrong", state())
said = production("check", "127.0.0.1", ok=False).stdout
wrong = set(re.findall(r"^WRONG  (.*)", said, re.M))
possible = {"backups are at another place", "logs cannot fill the disk", "the clock is right"} | (set() if SYSTEMD else {"backups, certificate and storage run by themselves"})
wrong = {w for w in wrong if not re.match(r"\d+ GB (of memory|free)", w)}
check("backups are at another place" in wrong and wrong <= possible and "ok   all programs run" in said, "the check finds what is wrong, and nothing else", said)

# A certificate that somebody brings
certificate("company", "own", DOMAIN, f"*.{DOMAIN}")
certificate("company", "other", DOMAIN)


def served():
    c = ssl.create_default_context()
    c.check_hostname, c.verify_mode = False, ssl.CERT_NONE
    with socket.create_connection(("127.0.0.1", 443), 5) as s, c.wrap_socket(s, server_hostname=f"acme.{DOMAIN}") as t:
        return t.getpeercert(True)


before = served()
r = production("https", WORK / "own.pem", WORK / "other.key", ok=False)
check(r.returncode and "Nothing was changed" in r.stderr and served() == before, "a key for another certificate is refused", r.stderr[-300:])
production("https", WORK / "own.pem", WORK / "own.key")
check(served() == ssl.PEM_cert_to_DER_cert((WORK / "own.pem").read_text().strip()), "a certificate of the company is used at once")
trust.load_verify_locations(WORK / "company.pem")
documents.append(upload("with the certificate of the company"))

# Another version, and back
header = lambda: who.open(f"https://acme.{DOMAIN}/api/v1/me").headers.get("X-Rehearsal")
for version, new in (("1.0.1", "new"), ("1.0.0", None)):
    begun = time.time()
    production("update", version)
    print(f"      version {version} after {time.time() - begun:.0f} seconds", flush=True)
    check(run("docker", "inspect", "-f", "{{.Config.Image}}", "dms-api-1").endswith(f":{version}") and header() == new, f"version {version} runs, with its settings", header())
    check(who.me("acme")[0] == 200 and all(loads(*d) for d in documents), "people are signed in, and all documents are there")
    documents.append(upload(f"in version {version}"))

# After a reboot
if command := os.environ.get("DMS_RESTART_DOCKER"):
    run("sh", "-c", command, at=ROOT)
    until(lambda: run("docker", "ps", "-q", ok=False).returncode == 0)
    production("start")
    check(who.me("acme")[0] == 200 and all(loads(*d) for d in documents), "after a reboot everything is there")

# The server is lost
run("scripts/backup.sh", "run")
r = run("make", "reset", ok=False, input="delete\n")
check(r.returncode and who.me("acme")[0] == 200, "the word for deleting is another one than in development", r.stdout[-300:])
run("docker", "network", "disconnect", "dms_mail", "rehearsal-mail", at=ROOT)
if SYSTEMD:
    run("systemctl", "disable", "--now", "dms.service", *(f"dms-{t}.timer" for t in ("storage", "backup", "note", "https", "compare")))
    for file in (SERVER / "deployments/production/systemd").glob("*"):
        (Path("/etc/systemd/system") / file.name).unlink()
    run("systemctl", "daemon-reload")
run("make", "reset", input=f"{DOMAIN}\n")
for name in (".env", ".env.dns"):
    (SERVER / name).unlink()
shutil.rmtree(SERVER / ".tenants", ignore_errors=True), shutil.rmtree(SERVER / ".https")
run("docker", "start", "rehearsal-registry", at=ROOT)
until(lambda: answers("http://127.0.0.1:5005/v2/") != "")
forget_images()
check(run("scripts/backup.sh", "list", WORK / "recovery.env"), "the recovery file shows the backups where nothing else is")
begun = time.time()
run("scripts/backup.sh", "restore", WORK / "recovery.env")
print(f"      restored within {time.time() - begun:.0f} seconds", flush=True)
who = stack.Browser()
who.login("acme", "admin@acme.example", stack.PASSWORD)
check(who.me("acme")[0] == 200 and all(loads(*d) for d in documents), "restored on an empty server, with its certificate", who.body[:300])
check((SERVER / ".env.dns").exists(), "it can renew the certificate too")

if not stack.failed:
    clean()
sys.exit(stack.failed)
