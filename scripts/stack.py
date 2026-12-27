"""What smoke.py and drill.py share: a browser without pictures, and access to the running development stack."""
import html, json, os, re, subprocess, time
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BASE, HOST, AUTH = "http://127.0.0.1:8080", "localhost:8080", "auth.localhost:8080"
MAIL = "mail.localhost:8080"
WEB = "http"  # production-test.py uses https
OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}))
failed = 0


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
    at = BASE  # where the proxy is; None: the names lead there
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect)

    def __init__(self):
        self.cookies, self.url, self.body, self.code, self.headers = {}, "", "", 0, {}

    def open(self, url, data=None, headers={}, method=None):
        for _ in range(12):
            url = urllib.parse.urljoin(self.url, url)
            u = urllib.parse.urlsplit(url)
            jar = self.cookies.setdefault(u.netloc, {})
            req = urllib.request.Request((self.at or f"{u.scheme}://{u.netloc}") + (u.path or "/") + ("?" + u.query if u.query else ""),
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
        self.open(f"{WEB}://{tenant}.{HOST}/api/v1/auth/login")
        if self.url.startswith(f"{WEB}://{AUTH}/"):  # otherwise Keycloak still knows this browser
            self.submit(username=email, password=password)
        return self

    def api(self, tenant, method, path, data=None, headers={}):
        self.open(f"{WEB}://{tenant}.{HOST}/api/v1{path}", data if data is None or isinstance(data, bytes) else json.dumps(data),
                  {"Content-Type": "application/json", **headers}, method)
        return self.code, json.loads(self.body or "{}")

    def me(self, tenant):
        return self.api(tenant, "GET", "/me")


def tenantctl(*args, ok=True):
    r = subprocess.run(["docker", "compose", "run", "--rm", "-T", "tenantctl", *args], cwd=ROOT, capture_output=True, text=True)
    if ok and r.returncode:
        raise RuntimeError(r.stderr[-600:])
    return r.returncode


def check_logs():
    """What tenantctl log-check says, and whether it is content."""
    r = subprocess.run(["docker", "compose", "run", "--rm", "-T", "tenantctl", "log-check"], cwd=ROOT, capture_output=True, text=True)
    return r.returncode == 0, r.stdout + r.stderr


def invitation(email):
    """The link in the newest mail to this address."""
    for _ in range(40):
        found = json.loads(http("/api/v1/search?query=" + urllib.parse.quote(f'to:"{email}"'), MAIL)[1])["messages"]
        if found:
            text = json.loads(http(f"/api/v1/message/{found[0]['ID']}", MAIL)[1])["Text"]
            return re.search(r"https?://\S+", text).group(0)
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


env = dict(line.split("=", 1) for line in (ROOT / ".env").read_text().splitlines() if "=" in line and line[0] != "#")
if "DMS_DOMAIN" in env and "DMS_REHEARSAL" not in os.environ:
    raise SystemExit("This is a real server. Tests make documents and people, and some delete everything.")

sql = lambda q: compose("exec", "-T", "postgres", "psql", "-U", "postgres", "-d", "dms", "-Atc", q).strip()
PASSWORD = "Smoke-" + env.get("TEST_PASSWORD", env["DMS_METRICS_TOKEN"])[:20]


def name_of_ada(b, email):
    if 'name="firstName"' in b.body:  # Keycloak asks once
        b.submit(firstName="Ada", lastName="Smoke", email="somebody@else.example")
        check(b.url.startswith(f"{WEB}://{AUTH}/") and 'name="firstName"' in b.body, "nobody can take another email address", b.url)
        b.submit(firstName="Ada", lastName="Smoke", email=email)


def enter(tenant, email):
    """Signs in; the first time through the invitation in the mail."""
    b = Browser()
    b.login(tenant, email, PASSWORD)
    if 'name="password"' in b.body:
        link = invitation(email)
        invited = Browser().open(link)
        proceed = re.search(r'<a[^>]*href="([^"]+)"', invited.body[invited.body.find("kc-info-message"):])
        invited.open(html.unescape(proceed.group(1)))
        name_of_ada(invited, email)
        invited.submit(**{"password-new": PASSWORD, "password-confirm": PASSWORD})
        b.login(tenant, email, PASSWORD)
    name_of_ada(b, email)  # up to version 0.9.0 Keycloak asked only now
    code, me = b.me(tenant)
    check(code == 200 and me["user"]["email"] == email and me["user"]["name"] == "Ada Smoke" and me["tenant"]["slug"] == tenant,
          f"{email} signs in", (code, me))
    return b


# For a container that must trust our certificates.
TRUST = ("-e", "NODE_EXTRA_CA_CERTS=/certificates/ca/ca.pem", "--mount", "type=volume,src=dms_certificates,dst=/certificates,readonly,volume-subpath=trust")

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
  const r = await fetch(`https://s3:7070/${bucket}/${name}`, { method, body: body || undefined, headers: { ...head,
    Authorization: `AWS4-HMAC-SHA256 Credential=${user}/${scope}, SignedHeaders=${names}, Signature=${signature}` } });
  return r.status;
}
const [a, b] = Object.keys(keys);
console.log(JSON.stringify({ own: await call(a, a), other: await call(a, b), write: await call(a, b, "smoke", "PUT", "x") }));
"""


def s3_check(keys):
    """What the first of two S3 users can do in its own bucket and in the other one."""
    r = subprocess.run(["docker", "run", "--rm", "-i", "--network", "dms_files", *TRUST, "dms-web:dev", "node", "--input-type=module", "-e", S3_CHECK],
                       input=json.dumps({"keys": keys}), capture_output=True, text=True, timeout=60)
    return json.loads(r.stdout or "{}") or r.stderr[-400:]
