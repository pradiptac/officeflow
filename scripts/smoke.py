#!/usr/bin/env python3
"""Checks the running development stack from outside and stops services to see what happens.

Usage: make smoke      (needs a running stack: make dev)
Exit code is the number of failed checks. Stopped services are started again.
"""
import json, subprocess, sys, time
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
BASE, HOST, AUTH = "http://127.0.0.1:8080", "localhost:8080", "auth.localhost:8080"
SERVICES = {"api", "web", "proxy", "postgres", "valkey", "nats", "solr", "keycloak", "s3", "opencloud"}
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

print("\n## Logs")
logs = compose("logs", "--no-log-prefix", "api", "web", "migrate")
check(not [k for k, v in env.items() if v in logs], "no password appears in the logs of our services")

print(f"\n{failed} failed")
sys.exit(min(failed, 100))
