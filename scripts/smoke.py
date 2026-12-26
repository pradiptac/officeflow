#!/usr/bin/env python3
"""Checks the running development stack from outside and stops services to see what happens.

Usage: make smoke      (needs a running stack: make dev)
Exit code is the number of failed checks. Stopped services are started again.
"""
import csv, hashlib, hmac, html, io, json, os, re, socket, struct, subprocess, sys, time, uuid
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BASE, HOST, AUTH = "http://127.0.0.1:8080", "localhost:8080", "auth.localhost:8080"
MAIL = "mail.localhost:8080"
SERVICES = {"api", "web", "proxy", "postgres", "valkey", "solr", "keycloak", "s3", "mail", "worker", "clamav", "reader", "platform", "platform-web", "provisioner"}
OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}))
failed = 0

# Runs in the web image, inside the private file network. Keys come from stdin.
S3_CHECK = r"""
import { createHash, createHmac } from "node:crypto";
const { keys } = JSON.parse(await new Response(process.stdin).text());
const hash = (v) => createHash("sha256").update(v).digest("hex"), mac = (k, v) => createHmac("sha256", k).update(v).digest();
async function call(user, bucket, name = "", method = "GET", body = "") { // AWS signature, version 4
  const time = new Date().toISOString().replace(/[-:]|\.\d+/g, ""), day = time.slice(0, 8), scope = `${day}/us-east-1/s3/aws4_request`;
  const head = { host: "s3:7070", "x-amz-content-sha256": hash(body), "x-amz-date": time }, names = Object.keys(head).join(";");
  const request = [method, `/${bucket}/${name}`, "", ...Object.entries(head).map((h) => h.join(":")), "", names, hash(body)].join("\n");
  const key = [day, "us-east-1", "s3", "aws4_request"].reduce(mac, "AWS4" + keys[user]);
  const signature = mac(key, ["AWS4-HMAC-SHA256", time, scope, hash(request)].join("\n")).toString("hex");
  const r = await fetch(`http://s3:7070/${bucket}/${name}`, { method, body: body || undefined, headers: { ...head,
    Authorization: `AWS4-HMAC-SHA256 Credential=${user}/${scope}, SignedHeaders=${names}, Signature=${signature}` } });
  return r.status;
}
const [a, b] = Object.keys(keys);
console.log(JSON.stringify({ own: await call(a, a), other: await call(a, b), write: await call(a, b, "smoke", "PUT", "x") }));
"""


def check(ok, name, detail=""):
    global failed
    failed += not ok
    print(f"{'PASS' if ok else 'FAIL'}  {name}" + (f"  [{detail}]" if not ok else ""), flush=True)


def compose(*args, **kw):
    return subprocess.run(["docker", "compose", *args], cwd=ROOT, check=True, capture_output=True, text=True, **kw).stdout


def http(path, host=HOST, data=None):
    body = urllib.parse.urlencode(data).encode() if data else None
    try:
        with OPENER.open(urllib.request.Request(BASE + path, data=body, headers={"Host": host}), timeout=10) as r:
            return r.status, r.read().decode(), r.headers
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode(), e.headers
    except OSError as e:
        return 0, str(e), {}


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


class Browser:
    """Follows redirects and forms between our website and Keycloak, with cookies per host."""
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect)

    def __init__(self):
        self.cookies, self.url, self.body, self.code, self.headers = {}, "", "", 0, {}

    def open(self, url, data=None, headers={}, method=None):
        for _ in range(12):
            url = urllib.parse.urljoin(self.url, url)
            u = urllib.parse.urlsplit(url)
            jar = self.cookies.setdefault(u.netloc, {})
            req = urllib.request.Request(BASE + (u.path or "/") + ("?" + u.query if u.query else ""),
                                         data=None if data is None else data if isinstance(data, bytes) else (data if isinstance(data, str) else urllib.parse.urlencode(data)).encode(), method=method,
                                         headers={"Host": u.netloc, "Cookie": "; ".join(f"{k}={v}" for k, v in jar.items()), **dict(headers)})
            try:
                answer = self.opener.open(req, timeout=20)
            except urllib.error.HTTPError as e:
                answer = e
            with answer:
                self.url, self.code, self.headers, self.raw = url, answer.status, answer.headers, answer.read()
                self.body = self.raw.decode(errors="replace")
            for line in self.headers.get_all("Set-Cookie") or []:
                name, _, value = line.split(";")[0].partition("=")
                if "max-age=0" in line.lower() or not value:
                    jar.pop(name, None)
                else:
                    jar[name] = value
            if self.code not in (301, 302, 303, 307):
                return self
            url, data, method = self.headers["Location"], None, None
        raise RuntimeError("too many redirects")

    def submit(self, **fields):
        form = re.search(r'<form[^>]*action="([^"]+)"', self.body)
        return self.open(html.unescape(form.group(1)), fields) if form else self

    def login(self, tenant, email, password):
        self.open(f"http://{tenant}.{HOST}/api/v1/auth/login")
        if self.url.startswith(f"http://{AUTH}/"):  # otherwise Keycloak still knows this browser
            self.submit(username=email, password=password)
        return self

    def api(self, tenant, method, path, data=None, headers={}):
        self.open(f"http://{tenant}.{HOST}/api/v1{path}", data if data is None or isinstance(data, bytes) else json.dumps(data),
                  {"Content-Type": "application/json", **headers}, method)
        return self.code, json.loads(self.body or "{}")

    def me(self, tenant):
        return self.api(tenant, "GET", "/me")


def tenantctl(*args, ok=True):
    r = subprocess.run(["docker", "compose", "run", "--rm", "-T", "tenantctl", *args], cwd=ROOT, capture_output=True, text=True)
    if ok and r.returncode:
        raise RuntimeError(r.stderr[-600:])
    return r.returncode


def invitation(email):
    """The link in the newest mail to this address."""
    for _ in range(40):
        found = json.loads(http("/api/v1/search?query=" + urllib.parse.quote(f'to:"{email}"'), MAIL)[1])["messages"]
        if found:
            text = json.loads(http(f"/api/v1/message/{found[0]['ID']}", MAIL)[1])["Text"]
            return re.search(r"http://\S+", text).group(0)
        time.sleep(0.25)
    return None


def status():
    code, body, _ = http("/api/v1/system/status")
    return json.loads(body)["status"] if code == 200 else code


def wait(want, seconds=25):
    end = time.time() + seconds
    while (got := status()) != want and time.time() < end:
        time.sleep(0.3)
    return got


env = dict(line.split("=", 1) for line in (ROOT / ".env").read_text().splitlines() if "=" in line)

sql = lambda q: compose("exec", "-T", "postgres", "psql", "-U", "postgres", "-d", "dms", "-Atc", q).strip()
print("## Services")
running = {c["Service"]: c for c in map(json.loads, compose("ps", "--format", "json").splitlines())}
check(set(running) == SERVICES, "all services run", SERVICES ^ set(running))
check(all(c["Health"] == "healthy" for c in running.values()), "all services are healthy",
      {k: c["Health"] for k, c in running.items() if c["Health"] != "healthy"})
published = {(s, p["URL"]) for s, c in running.items() for p in c["Publishers"] or [] if p["PublishedPort"]}
files = [json.loads(subprocess.run(["docker", "compose", "-p", f"dms-files-{t}", "ps", "--format", "json"], check=True, capture_output=True, text=True, cwd="/").stdout) for t in ("dev", "demo")]
check(all(f["Health"] == "healthy" and not any(p["PublishedPort"] for p in f["Publishers"] or []) for f in files), "dev and demo have their own OpenCloud, which is not published", [f["State"] for f in files])
check(published == {("proxy", "127.0.0.1")}, "only the proxy is published, and only on this computer", published)

print("\n## API and website")
check(wait("ok") == "ok", "the API reports ok")
code, body, headers = http("/")
check(code == 200 and "All systems are running" in body, "the website shows the state", code)
check(headers.get("X-Content-Type-Options") == "nosniff" and headers.get("X-Frame-Options") == "DENY", "security headers are set")
code, body, headers = http("/api/v1/nothing")
error = json.loads(body).get("error", {})
check((code, error.get("code")) == (404, "NOT_FOUND"), "unknown API paths get the standard error", body)
check(error.get("request_id") and error["request_id"] == headers["X-Request-ID"], "errors carry the request ID")
check(http("/api/readyz")[0] == 404 and http("/readyz")[0] == 404, "internal health details are not public")

print("\n## Separation")
probe = "const net=require('net');const s=net.connect({0},{1!r});s.setTimeout(2000);" \
        "s.on('connect',()=>{{console.log('open');process.exit()}});" \
        "for(const e of ['error','timeout'])s.on(e,()=>{{console.log('closed');process.exit()}})"
reach = lambda host, port, site="web": compose("exec", "-T", site, "node", "-e", probe.format(port, host)).strip()
check(reach("api", 8080) == "open", "the website reaches the API")
for host, port in (("postgres", 5432), ("opencloud-dev", 9200), ("s3", 7070), ("solr", 8983), ("clamav", 3310)):
    check(reach(host, port) == "closed", f"the website does not reach {host}")

check(reach("platform", 8080, "platform-web") == "open", "the administration has its own website, which reaches its API")
for site, host, port in (("web", "platform", 8080), ("platform-web", "api", 8080), ("platform-web", "postgres", 5432), ("platform-web", "keycloak", 8080), ("platform-web", "provisioner", 8081)):
    check(reach(host, port, site) == "closed", f"{site} does not reach {host}")

print("\n## Sign-in and tenants")
PASSWORD = "Smoke-" + hashlib.sha256(env["DMS_SECRET"].encode()).hexdigest()[:20]


def enter(tenant, email):
    """Signs in; the first time through the invitation in the mail."""
    b = Browser()
    b.login(tenant, email, PASSWORD)
    if 'name="password"' in b.body:
        link = invitation(email)
        invited = Browser().open(link)
        proceed = re.search(r'<a[^>]*href="([^"]+)"', invited.body[invited.body.find("kc-info-message"):])
        invited.open(html.unescape(proceed.group(1)))
        invited.submit(**{"password-new": PASSWORD, "password-confirm": PASSWORD})
        b.login(tenant, email, PASSWORD)
    if 'name="firstName"' in b.body:  # Keycloak asks once
        b.submit(firstName="Ada", lastName="Smoke", email="somebody@else.example")
        check(b.url.startswith(f"http://{AUTH}/"), "nobody can take another email address", b.url)
        b.submit(firstName="Ada", lastName="Smoke", email=email)
    code, me = b.me(tenant)
    check(code == 200 and me["user"]["email"] == email and me["user"]["name"] == "Ada Smoke" and me["tenant"]["slug"] == tenant,
          f"{email} signs in", (code, me))
    return b


people = {}
for tenant in ("smoke-a", "smoke-b"):
    email = f"admin@{tenant}.example"
    tenantctl("activate", tenant, ok=False)  # suspended by an earlier run
    tenantctl("create", tenant, f"Company {tenant}", email)
    people[tenant] = enter(tenant, email)
a, b = people["smoke-a"], people["smoke-b"]
a.open(f"http://smoke-a.{HOST}/")
check("You are signed in as" in a.body and "admin@smoke-a.example" in a.body, "the website knows the user")
policy, nonces = a.headers.get("Content-Security-Policy", ""), set(re.findall(r'nonce="([^"]+)"', a.body))
check(len(nonces) == 1 and f"'nonce-{[*nonces][0]}'" in policy and "'unsafe" not in policy, "the website allows only its own scripts", policy)
code, out = a.api("smoke-a", "POST", "/users/invitations", {"email": "user@smoke-a.example"})
check(code == 201 or out["error"]["code"] in ("USER_EXISTS", "TOO_MANY_INVITATIONS"), "the administrator invites a person", (code, out))
people["user"] = user = enter("smoke-a", "user@smoke-a.example")
check(user.api("smoke-a", "POST", "/groups", {"name": "Mine"})[0] == 403, "the new person has no rights to change anything")
name = f"Department {time.time_ns()}"
code, department = a.api("smoke-a", "POST", "/departments", {"name": name})
check(code == 201 and name in str(user.api("smoke-a", "GET", "/departments")[1]), "a new department is visible to colleagues", code)
check(name not in str(b.api("smoke-b", "GET", "/departments")[1]) and b.api("smoke-b", "DELETE", f"/departments/{department.get('id')}")[0] == 404,
      "but not to another tenant")
check(a.api("smoke-a", "DELETE", f"/departments/{department.get('id')}")[0] == 204, "the department is deleted")
check("Sign in to your documents" in http("/", f"smoke-a.{HOST}")[1], "others see the sign-in page")
check(http("/api/v1/auth/login", f"nobody.{HOST}")[0] == 404, "an unknown tenant has no login")
thief = Browser()
thief.cookies[f"smoke-b.{HOST}"] = dict(a.cookies[f"smoke-a.{HOST}"])
check(thief.me("smoke-b")[0] == 401, "a session of one tenant is worthless at another")
check(Browser().login("smoke-b", "admin@smoke-a.example", PASSWORD).url.startswith(f"http://{AUTH}/realms/smoke-b/"), "an account of one tenant cannot log in to another")
a.open(f"http://smoke-a.{HOST}/api/v1/auth/logout", {}, {"Sec-Fetch-Site": "same-site"})
check(a.code == 403 and a.me("smoke-a")[0] == 200, "another website cannot log the user out", a.code)
old = dict(a.cookies[f"smoke-a.{HOST}"])
a.open(f"http://smoke-a.{HOST}/api/v1/auth/logout", {})
thief.cookies[f"smoke-a.{HOST}"] = old
check(a.code == 200 and thief.me("smoke-a")[0] == 401, "after logout the old session is dead", a.code)
a.open(f"http://smoke-a.{HOST}/api/v1/auth/login")
check(a.url.startswith(f"http://{AUTH}/"), "after logout Keycloak asks for the password again", a.url)
a.login("smoke-a", "admin@smoke-a.example", PASSWORD)
tenantctl("suspend", "smoke-b")
check(b.me("smoke-b")[0] == 404, "a suspended tenant is locked at once")
tenantctl("activate", "smoke-b")
check(b.me("smoke-b")[0] == 401, "after the suspension everybody logs in again")

print("\n## Administration of the platform")
OPERATOR = "olga@host.example"


def code_of(secret, ahead=0):
    """The six digits that an app shows for this secret. Each is accepted once, so the next login needs the following one."""
    mac = hmac.new(secret.encode(), struct.pack(">Q", int(time.time() // 30) + ahead), hashlib.sha1).digest()
    at = mac[-1] & 15
    return f"{(struct.unpack('>I', mac[at:at + 4])[0] & 0x7FFFFFFF) % 10**6:06}"


tenantctl("operator-add", OPERATOR)
tenantctl("operator-reset", OPERATOR)  # an earlier run knows the second factor, this one does not
invited = Browser().open(invitation(OPERATOR))
proceed = re.search(r'<a[^>]*href="([^"]+)"', invited.body[invited.body.find("kc-info-message"):])
invited.open(html.unescape(proceed.group(1)))
factor = re.search(r'name="totpSecret" value="([^"]+)"', invited.body)
check(factor is not None, "an operator needs an app for a second factor", invited.url)
factor = factor.group(1)
invited.submit(totp=code_of(factor), totpSecret=factor, userLabel="smoke")
invited.submit(**{"password-new": PASSWORD, "password-confirm": PASSWORD})
people["operator"] = olga = Browser().login("platform", OPERATOR, PASSWORD)
check('name="otp"' in olga.body and olga.api("platform", "GET", "/platform/me")[0] == 401, "the password alone is not enough")
olga.login("platform", OPERATOR, PASSWORD)
olga.submit(otp=code_of(factor, 1))
if 'name="firstName"' in olga.body:
    olga.submit(firstName="Olga", lastName="Smoke", email=OPERATOR)
code, me = olga.api("platform", "GET", "/platform/me")
check((code, me.get("email"), me.get("name")) == (200, OPERATOR, "Olga Smoke"), "the operator signs in", (code, me))
olga.open(f"http://platform.{HOST}/")
check(olga.url.endswith("/platform/overview") and "What needs attention" in olga.body, "and sees the overview", olga.url)
check(http("/realms/platform/account/", AUTH)[0] in (400, 403, 404), "Keycloak has no page where an operator could remove the second factor")
check(olga.open(f"http://platform.{HOST}/documents").code == 404 and http("/platform", f"smoke-a.{HOST}")[0] == 404 and http("/platform/tenants")[0] == 404,
      "neither website has the pages of the other")
check(Browser().login("platform", "admin@smoke-a.example", PASSWORD).url.startswith(f"http://{AUTH}/realms/platform/"), "an administrator of a tenant cannot log in there")
thief.cookies[f"platform.{HOST}"] = dict(a.cookies[f"smoke-a.{HOST}"])
thief.cookies[f"smoke-a.{HOST}"] = dict(olga.cookies[f"platform.{HOST}"])
check(thief.api("platform", "GET", "/platform/tenants")[0] == 401 and thief.me("smoke-a")[0] == 401, "the sessions are worthless at the other place")
check(a.api("smoke-a", "GET", "/platform/tenants")[0] == 404 and olga.api("platform", "GET", "/documents")[0] == 404, "neither program has the API of the other")
b.login("smoke-b", "admin@smoke-b.example", PASSWORD)
found_b = next((t for t in olga.api("platform", "GET", "/platform/tenants?q=smoke-b")[1]["tenants"]), {})
of_b = f"/platform/tenants/{found_b.get('id')}"
check(b.me("smoke-b")[0] == 200 and olga.api("platform", "POST", of_b + "/suspend", {"reason": "Smoke test"})[0] == 200 and b.me("smoke-b")[0] == 404,
      "an operator suspends a tenant, and everybody is out at once")
check(http("/api/v1/auth/login", f"smoke-b.{HOST}")[0] == 404 and "not in use at the moment" in http("/", f"smoke-b.{HOST}")[1] and "suspended" not in http("/", f"smoke-b.{HOST}")[1].lower(),
      "the website does not tell strangers that it is suspended")
check(olga.api("platform", "GET", of_b)[1]["suspension"]["reason"] == "Smoke test" and olga.api("platform", "POST", of_b + "/activate", {"reason": "Done"})[0] == 200, "the operator ends it")
b.login("smoke-b", "admin@smoke-b.example", PASSWORD)
seen = json.dumps(b.api("smoke-b", "GET", "/audit-events?limit=20")[1])
check("tenant.suspended" in seen and "Smoke test" not in seen and OPERATOR not in seen and "Olga" not in seen, "the tenant sees the suspension, but not the reason or by whom", seen[:400])

NEW = f"smoke-{int(time.time()):x}"  # a tenant can be ordered only once
PLAN = {"name": f"Plan of {NEW}", "quota_gb": 3, "max_file_mb": 20, "most_people": 1}
code, answer = olga.api("platform", "POST", "/platform/plans", PLAN)
plan = next((p for p in answer.get("plans", []) if p["name"] == PLAN["name"]), {})
code, ordered = olga.api("platform", "POST", "/platform/tenants", {"slug": NEW, "name": "Ordered", "admin_email": f"admin@{NEW}.example", "plan_id": plan.get("id")})
of_new = f"/platform/tenants/{ordered.get('id')}"
check((code, ordered.get("status")) == (201, "provisioning") and olga.api("platform", "POST", "/platform/tenants", {"slug": NEW, "name": "x", "admin_email": "x@x.example", "quota_gb": 1, "max_file_mb": 1})[0] == 409,
      "an operator orders a tenant on the website, once", (code, ordered))


def setup(wanted, seconds=60):
    """Waits until setting up has come this far."""
    end = time.time() + seconds
    while not wanted(t := olga.api("platform", "GET", of_new)[1]) and time.time() < end:
        time.sleep(0.5)
    return wanted(t), t


ok, state = setup(lambda t: t["setup"]["todo"] == ["storage", "administrator"] and t["setup"]["problem"].startswith("No answer from the file storage"))
check(ok and http("/api/v1/auth/login", f"{NEW}.{HOST}")[0] == 404, "it waits for its file storage, and nobody can log in yet", state)
subprocess.run(["scripts/files.sh", "pending"], cwd=ROOT, check=True, capture_output=True)
check(olga.api("platform", "POST", of_new + "/setup/continue", {})[0] == 200, "the operator does not have to wait for the next try")
ok, state = setup(lambda t: t["status"] == "active" and t["setup"]["todo"] == [], 120)
check(ok and (state["quota_gb"], state["max_file_mb"], state["setup"]["problem"]) == (3, 20, ""), "then it is ready, with the limits of its plan", state)
n = enter(NEW, f"admin@{NEW}.example")
seen = json.dumps(n.api(NEW, "GET", "/audit-events?limit=20")[1])
check(n.api(NEW, "GET", "/users")[0] == 200 and "tenant.created" in seen and "files.connected" in seen and "Olga" not in seen, "the first administrator can begin", seen[:400])
second = {"email": f"second@{NEW}.example"}
check(n.api(NEW, "POST", "/users/invitations", second)[1].get("error", {}).get("code") == "PEOPLE_LIMIT", "nobody can invite more people than the plan allows")
check(olga.api("platform", "PUT", f"/platform/plans/{plan.get('id')}", {**PLAN, "most_people": 2, "offered": True})[0] == 200 and n.api(NEW, "POST", "/users/invitations", second)[0] == 201,
      "a change of the plan counts at once")
check(olga.api("platform", "PATCH", of_new, {"name": "Renamed & Co"})[0] == 200 and setup(lambda t: t["setup"]["todo"] == [])[0] and "Renamed &amp; Co" in Browser().open(f"http://{NEW}.{HOST}/api/v1/auth/login").body,
      "a new name reaches the login page")
code, health = olga.api("platform", "GET", "/platform/health")
check(code == 200 and [p["name"] for p in health["programs"]] == ["api", "worker", "provisioner", "platform"] and all(p["status"] == "ok" and p["services"] and all(p["services"].values()) for p in health["programs"]),
      "all programs give signs of life", health)
check("@" not in json.dumps(health["problems"]), "problems name nobody", health["problems"])
month = time.strftime("%Y-%m", time.gmtime())
end, used = time.time() + 90, []
while not used and time.time() < end:
    time.sleep(1)
    table = olga.open(f"http://platform.{HOST}/api/v1/platform/usage/export?month={month}").body.lstrip("\ufeff")
    used = [r for r in csv.DictReader(io.StringIO(table)) if r["short_name"] == NEW and r["people"] == "2"]
check(used and used[-1]["plan"] == PLAN["name"], "the use of the day is noted, with the plan", used)
r = subprocess.run(["docker", "compose", "run", "--rm", "-T", "tenantctl", "usage", month], cwd=ROOT, capture_output=True, text=True)
check(list(csv.DictReader(io.StringIO(r.stdout)))[0].keys() == used[-1].keys() and NEW in r.stdout, "the command for other systems gives the same table", r.stdout[:200])
tenantctl("subscribe", NEW, PLAN["name"], "2020-01-31")
check({"tenant_name": "Renamed & Co", "kind": "subscription_ended"}.items() <= next((x for x in olga.api("platform", "GET", "/platform/overview")[1]["notices"] if x["tenant_id"] == ordered.get("id")), {}).items(),
      "the overview tells that a subscription has ended")
check(n.api(NEW, "GET", "/users")[0] == 200, "and nothing happens by itself")
tenantctl("operator-remove", OPERATOR)
check(olga.api("platform", "GET", "/platform/me")[0] == 401, "a removed operator is out at once")

print("\n## Files")
keys = {f"tenant-{f.stem}": f.read_text().strip().partition("=")[2] for f in sorted((ROOT / ".tenants").glob("*.env"))}
r = subprocess.run(["docker", "run", "--rm", "-i", "--network", "dms_files", "dms-web:dev", "node", "--input-type=module", "-e", S3_CHECK],
                   input=json.dumps({"keys": keys}), capture_output=True, text=True, timeout=60)
got = json.loads(r.stdout or "{}")
check(got == {"own": 200, "other": 403, "write": 403}, "the S3 key of a tenant opens only its own bucket", got or r.stderr[-400:])

subprocess.run(["scripts/files.sh", "add", "smoke-a", "Company smoke-a", "admin@smoke-a.example"], cwd=ROOT, check=True, capture_output=True)
docker = lambda *args: subprocess.run(["docker", *args], check=True, capture_output=True)
FILES = "dms-files-smoke-a-opencloud-1"
MARK = f"smoke-{uuid.uuid4()}"  # part of every file name
sent = {}  # content by upload ID


def announce(content, name="file.bin"):
    code, upload = a.api("smoke-a", "POST", "/uploads", {"name": f"{MARK} {name}", "size": len(content)}, {"Idempotency-Key": str(uuid.uuid4())})
    if code != 201:
        raise RuntimeError((code, upload))
    sent[upload["id"]] = content
    code, out = a.api("smoke-a", "POST", "/documents", {"upload_id": upload["id"]})
    if (code, out) != (202, {"document": None}):
        raise RuntimeError((code, out))
    return upload["id"]


def put(upload):
    return a.api("smoke-a", "PUT", f"/uploads/{upload}/content", sent[upload])[0]


def upload(content, name="file.bin"):
    new = announce(content, name)
    code = put(new)
    check(code == 202, "a file is accepted", code)
    return new


def settle(upload, seconds=30):
    """Waits until the worker is done with it."""
    end = time.time() + seconds
    while (u := a.api("smoke-a", "GET", f"/uploads/{upload}")[1])["state"] == "checking" and time.time() < end:
        time.sleep(0.3)
    return u


def load(u, who=a, tenant="smoke-a"):
    who.open(f"http://{tenant}.{HOST}/api/v1/documents/{u['document_id']}/content")
    return who.code, who.raw


def same(u):
    return u["state"] == "stored" and load(u) == (200, sent[u["id"]])


first = settle(upload(os.urandom(8 << 20), "Bericht „ä“.pdf"))
check(same(first), "it is checked, stored, registered as a document and comes back unchanged", first)
check(a.headers["Content-Disposition"].startswith("attachment") and "sandbox" in a.headers["Content-Security-Policy"], "the browser saves it and never shows it as a page", dict(a.headers))
check(user.api("smoke-a", "POST", "/uploads", {"name": "x", "size": 1}, {"Idempotency-Key": "x"})[0] == 403, "without the permission nobody uploads")
b.login("smoke-b", "admin@smoke-b.example", PASSWORD)
check(load(first, user)[0] == 404 and user.api("smoke-a", "GET", f"/uploads/{first['id']}")[0] == 404, "a colleague cannot load the file")
check(b.me("smoke-b")[0] == 200 and load(first, b, "smoke-b")[0] == 404 and b.api("smoke-b", "GET", f"/uploads/{first['id']}")[0] == 404, "another tenant cannot load it")
bad = settle(upload(b"X5O!P%@AP[4\\PZX54(P^)7CC)7}$" + b"EICAR-STANDARD-ANTIVIRUS-TEST-FILE!$H+H*", "virus.txt"))
check(bad["state"] == "infected" and bad["reason"] and bad["file_id"] is None and bad["document_id"] is None, "a file with the test virus is refused and becomes no document", bad)

print("\n## Documents")
get = lambda who, path, tenant="smoke-a": who.api(tenant, "GET", f"/documents{path}")
here = f"/{first['document_id']}"
code, doc = get(a, here)
check(code == 200 and re.fullmatch(rf"SMOKE-A/GEN/{time.gmtime().tm_year}/\d{{6}}", doc["number"]) and doc["title"] == f"{MARK} Bericht „ä“", "a document has a number and a title", doc)
name = f"Sales {time.time_ns()}"
department = a.api("smoke-a", "POST", "/departments", {"name": name, "code": "SAL"})[1]["id"]
check(a.api("smoke-a", "PATCH", f"/documents{here}", {"revision": doc["revision"], "department_id": department})[0] == 204 and get(user, here)[0] == 404, "somebody outside the department does not see it")
me = user.me("smoke-a")[1]["user"]["id"]
a.api("smoke-a", "POST", f"/departments/{department}/members", {"user_id": me})
check(get(user, here)[0] == 200 and [d["id"] for d in get(user, f"?department={department}")[1]["documents"]] == [first["document_id"]] and same(first) and load(first, user)[0] == 200,
      "a member of the department sees and loads it")
check(user.api("smoke-a", "DELETE", f"/documents{here}")[0] == 403 and get(b, here, "smoke-b")[0] == 404, "but cannot delete it, and another tenant finds nothing")
second = a.api("smoke-a", "POST", "/uploads", {"name": f"{MARK} v2.pdf", "size": 6}, {"Idempotency-Key": str(uuid.uuid4())})[1]["id"]
sent[second] = b"second"
code = a.api("smoke-a", "POST", f"/documents{here}/versions", {"upload_id": second, "comment": "corrected"})[0]
put(second)
second = settle(second)
versions = get(user, f"{here}/versions")[1]["versions"]
check(code == 202 and same(second) and second["document_id"] == first["document_id"] and [v["number"] for v in versions] == [2, 1], "a new version keeps the old one", versions)
a.open(f"http://smoke-a.{HOST}/api/v1/documents{here}/versions/1/content")
check(a.raw == sent[first["id"]], "the first version is unchanged")
check(a.api("smoke-a", "DELETE", f"/documents{here}")[0] == 204 and get(user, here)[0] == 404 and load(first)[0] == 409, "in the trash nobody can load it")
check(a.api("smoke-a", "POST", f"/documents{here}/restore")[0] == 204 and load(first, user) == (200, b"second"), "and restored it is back")
a.api("smoke-a", "PATCH", f"/documents{here}", {"revision": get(a, here)[1]["revision"], "department_id": None})
apart = get(user, here)[0]
shared = a.api("smoke-a", "POST", f"/documents{here}/shares", {"user_id": me})[0]
check((apart, shared, load(first, user)) == (404, 204, (200, b"second")) and get(user, "?shared=with_me")[1]["documents"][0]["id"] == first["document_id"],
      "somebody it is shared with finds and loads it", (apart, shared))
share = get(a, f"{here}/shares")[1]["shares"][0]["id"]
check(a.api("smoke-a", "DELETE", f"/documents{here}/shares/{share}")[0] == 204 and get(user, here)[0] == 404 and load(first, user)[0] == 404, "and no longer when the sharing stops")

print("\n## Templates and tags")
key = str(time.time_ns())
kind = a.api("smoke-a", "POST", "/document-templates", {"name": f"Invoice {key}", "code": "INV"})[1]
fields = [{"key": "amount", "label": "Amount", "type": "currency", "currency": "EUR", "decimals": 2, "required": True}]
publish = lambda revision, fields: (a.api("smoke-a", "PATCH", f"/document-templates/{kind['id']}", {"revision": revision, "draft": {"fields": fields}})[0],
                                    a.api("smoke-a", "POST", f"/document-templates/{kind['id']}/publish", {"revision": revision + 1})[1])
check(publish(1, fields) == (204, {"version": 1}) and kind["id"] in str(user.api("smoke-a", "GET", "/document-templates")[1])
      and user.api("smoke-a", "POST", "/document-templates", {"name": "x"})[0] == 403, "an administrator publishes a template that everybody can use")
word = a.api("smoke-a", "POST", "/tags", {"name": f"Bill {key}", "synonyms": [f"Receipt {key}"]})[1]["id"]
check([t["id"] for t in user.api("smoke-a", "GET", "/tags/suggestions?" + urllib.parse.urlencode({"q": f"receipt {key}"}))[1]["tags"]] == [word], "a synonym finds the tag")
ticket = a.api("smoke-a", "POST", "/uploads", {"name": "bill.pdf", "size": 4}, {"Idempotency-Key": str(uuid.uuid4())})[1]["id"]
sent[ticket] = b"bill"
wish = {"upload_id": ticket, "template_id": kind["id"], "tags": [word], "fields": {"amount": "a lot"}}
wrong = a.api("smoke-a", "POST", "/documents", wish)
wish["fields"]["amount"] = "12.5"
right = a.api("smoke-a", "POST", "/documents", wish)[0]
newer = publish(3, fields + [{"key": "due", "label": "Due", "type": "date", "required": True}])
put(ticket)
bill = get(a, "/" + settle(ticket)["document_id"])[1]
check((wrong[0], right, newer) == (400, 202, (204, {"version": 2})) and "Amount" in wrong[1]["error"]["message"], "wrong values are refused with the name of the field", (wrong, right, newer))
check(bill["fields"] == {"amount": "12.50"} and [t["id"] for t in bill["tags"]] == [word] and (bill["template"]["version"], bill["template"]["latest"]) == (1, 2),
      "the worker registers fields and tags with the version that was chosen", bill)
first = settle(upload(os.urandom(8 << 20), "Bericht.pdf"))  # with one version, for the checks below

print("\n## Workflows")
dated = a.api("smoke-a", "POST", "/document-templates", {"name": f"Contract {key}"})[1]["id"]
a.api("smoke-a", "PATCH", f"/document-templates/{dated}", {"revision": 1, "draft": {"fields": [{"key": "day", "label": "Day", "type": "date"}]}})
a.api("smoke-a", "POST", f"/document-templates/{dated}/publish", {"revision": 2})
flow = a.api("smoke-a", "POST", "/workflow-templates", {"name": f"Contract {key}"})[1]["id"]
approve = lambda key: {"key": key, "name": key, "type": "approval", "mode": "all", "people": [{"type": "user", "id": me}], "can_reject": True}
steps = [approve("before"), {"key": "day", "name": "On this day", "type": "wait", "until": "day"}, approve("after")]
saved = a.api("smoke-a", "PATCH", f"/workflow-templates/{flow}", {"revision": 1, "draft": {"template_id": dated, "steps": steps}})[0]
check((saved, a.api("smoke-a", "POST", f"/workflow-templates/{flow}/publish", {"revision": 2})) == (204, (200, {"version": 1})), "an administrator publishes a workflow")
ticket = a.api("smoke-a", "POST", "/uploads", {"name": "contract.pdf", "size": 8}, {"Idempotency-Key": str(uuid.uuid4())})[1]["id"]
sent[ticket] = b"contract"
a.api("smoke-a", "POST", "/documents", {"upload_id": ticket, "template_id": dated, "classification": "confidential", "fields": {"day": "2026-01-01"}})
put(ticket)
paper = "/" + settle(ticket)["document_id"]
hidden = get(user, paper)[0]
code, running = a.api("smoke-a", "POST", f"/documents{paper}/workflows", {"workflow_id": flow})
check((hidden, code, get(user, paper)[0]) == (404, 201, 200), "whoever has to approve a confidential document can see it", running)
check(a.api("smoke-a", "PATCH", f"/documents{paper}", {"revision": get(a, paper)[1]["revision"], "title": "x"})[1]["error"]["code"] == "IN_WORKFLOW", "nobody changes it meanwhile")
compose("kill", "api", "worker")  # like a power cut
compose("start", "api")
wait("ok")
mine = lambda: [t for t in user.api("smoke-a", "GET", "/workflow-tasks")[1]["tasks"] if t["instance_id"] == running["id"]]
state = lambda: a.api("smoke-a", "GET", f"/workflow-instances/{running['id']}")[1]
first_task = mine()
check(len(first_task) == 1 and [user.api("smoke-a", "POST", f"/workflow-tasks/{first_task[0]['id']}/approve", {})[0] for _ in range(2)] == [204, 204], "the task survives a crash, and an answer sent twice is fine")
time.sleep(1)
check(not mine() and state()["events"][-1]["kind"] == "waiting", "without the worker the workflow waits", state()["events"][-1])
compose("start", "worker")
end = time.time() + 30
while not mine() and time.time() < end:
    time.sleep(0.3)
second_task = mine()
check(len(second_task) == 1 and user.api("smoke-a", "POST", f"/workflow-tasks/{second_task[0]['id']}/approve", {"comment": "yes"})[0] == 204, "the worker catches up")
check(state()["state"] == "approved" and [e["kind"] for e in state()["events"]] == ["started", "step_started", "task_approved", "step_done", "waiting", "wait_over", "step_started", "task_approved", "step_done", "finished"],
      "the document is approved, with a complete history", state()["events"])
check(get(user, paper)[0] == 404, "afterwards the access ends")
check(b.api("smoke-b", "GET", f"/workflow-instances/{running['id']}")[0] == 404, "another tenant finds nothing")

print("\n## Messages")
number = get(a, paper)[1]["number"]
short = a.api("smoke-a", "POST", "/workflow-templates", {"name": f"Short {key}"})[1]["id"]
a.api("smoke-a", "PATCH", f"/workflow-templates/{short}", {"revision": 1, "draft": {"template_id": None, "steps": [approve("only")]}})
a.api("smoke-a", "POST", f"/workflow-templates/{short}/publish", {"revision": 2})


def emails():
    """All emails to the user about this document."""
    found = json.loads(http("/api/v1/search?query=" + urllib.parse.quote('to:"user@smoke-a.example"'), MAIL)[1])["messages"]
    return [json.loads(http(f"/api/v1/message/{m['ID']}", MAIL)[1]) for m in found if number in m["Subject"]]


compose("stop", "-t", "2", "mail")
try:
    asked = a.api("smoke-a", "POST", f"/documents{paper}/workflows", {"workflow_id": short})[1]["id"]
    message = user.api("smoke-a", "GET", "/notifications?show=unread")[1]["notifications"][0]
    check((message["instance_id"], message["kind"], message["document"]["number"]) == (asked, "task", number), "without the mail server the message is in the DMS", message)
    time.sleep(8)  # the worker tries it
finally:
    compose("start", "mail")
end = time.time() + 60
while time.time() < end and not (http("/", MAIL)[0] == 200 and emails()):
    time.sleep(0.5)
time.sleep(6)
got = emails()
check(len(got) == 1 and got[0]["Subject"] == f"To approve: {number}" and f"http://smoke-a.{HOST}/documents{paper}" in got[0]["Text"], "when it is back, the email arrives once", got)
check("contract" not in str(got).lower(), "the title of a confidential document is not in it", got)
check(b.api("smoke-b", "GET", "/notifications")[1]["notifications"] == [], "another tenant gets none")
a.api("smoke-a", "POST", f"/workflow-instances/{asked}/cancel", {"reason": "enough"})

print("\n## Links for people outside")
MAILBOX = f"visitor-{key}@else.example"
visitor = Browser()
outside = lambda method, path, data=None: visitor.api("smoke-a", method, "/external-links" + path, data)
until_link = time.strftime("%Y-%m-%dT%H:%M:%SZ", time.gmtime(time.time() + 3600))
code, link = a.api("smoke-a", "POST", f"/documents{paper}/external-links", {"expires_at": until_link, "emails": [MAILBOX]})
address, _, token = link.get("url", "").partition("#")
check(code == 201 and address == f"http://smoke-a.{HOST}/link" and len(token) >= 52, "an administrator makes a link to a confidential document", code)
visitor.open(address)
check(visitor.code == 200 and "Sign in" not in visitor.body, "a visitor needs no account", visitor.code)
code, out = outside("POST", "/open", {"token": token})
check((code, out["needs"], out["visit"]) == (200, "email", None), "without a code the link says nothing about the document", out)
challenge = outside("POST", "/codes", {"token": token, "email": MAILBOX})[1]["challenge"]
text = ""
for _ in range(80):
    found = json.loads(http("/api/v1/search?query=" + urllib.parse.quote(f'to:"{MAILBOX}"'), MAIL)[1])["messages"]
    if found:
        text = json.loads(http(f"/api/v1/message/{found[0]['ID']}", MAIL)[1])["Text"]
        break
    time.sleep(0.25)
digits = re.search(r"\b\d{6}\b", text)
code, out = outside("POST", "/open", {"token": token, "challenge": challenge, "code": digits and digits.group(0)})
check(code == 200 and out["visit"], "the worker sends the code, and with it the document opens", (code, out))
visit = f"http://smoke-a.{HOST}/api/v1/external-links/visits/{out['visit']['id']}"
# This client sends every cookie everywhere, a browser only to this visit.
right = a.open(f"http://smoke-a.{HOST}/api/v1/documents{paper}/content").raw
visitor.open(visit + "/content")
check(visitor.code == 200 and visitor.raw == right, "the visitor gets the file", visitor.code)
visitor.open(visit + "/content", headers={"Host": f"smoke-b.{HOST}"})
check(visitor.code == 401, "at another tenant the visit is worth nothing", visitor.code)
a.api("smoke-a", "DELETE", f"/documents{paper}/external-links/{link['id']}")
visitor.open(visit + "/content")
check(visitor.code == 404, "after the link is revoked, not once more", visitor.code)

print("\n## Search")
secret = f"zebra{key}"
search = lambda who, words, tenant="smoke-a": who.api(tenant, "GET", "/search?" + urllib.parse.urlencode({"q": words}))
hits = lambda who, words, tenant="smoke-a": [r["document"]["id"] for r in search(who, words, tenant)[1].get("results", [{"document": {"id": "no answer"}}])]


def found(words, seconds=40):
    """Waits until the administrator finds the invoice by these words."""
    end = time.time() + seconds
    while not (got := hits(a, words) == [bill["id"]]) and time.time() < end:
        time.sleep(0.3)
    return got


patch = lambda **new: a.api("smoke-a", "PATCH", f"/documents/{bill['id']}", {"revision": get(a, "/" + bill["id"])[1]["revision"], **new})[0]
check(patch(description=f"For the {secret} project") == 204 and found(secret, 10), "a change can be found within seconds")
check(hits(a, f"12.50 receipt invoice {key}") == [bill["id"]] and hits(a, f'"{bill["number"]}"') == [bill["id"]], "also by field value, synonym, template and number")
snippet = search(a, secret)[1]["results"][0]["snippets"]
check(snippet == [{"in": "details", "pieces": [{"text": "For the ", "hit": False}, {"text": secret, "hit": True}, {"text": " project", "hit": False}]}], "with the place where it was found", snippet)
between = lambda who, low, high: [r["document"]["id"] for r in who.api("smoke-a", "POST", "/search/advanced", {"template": kind["id"], "fields": [{"key": "amount", "from": low, "to": high}]})[1]["results"]]
check((between(a, "12.50", "13"), between(a, "12.51", "1000"), between(user, "12.50", "13")) == ([bill["id"]], [], []), "an amount is found from-to, but only by people who see the document")
nobody = (search(user, secret), search(b, secret, "smoke-b"))
check(nobody == ((200, {"results": [], "next_cursor": None}),) * 2, "whoever may not see the document and another tenant learn nothing", nobody)
a.api("smoke-a", "POST", f"/documents/{bill['id']}/shares", {"user_id": me})
check(hits(user, secret) == [bill["id"]], "after sharing it is found at once")
a.api("smoke-a", "DELETE", f"/documents/{bill['id']}/shares/{get(a, '/' + bill['id'] + '/shares')[1]['shares'][0]['id']}")
check(hits(user, secret) == [], "and afterwards not any more")
compose("stop", "-t", "2", "solr")
try:
    check((search(a, secret)[0], get(a, "/" + bill["id"])[0], patch(title=f"Renamed {secret}2")) == (503, 200, 204), "without Solr the search says so and documents still work")
    a.open(f"http://smoke-a.{HOST}/search?q=x")
    check(a.code == 200 and "The search does not work at the moment" in a.body, "the search page explains it too", a.code)
    check(wait("degraded") == "degraded", "the API reports degraded")
finally:
    compose("start", "solr")
check(found(f"renamed {secret}2", 60) and wait("ok") == "ok", "when it is back, it learns what has changed")
tenant_id = sql("SELECT id FROM tenants WHERE slug = 'smoke-a'")
compose("exec", "-T", "solr", "wget", "-qO-", "--auth-no-challenge", "--user", "dms_index", "--password", env["SOLR_INDEX_PASSWORD"], "--header", "Content-Type: application/json",
        "--post-data", json.dumps({"delete": {"query": f"tenant:{tenant_id}"}}), "http://127.0.0.1:8983/solr/documents/update?commit=true")
check(hits(a, secret) == [], "the index is lost")
tenantctl("reindex", "smoke-a")
check(found(f"renamed {secret}2"), "tenantctl reindex brings it back")

print("\n## Text in files")
samples = ROOT / "services/dms/internal/texts/testdata"
settings = a.api("smoke-a", "GET", "/document-settings")[1]
change = lambda languages: a.api("smoke-a", "PUT", "/document-settings", {k: v for k, v in settings.items() if k not in ("example", "languages")} | {"text_languages": languages})[0]


def until(words, wanted, seconds=60):
    """Waits until the administrator finds this document; earlier runs left others."""
    end = time.time() + seconds
    while not (there := wanted in hits(a, words)) and time.time() < end:
        time.sleep(0.5)
    return there


change(["eng"])
scan = settle(upload((samples / "scan.pdf").read_bytes(), "scan.pdf"))["document_id"]
check(until("seventeen lanterns", scan), "a scanned page is found by its words")
snippet = next(r["snippets"] for r in search(a, "seventeen lanterns")[1]["results"] if r["document"]["id"] == scan)
check([s["in"] for s in snippet] == ["content"] and [p["text"] for p in snippet[0]["pieces"] if p["hit"]] == ["seventeen lanterns"], "with the place in the text", snippet)
check(scan not in str(search(user, "lanterns")) + str(search(b, "lanterns", "smoke-b")), "others and other tenants do not find it")
check(change(["deu", "eng"]) == 200 and until("Straßenlaternen", scan), "with German as a language, it is read again and its German words are found")
code = subprocess.run(["docker", "compose", "exec", "-T", "reader", "bash", "-c",
                       "for a in postgres/5432 solr/8983 opencloud/9200 worker/8081 1.1.1.1/443; do timeout 3 bash -c \"exec 3<>/dev/tcp/$a\" && exit 1; done; ! touch /etc/x /opt/x && touch /tmp/x"],
                      cwd=ROOT, capture_output=True).returncode
check(code == 0, "the reader reaches no other service and cannot change its own programs")
compose("stop", "-t", "2", "reader")
try:
    new = a.api("smoke-a", "POST", "/uploads", {"name": f"{MARK} note.txt", "size": 27}, {"Idempotency-Key": str(uuid.uuid4())})[1]["id"]
    sent[new] = b"Pelicans in place of lamps."
    a.api("smoke-a", "POST", f"/documents/{scan}/versions", {"upload_id": new, "comment": ""})
    put(new)
    check(settle(new)["state"] == "stored" and not any(s["in"] == "content" for r in search(a, "seventeen lanterns")[1]["results"] if r["document"]["id"] == scan for s in r["snippets"]),
          "without the reader a new version is stored, and the old text is not shown any more")
finally:
    compose("start", "reader")
check(until("pelicans", scan, 90) and scan not in hits(a, "lanterns"), "when it is back, the new text is found and the old one is not")
locked = settle(upload((samples / "locked.pdf").read_bytes(), "locked.pdf"))["document_id"]
state = lambda: sql(f"SELECT state || ' ' || problem || ' ' || (finished_at > now() - interval '2 minutes') FROM file_texts JOIN document_versions USING (tenant_id, file_id) WHERE document_id = '{locked}'")
end = time.time() + 30
while state() != "failed HAS_PASSWORD true" and time.time() < end:
    time.sleep(0.5)
listed = subprocess.run(["docker", "compose", "run", "--rm", "-T", "tenantctl", "problems"], cwd=ROOT, capture_output=True, text=True).stdout
check("could not be read" in listed and "HAS_PASSWORD" in listed, "a file with a password is listed for operators", listed)
tenantctl("reread", "smoke-a")
time.sleep(3)
check(state() == "failed HAS_PASSWORD true" and a.open(f"http://smoke-a.{HOST}/api/v1/documents/{locked}/content").code == 200, "it can be tried again, and can still be downloaded")

print("\n## Reading without a download")


def pages_of(who, path, tenant="smoke-a", seconds=60):
    """Asks for the pages until the worker has drawn them."""
    end = time.time() + seconds
    while (got := who.api(tenant, "GET", path))[0] == 200 and got[1]["state"] == "waiting" and time.time() < end:
        time.sleep(0.3)
    return got


shown = settle(upload((samples / "scan.pdf").read_bytes(), "shown.pdf"))["document_id"]
a.api("smoke-a", "POST", f"/documents/{shown}/shares", {"user_id": me, "can_download": False})
codes = []
for part in ("content", "versions/1/content", "versions/1/preview"):
    user.open(f"http://smoke-a.{HOST}/api/v1/documents/{shown}/{part}")
    codes.append(user.code)
check(codes == [403] * 3 and get(user, f"/{shown}")[1]["can_download"] is False, "somebody who may only read a document does not get the file", codes)
code, out = pages_of(user, f"/documents/{shown}/versions/1/pages")
check(code == 200 and out["state"] == "ready" and out["pages"] == out["ready"] >= 1, "the worker draws its pages", out)
first_page = f"http://smoke-a.{HOST}/api/v1/documents/{shown}/versions/1/pages/1"
user.open(first_page)
picture = user.raw
check(user.code == 200 and picture[:3] == b"\xff\xd8\xff" and user.headers["Content-Type"] == "image/jpeg" and user.headers["Cache-Control"] == "no-store", "a page comes as a picture that nobody keeps", (user.code, dict(user.headers)))
a.open(first_page)
check(a.code == 200 and a.raw != picture, "with another name on it for somebody else", a.code)
check(b.api("smoke-b", "GET", f"/documents/{shown}/versions/1/pages")[0] == 404 and b.api("smoke-b", "GET", f"/documents/{shown}/versions/1/pages/1")[0] == 404, "another tenant gets no page")
code, out = pages_of(a, f"/documents/{locked}/versions/1/pages")
check((code, out["state"], out["problem"]) == (200, "failed", "HAS_PASSWORD"), "a file with a password has no pages, and one learns why", out)
code, link = a.api("smoke-a", "POST", f"/documents/{shown}/external-links", {"expires_at": until_link, "password": key + "secret", "can_download": False})
code, out = outside("POST", "/open", {"token": link["url"].partition("#")[2], "password": key + "secret"})
visit = f"/external-links/visits/{out['visit']['id']}"
visitor.open(f"http://smoke-a.{HOST}/api/v1{visit}/content")
check(visitor.code == 403 and out["visit"]["can_download"] is False, "a link only for reading does not give the file either", visitor.code)
code, out = pages_of(visitor, visit + "/pages")
visitor.open(f"http://smoke-a.{HOST}/api/v1{visit}/pages/1")
check((code, out["state"], visitor.code, visitor.raw[:3]) == (200, "ready", 200, b"\xff\xd8\xff") and visitor.raw != picture, "but its pages", (out, visitor.code))
a.api("smoke-a", "DELETE", f"/documents/{shown}/external-links/{link['id']}")
visitor.open(f"http://smoke-a.{HOST}/api/v1{visit}/pages/1")
check(visitor.code == 404, "after the link is revoked, not once more", visitor.code)
a.api("smoke-a", "DELETE", f"/documents/{shown}/shares/{get(a, f'/{shown}/shares')[1]['shares'][0]['id']}")
user.open(first_page)
check(user.code == 404, "and no page either when the sharing stops", user.code)

print("\n## Comments")
talk = settle(upload(b"talk", "talk.txt"))["document_id"]
notes = f"/documents/{talk}/comments"
a.api("smoke-a", "POST", f"/documents/{talk}/shares", {"user_id": me, "can_comment": False})
code, out = a.api("smoke-a", "POST", notes, {"text": f"Please look {MARK}"})
check(code == 201 and out["version"] == 1, "the owner writes a comment", out)
code, out = user.api("smoke-a", "GET", notes)
check(code == 200 and out["comments"][0]["text"] == f"Please look {MARK}", "somebody it is shared with reads it", out)
code, out = user.api("smoke-a", "POST", notes, {"text": "x"})
check(code == 403 and get(user, f"/{talk}")[1]["can_comment"] is False, "but cannot answer if the sharing does not allow it", out)
a.api("smoke-a", "POST", f"/documents/{talk}/shares", {"user_id": me})
code, answered = user.api("smoke-a", "POST", notes, {"text": "I did"})
message = a.api("smoke-a", "GET", f"/notifications?document={talk}")[1]["notifications"]
check(code == 201 and len(message) == 1 and message[0]["kind"] == "comment" and message[0]["comments"] == 1, "after that they can, and the owner gets a message", message)
check(user.api("smoke-a", "DELETE", f"{notes}/{a.api('smoke-a', 'GET', notes)[1]['comments'][1]['id']}")[0] == 403, "nobody removes comments of others without managing the document")
check(b.api("smoke-b", "GET", notes)[0] == 404 and b.api("smoke-b", "POST", notes, {"text": "x"})[0] == 404 and b.api("smoke-b", "DELETE", f"{notes}/{answered['id']}")[0] == 404, "another tenant reaches none of this")
code, _ = a.api("smoke-a", "DELETE", f"{notes}/{answered['id']}")
gone = a.api("smoke-a", "GET", notes)[1]["comments"][0]
check(code == 204 and gone["text"] == "" and gone["removed_by"] and a.api("smoke-a", "GET", f"/notifications?document={talk}")[1]["notifications"][0]["unread"] is False, "the owner removes it, and only the trace stays", gone)

print("\n## Retention, archive and legal holds")
kept = settle(upload(b"kept", "kept.txt"))["document_id"]
a.api("smoke-a", "POST", f"/documents/{kept}/shares", {"user_id": me, "can_edit": True})
code, rule = a.api("smoke-a", "POST", "/retention-policies", {"name": f"{MARK} tax", "period": {"starts": "archived", "counts_from": "year", "amount": 10, "unit": "year"}})
check(code == 201 and a.api("smoke-a", "PUT", f"/documents/{kept}/retention-policy", {"policy_id": rule["id"]})[0] == 204, "administrators say how long a document is kept", rule)
check(user.api("smoke-a", "POST", "/retention-policies", {"name": "x", "period": rule["period"]})[0] == 403 and user.api("smoke-a", "PUT", f"/documents/{kept}/retention-policy", {"policy_id": None})[0] == 403, "people who may edit it do not")
code, hold = a.api("smoke-a", "POST", "/legal-holds", {"name": f"{MARK} case", "reason": "A lawsuit"})
a.api("smoke-a", "POST", f"/documents/{kept}/legal-holds", {"hold_id": hold["id"]})
code, out = a.api("smoke-a", "DELETE", f"/documents/{kept}")
check((code, out["error"]["code"]) == (409, "LEGAL_HOLD"), "under a legal hold not even administrators delete it", out)
check(get(user, f"/{kept}")[1]["legal_hold"] is True and user.api("smoke-a", "GET", f"/documents/{kept}/legal-holds")[0] == 403, "others learn that there is one, but not which")
check(a.api("smoke-a", "POST", f"/documents/{kept}/archive")[0] == 204, "it can go into the archive")
seen = get(user, f"/{kept}")[1]
check(seen["retention"]["ends_on"] == f"{int(seen['archived_at'][:4]) + 10}-12-31", "from then on the period counts", seen["retention"])
code, out = user.api("smoke-a", "PATCH", f"/documents/{kept}", {"revision": seen["revision"], "title": "x"})
check(code == 409, "nobody edits it there", out)
a.api("smoke-a", "POST", f"/legal-holds/{hold['id']}/release", {"reason": "Settled"})
code, out = a.api("smoke-a", "DELETE", f"/documents/{kept}")
check((code, out["error"]["code"]) == (409, "ARCHIVED"), "after the hold the archive still protects it", out)
check(all(b.api("smoke-b", "GET", path)[0] == 404 for path in (f"/retention-policies/{rule['id']}", f"/legal-holds/{hold['id']}", f"/documents/{kept}/legal-holds")), "another tenant sees none of this")
check(a.api("smoke-a", "DELETE", f"/documents/{kept}/archive")[0] == 204 and a.api("smoke-a", "DELETE", f"/documents/{kept}")[0] == 204, "taken out of the archive, it can go into the trash")

print("\n## Destruction")
old = settle(upload(b"destroy me", "old.txt"))
gone = old["document_id"]
code, role = a.api("smoke-a", "POST", "/roles", {"name": f"{MARK} records", "permissions": ["documents.destroy"]})
a.api("smoke-a", "POST", "/role-grants", {"role_id": role["id"], "user_id": me, "effect": "allow"})
a.api("smoke-a", "POST", f"/documents/{gone}/shares", {"user_id": me})
code, rule = a.api("smoke-a", "POST", "/retention-policies", {"name": f"{MARK} day", "period": {"starts": "registered", "counts_from": "day", "amount": 1, "unit": "day"}})
a.api("smoke-a", "PUT", f"/documents/{gone}/retention-policy", {"policy_id": rule["id"]})
wish = {"document_ids": [gone], "reason": "Not needed any more"}
code, out = a.api("smoke-a", "POST", "/destruction-requests", wish)
check((code, out["error"]["code"]) == (409, "NOT_DESTROYABLE"), "nobody can ask for it before the period is over", out)
sql(f"UPDATE documents SET created_at = now() - interval '3 days' WHERE id = '{gone}'")
code, wanted = a.api("smoke-a", "POST", "/destruction-requests", wish)
at = f"/destruction-requests/{wanted['id']}"
code2, out = a.api("smoke-a", "POST", f"{at}/approve")
check(code == 201 and (code2, out["error"]["code"]) == (403, "SAME_PERSON"), "whoever asks cannot approve", (wanted, out))
check(b.api("smoke-b", "GET", at)[0] == 404 and b.api("smoke-b", "POST", f"{at}/approve")[0] == 404, "another tenant does not reach the request")
code, out = user.api("smoke-a", "POST", f"{at}/approve")
time.sleep(6)  # the worker looks every 5 seconds
check(code == 200 and load(old) == (200, b"destroy me"), "after the approval of a second person it still waits", out)
sql(f"UPDATE destruction_requests SET due_at = now() WHERE id = '{wanted['id']}'")
left = lambda: sql(f"SELECT count(*) FROM files WHERE id = '{old['file_id']}'")
end = time.time() + 90
while left() != "0" and time.time() < end:
    time.sleep(1)
check(left() == "0" and load(old)[0] == 404, "when the time has come, document and file are destroyed", sql("SELECT * FROM file_destructions"))
item = a.api("smoke-a", "GET", at)[1]["items"][0]
check(item["state"] == "destroying" and item["document_id"] is None, "the certificate waits for all programs", item)
sql(f"UPDATE destruction_items SET begun_at = now() - interval '4 minutes' WHERE request_id = '{wanted['id']}'")
end = time.time() + 20
while (item := a.api("smoke-a", "GET", at)[1]["items"][0])["state"] != "destroyed" and time.time() < end:
    time.sleep(0.5)
check(item["state"] == "destroyed" and item["versions"][0]["sha256"] == hashlib.sha256(b"destroy me").hexdigest(), "then it says what is gone", item)

print("\n## Audit log")
code, out = a.api("smoke-a", "GET", f"/audit-events?document={gone}")
seen = [e["action"] for e in out["events"]]
check(seen[:2] == ["document.destroyed", "document.destruction_begun"] and seen[-1] == "document.registered" and {"destruction.requested", "destruction.approved"} < set(seen), "it tells the whole story of a document that is gone", seen)
number = out["names"][gone]
check([e["id"] for e in a.api("smoke-a", "GET", "/audit-events?" + urllib.parse.urlencode({"document": number}))[1]["events"]] == [e["id"] for e in out["events"]], "also by its number", number)
check(user.api("smoke-a", "GET", "/audit-events")[0] == 403 and user.api("smoke-a", "GET", "/audit-events/export")[0] == 403, "others may not look into it")
check(b.api("smoke-b", "GET", f"/audit-events?document={gone}")[1]["events"] == [], "another tenant finds nothing there")
a.open(f"http://smoke-a.{HOST}/api/v1/audit-events/export?action=document.destroyed&document={gone}")
table = list(csv.reader(io.StringIO(a.body.lstrip("\ufeff"))))
check(a.code == 200 and len(table) == 2 and table[1][4] == "document.destroyed" and number in table[1], "it can be taken along as a table", a.body[:500])
out = a.api("smoke-a", "GET", "/audit-events?action=audit.exported&limit=1")[1]["events"][0]
check(out["details"]["entries"] == 1 and out["actor"]["name"] == "Ada Smoke", "and that is written down too", out)

print("\n## Quota and daily check")
storage = lambda: a.api("smoke-a", "GET", "/storage")[1]
now = storage()
check(now["stored"] >= 8 << 20 and bad["id"] in [f["id"] for f in now["infected"]], "administrators see the used space and the infected file", now)
check(user.api("smoke-a", "GET", "/storage")[0] == 403 and bad["id"] not in str(b.api("smoke-b", "GET", "/storage")[1]), "others do not see it")
a.open(f"http://smoke-a.{HOST}/")
check("infected file" in a.body and "/storage" in a.body, "the start page tells administrators about it")
tenantctl("limit", "smoke-a", "0", "20")
code, out = a.api("smoke-a", "POST", "/uploads", {"name": MARK, "size": 1}, {"Idempotency-Key": str(uuid.uuid4())})
check((code, out["error"]["code"]) == (409, "QUOTA_EXCEEDED"), "without space an upload is refused", out)
tenantctl("limit", "smoke-a", "10", "20")
code, out = a.api("smoke-a", "POST", "/uploads", {"name": MARK, "size": 21 << 20}, {"Idempotency-Key": str(uuid.uuid4())})
check((code, out["error"]["code"]) == (413, "FILE_TOO_LARGE"), "so is a file above the limit of the tenant", out)
tenantctl("limit", "smoke-a", "10", "1024")


def compare():
    """Runs the daily check now and waits for its result."""
    count = lambda: sql("SELECT count(*) FROM storage_checks c JOIN tenants t ON t.id = tenant_id WHERE slug = 'smoke-a'")
    before, end = count(), time.time() + 60
    tenantctl("check", "smoke-a")
    while count() == before and time.time() < end:
        time.sleep(0.3)
    return storage()


problem = lambda s: [f["problem"] for f in s["damaged"] if f["file_id"] == first["file_id"]]
s = compare()
check(s["check"] and s["check"]["complete"] and not problem(s), "the daily check finds all files", s)
# As if the file had been exchanged in the storage: its registered checksum does not fit any more.
row = f"WHERE id = '{first['file_id']}'"
right = sql(f"SELECT encode(sha256, 'hex') FROM files {row}")
sql(f"UPDATE files SET sha256 = sha256('x') {row}; UPDATE file_verifications SET verified_at = '-infinity' WHERE file_id = '{first['file_id']}'")
check(problem(compare()) == ["changed"], "it finds a file with another content")
sql(f"UPDATE files SET sha256 = decode('{right}', 'hex') {row}")
check(not problem(compare()), "and notices when the file is right again")

half = announce(os.urandom(1 << 20))
with socket.create_connection(("127.0.0.1", 8080)) as s:  # a browser that is closed in the middle
    cookie = "; ".join(f"{k}={v}" for k, v in a.cookies[f"smoke-a.{HOST}"].items())
    s.sendall(f"PUT /api/v1/uploads/{half}/content HTTP/1.1\r\nHost: smoke-a.{HOST}\r\nCookie: {cookie}\r\nContent-Length: {1 << 20}\r\n\r\n".encode() + sent[half][:1 << 19])
time.sleep(1)
check(a.api("smoke-a", "GET", f"/uploads/{half}")[1]["state"] == "waiting" and put(half) == 202 and same(settle(half)), "an interrupted upload can be repeated")

print("\n## Files during failures")
big = upload(os.urandom(48 << 20), "big.bin")
time.sleep(1.5)
compose("kill", "worker")  # like a power cut, in the middle of the scan
check(a.api("smoke-a", "GET", f"/uploads/{big}")[1]["state"] == "checking", "the worker dies while it checks a file")
compose("start", "worker")  # it continues when the claim of the dead one has run out; see below
compose("stop", "-t", "2", "clamav")
try:
    unchecked = upload(b"while the scanner is away")
    check(settle(unchecked, 6)["state"] == "checking", "without the scanner a file waits and is not let through")
finally:
    compose("start", "clamav")
docker("stop", FILES)
try:
    early = upload(b"while OpenCloud is away")
    check(load(first)[0] == 503, "without OpenCloud a download says so", a.code)
finally:
    docker("start", FILES)
late = announce(b"while the object storage is away")
compose("stop", "-t", "2", "s3")
try:
    check(put(late) == 503, "without the object storage an upload is refused", a.code)
    check(load(first)[0] == 503, "and so is a download", a.code)
    check(wait("degraded") == "degraded", "the API reports degraded")
finally:
    compose("start", "s3")
check(wait("ok") == "ok" and put(late) == 202, "afterwards the same upload continues", a.code)
for name, u in (("scanner", unchecked), ("OpenCloud", early), ("object storage", late), ("killed worker", big)):
    u = settle(u, 150)
    check(same(u), f"no file is lost: {name}", u)
check(same(first), "the first file is still unchanged")
got = sql(f"SELECT count(*), count(DISTINCT file_id) FROM uploads WHERE name LIKE '{MARK}%' AND state = 'stored'")
check(got == "14|14", "every file is registered exactly once, and the destroyed one is gone", got)
got = sql("SELECT count(*) FROM files f LEFT JOIN uploads u ON u.file_id = f.id WHERE u.id IS NULL")
check(got == "0", "no file is registered without its upload", got)
docker("stop", FILES)

print("\n## Failures")
for service, want, text in (("valkey", "degraded", "Running with limits"), ("postgres", "unavailable", "Temporarily unavailable")):
    compose("stop", "-t", "2", service)
    try:
        got = wait(want)
        check(got == want, f"without {service} the API reports {want}", got)
        check(text in http("/")[1], f"without {service} the website explains it")
    finally:
        compose("start", service)
    got = wait("ok")
    check(got == "ok", f"it recovers when {service} is back", got)
compose("stop", "api")
check("No connection to the server" in http("/")[1], "without the API the website explains it")
logs = compose("logs", "--no-log-prefix", "api")
check('"msg":"stopping"' in logs and '"msg":"stopped"' not in logs, "the API stops cleanly")
compose("start", "api")
check(wait("ok") == "ok", "it recovers when the API is back")
for tenant in ("smoke-a", "smoke-b"):
    tenantctl("suspend", tenant)

print("\n## Logs")
logs = compose("logs", "--no-log-prefix", "api", "worker", "web", "migrate", "solr", "platform", "platform-web")
secrets = [*env.values(), *keys.values(), PASSWORD, factor, *(v for p in (*people.values(), thief, visitor) for jar in p.cookies.values() for v in jar.values()), token]
check(not [s for s in secrets if s in logs], "no password or session appears in the logs of our services")
check(MARK not in logs and secret not in logs, "no file name and nothing that was searched does either")

print(f"\n{failed} failed")
sys.exit(min(failed, 100))
