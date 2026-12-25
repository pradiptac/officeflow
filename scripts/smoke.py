#!/usr/bin/env python3
"""Checks the running development stack from outside and stops services to see what happens.

Usage: make smoke      (needs a running stack: make dev)
Exit code is the number of failed checks. Stopped services are started again.
"""
import hashlib, html, json, re, subprocess, sys, time
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BASE, HOST, AUTH = "http://127.0.0.1:8080", "localhost:8080", "auth.localhost:8080"
MAIL = "mail.localhost:8080"
SERVICES = {"api", "web", "proxy", "postgres", "valkey", "nats", "solr", "keycloak", "s3", "opencloud", "mail"}
OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}))
failed = 0

# Runs in the web image, inside the private file network. Tokens come from stdin.
FILE_CHECK = r"""
process.env.NODE_TLS_REJECT_UNAUTHORIZED = "0"; // development certificate
const { token } = JSON.parse(await new Response(process.stdin).text());
const oc = "https://opencloud:9200", out = {};
const call = (path, init = {}, t = token) =>
  fetch(oc + path, { ...init, headers: { ...init.headers, ...(t ? { Authorization: `Bearer ${t}` } : {}) } });
out.anonymous = (await call("/graph/v1.0/me", {}, null)).status;
out.invalid = (await call("/graph/v1.0/me", {}, "x.y.z")).status;
out.webui = (await (await call("/", {}, null)).text()).includes("<html");
for (let i = 0; i < 40 && out.me !== 200; i++) {
  out.me = (await call("/graph/v1.0/me")).status;
  if (out.me !== 200) await new Promise((r) => setTimeout(r, 500));
}
const drives = (await (await call("/graph/v1.0/me/drives")).json()).value ?? [];
const space = drives.find((d) => d.driveType === "personal")?.id;
const file = `/dav/spaces/${encodeURIComponent(space)}/smoke-${Date.now()}.txt`, text = "smoke " + Math.random();
for (let i = 0; i < 40 && out.put !== 201; i++) {
  out.put = (await call(file, { method: "PUT", body: text })).status;
  if (out.put !== 201) await new Promise((r) => setTimeout(r, 500));
}
for (let i = 0; i < 40 && !out.same; i++) { // stored asynchronously, see ADR-007
  const r = await call(file);
  out.same = r.status === 200 && (await r.text()) === text;
  if (!out.same) await new Promise((r) => setTimeout(r, 250));
}
out.deleted = (await call(file, { method: "DELETE" })).status;
console.log(JSON.stringify(out));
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
                                         data=None if data is None else (data if isinstance(data, str) else urllib.parse.urlencode(data)).encode(), method=method,
                                         headers={"Host": u.netloc, "Cookie": "; ".join(f"{k}={v}" for k, v in jar.items()), **dict(headers)})
            try:
                answer = self.opener.open(req, timeout=20)
            except urllib.error.HTTPError as e:
                answer = e
            with answer:
                self.url, self.code, self.headers, self.body = url, answer.status, answer.headers, answer.read().decode()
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
        return self.submit(username=email, password=password)

    def api(self, tenant, method, path, data=None):
        self.open(f"http://{tenant}.{HOST}/api/v1{path}", None if data is None else json.dumps(data), {"Content-Type": "application/json"}, method)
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

print("## Services")
running = {c["Service"]: c for c in map(json.loads, compose("ps", "--format", "json").splitlines())}
check(set(running) == SERVICES, "all services run", SERVICES ^ set(running))
check(all(c["Health"] == "healthy" for c in running.values()), "all services are healthy",
      {k: c["Health"] for k, c in running.items() if c["Health"] != "healthy"})
published = {(s, p["URL"]) for s, c in running.items() for p in c["Publishers"] or [] if p["PublishedPort"]}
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
reach = lambda host, port: compose("exec", "-T", "web", "node", "-e", probe.format(port, host)).strip()
check(reach("api", 8080) == "open", "the website reaches the API")
for host, port in (("postgres", 5432), ("opencloud", 9200), ("s3", 7070), ("solr", 8983)):
    check(reach(host, port) == "closed", f"the website does not reach {host}")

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
tenantctl("suspend", "smoke-b")
check(b.me("smoke-b")[0] == 404, "a suspended tenant is locked at once")
tenantctl("activate", "smoke-b")
check(b.me("smoke-b")[0] == 401, "after the suspension everybody logs in again")

print("\n## Identity and files")
code, body, _ = http("/realms/dev/.well-known/openid-configuration", AUTH)
check(code == 200 and json.loads(body)["issuer"] == f"http://{AUTH}/realms/dev", "Keycloak serves the realm", code)
code, body, _ = http("/realms/dev/protocol/openid-connect/token", AUTH, {
    "grant_type": "client_credentials", "client_id": "dms-service", "client_secret": env["DMS_SERVICE_CLIENT_SECRET"]})
check(code == 200, "the DMS service account can log in", code)
if code == 200:
    r = subprocess.run(["docker", "run", "--rm", "-i", "--network", "dms_files", "dms-web:dev", "node", "--input-type=module", "-e", FILE_CHECK],
                       input=json.dumps({"token": json.loads(body)["access_token"]}), capture_output=True, text=True, timeout=90)
    try:
        got = json.loads(r.stdout)
    except ValueError:
        got = {}
    check((got.get("anonymous"), got.get("invalid")) == (401, 401), "OpenCloud refuses missing and invalid tokens", got or r.stderr[-400:])
    check(got.get("webui") is False, "OpenCloud serves no web UI", got)
    check((got.get("put"), got.get("same"), got.get("deleted")) == (201, True, 204), "a file is stored, read back and deleted", got)

print("\n## Failures")
for service, want, text in (("valkey", "degraded", "Running with limits"), ("nats", "degraded", "Running with limits"),
                            ("postgres", "unavailable", "Temporarily unavailable")):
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
logs = compose("logs", "--no-log-prefix", "api", "web", "migrate")
secrets = [*env.values(), PASSWORD, *(v for p in (*people.values(), thief) for jar in p.cookies.values() for v in jar.values())]
check(not [s for s in secrets if s in logs], "no password or session appears in the logs of our services")

print(f"\n{failed} failed")
sys.exit(min(failed, 100))
