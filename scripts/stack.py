"""What smoke.py and drill.py share: a browser without pictures, and access to the running development stack."""
import hashlib, html, json, re, subprocess, time
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BASE, HOST, AUTH = "http://127.0.0.1:8080", "localhost:8080", "auth.localhost:8080"
MAIL = "mail.localhost:8080"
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


