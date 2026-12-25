#!/usr/bin/env python3
"""M0 proof: Keycloak as the only identity authority for the DMS and OpenCloud.

Usage:  OPENCLOUD_SRC=/path/to/built/opencloud ./proof.py [work-dir]      (needs Docker)

Starts a throwaway Keycloak with one realm per tenant and one OpenCloud instance
for tenant-a, without OpenCloud's own IDP and web UI. Two ways for the DMS to act
are tested: forwarding the user's access token, and a service account of its own.
All credentials below exist only inside this proof.

PASS/FAIL compare with what the DMS needs. INFO is recorded behaviour.
Exit code is the number of FAILs.
"""
import atexit, base64, hashlib, html, json, os, re, secrets, signal, ssl, subprocess, sys, tempfile, time
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

BIN = os.path.join(os.environ["OPENCLOUD_SRC"], "opencloud/bin/opencloud")
IMAGE = os.environ.get("KEYCLOAK_IMAGE", "quay.io/keycloak/keycloak:26.8.4")
WORK = Path(sys.argv[1] if len(sys.argv) > 1 else tempfile.mkdtemp(prefix="oc-idp-"))
OC, KC = "https://localhost:9200", "http://localhost:8080"
AUDIENCE, REDIRECT = "opencloud-tenant-a", "http://localhost:3000/callback"
CTX = ssl._create_unverified_context()  # local proof, self-signed certificate
CONTAINER = f"dms-idp-proof-{os.getpid()}"
fails, server = 0, None
ENV = dict(os.environ, OC_BASE_DATA_PATH=str(WORK / "data"), OC_CONFIG_DIR=str(WORK / "config"),
           OC_URL=OC, OC_INSECURE="true", OC_LOG_LEVEL="error", OC_EXCLUDE_RUN_SERVICES="idp,web",
           OC_OIDC_ISSUER=f"{KC}/realms/tenant-a",
           PROXY_OIDC_ACCESS_TOKEN_VERIFY_METHOD="jwt", PROXY_OIDC_SKIP_USER_INFO="true",
           PROXY_OIDC_AUDIENCES=AUDIENCE,
           # Link accounts by the immutable subject, not by preferred_username (the default) or email.
           PROXY_USER_OIDC_CLAIM="sub", PROXY_USER_CS3_CLAIM="username",
           PROXY_AUTOPROVISION_ACCOUNTS="true", PROXY_AUTOPROVISION_CLAIM_USERNAME="sub",
           GRAPH_USERNAME_MATCH="none",
           PROXY_ROLE_ASSIGNMENT_DRIVER="oidc", PROXY_ROLE_ASSIGNMENT_OIDC_CLAIM="realm_access.roles")


class NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, *a):
        return None


OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}), NoRedirect,
                                     urllib.request.HTTPSHandler(context=CTX))


def http(method, url, body=None, headers=None):
    if isinstance(body, dict):
        body = urllib.parse.urlencode(body).encode()
    try:
        with OPENER.open(urllib.request.Request(url, data=body, method=method, headers=headers or {}), timeout=20) as r:
            return r.status, r.read(), r.headers
    except urllib.error.HTTPError as e:
        return e.code, e.read(), e.headers
    except OSError as e:
        return 0, repr(e).encode(), {}


def oc(token, method, path, body=None, headers=None):
    return http(method, OC + path, body, {"Authorization": f"Bearer {token}", **(headers or {})})


def report(verdict, name, detail=""):
    global fails
    fails += verdict == "FAIL"
    print(f"{verdict:4}  {name}" + (f"  [{detail}]" if detail != "" else ""), flush=True)


def check(ok, name, detail=""):
    report("PASS" if ok else "FAIL", name, detail)


def claims(token):
    p = token.split(".")[1]
    return json.loads(base64.urlsafe_b64decode(p + "=" * (-len(p) % 4)))


def realm(name):
    def audience(aud):
        return {"name": "aud-" + aud, "protocol": "openid-connect", "protocolMapper": "oidc-audience-mapper",
                "config": {"included.custom.audience": aud, "access.token.claim": "true"}}
    web = {"publicClient": False, "secret": "poc-web", "standardFlowEnabled": True, "redirectUris": [REDIRECT],
           "attributes": {"pkce.code.challenge.method": "S256"}}
    display = {"name": "display", "protocol": "openid-connect", "protocolMapper": "oidc-hardcoded-claim-mapper",
               "config": {"claim.name": "name", "claim.value": "DMS service", "jsonType.label": "String",
                          "access.token.claim": "true"}}

    def user(username, roles):
        return {"username": username, "enabled": True, "email": f"{username}@example.org", "emailVerified": True,
                "firstName": username.title(), "lastName": "Test", "realmRoles": roles,
                "credentials": [{"type": "password", "value": "poc-pass", "temporary": False}]}
    return {
        "realm": name, "enabled": True, "sslRequired": "none", "editUsernameAllowed": True,
        "roles": {"realm": [{"name": "opencloudUser"}, {"name": "opencloudSpaceAdmin"}]},
        "clients": [
            {"clientId": "dms-web", **web, "protocolMappers": [audience("opencloud-" + name)]},
            {"clientId": "other-app", **web},
            {"clientId": "short-lived", **web, "protocolMappers": [audience("opencloud-" + name)],
             "attributes": {**web["attributes"], "access.token.lifespan": "3"}},
            {"clientId": "dms-service", "publicClient": False, "secret": "poc-service", "standardFlowEnabled": False,
             "serviceAccountsEnabled": True, "protocolMappers": [audience("opencloud-" + name), display]},
            {"clientId": "dms-provisioner", "publicClient": False, "secret": "poc-service", "standardFlowEnabled": False,
             "serviceAccountsEnabled": True, "protocolMappers": [audience("opencloud-" + name), display]}],
        "users": [user("maria", ["opencloudUser"]), user("norole", []),
                  {"username": "service-account-dms-service", "enabled": True,
                   "serviceAccountClientId": "dms-service", "realmRoles": ["opencloudUser"]},
                  {"username": "service-account-dms-provisioner", "enabled": True,
                   "serviceAccountClientId": "dms-provisioner", "realmRoles": ["opencloudSpaceAdmin"]}]}


def login(realm_name, client, username):
    """Authorization code flow with PKCE. The password goes to Keycloak's login page only."""
    verifier = secrets.token_urlsafe(48)
    challenge = base64.urlsafe_b64encode(hashlib.sha256(verifier.encode()).digest()).rstrip(b"=").decode()
    oidc = f"{KC}/realms/{realm_name}/protocol/openid-connect"
    s, b, h = http("GET", f"{oidc}/auth?" + urllib.parse.urlencode({
        "client_id": client, "redirect_uri": REDIRECT, "response_type": "code", "scope": "openid", "state": "s",
        "code_challenge": challenge, "code_challenge_method": "S256"}))
    action = html.unescape(re.search(r'action="([^"]+)"', b.decode()).group(1))
    cookies = "; ".join(c.split(";")[0] for c in h.get_all("Set-Cookie"))
    s, b, h = http("POST", action, {"username": username, "password": "poc-pass"}, {"Cookie": cookies})
    code = urllib.parse.parse_qs(urllib.parse.urlparse(h["Location"]).query)["code"][0]
    s, b, _ = http("POST", f"{oidc}/token", {
        "grant_type": "authorization_code", "code": code, "redirect_uri": REDIRECT, "code_verifier": verifier,
        "client_id": client, "client_secret": "poc-web"})
    return json.loads(b)


def service_token(client="dms-service"):
    return json.loads(http("POST", f"{KC}/realms/tenant-a/protocol/openid-connect/token", {
        "grant_type": "client_credentials", "client_id": client, "client_secret": "poc-service"})[1])["access_token"]


def admin(method, path, body=None):
    t = json.loads(http("POST", f"{KC}/realms/master/protocol/openid-connect/token", {
        "grant_type": "password", "client_id": "admin-cli", "username": "admin", "password": "poc-admin"})[1])["access_token"]
    s, b, _ = http(method, f"{KC}/admin/realms/tenant-a{path}", json.dumps(body).encode() if body else None,
                   {"Authorization": f"Bearer {t}", "Content-Type": "application/json"})
    return s, json.loads(b) if b else None


@atexit.register
def cleanup():
    if server and server.poll() is None:
        server.send_signal(signal.SIGTERM)
        try:
            server.wait(4)
        except subprocess.TimeoutExpired:
            server.kill()
    subprocess.run(["docker", "stop", "-t", "2", CONTAINER], capture_output=True)


def me(token):
    s, b, _ = oc(token, "GET", "/graph/v1.0/me")
    return s, (json.loads(b) if s == 200 else {})


def start_opencloud():
    global server
    server = subprocess.Popen([BIN, "server"], env=ENV, stdout=open(WORK / "opencloud.log", "ab"),
                              stderr=subprocess.STDOUT, start_new_session=True)
    for _ in range(80):
        if me(service_token())[0] == 200:
            return
        time.sleep(0.5)
    print(f"last status {me(service_token())[0]}")
    sys.exit(f"OpenCloud did not accept the service account, see {WORK}/opencloud.log")


(WORK / "realms").mkdir(parents=True, exist_ok=True)
(WORK / "realms").chmod(0o755)
for r in ("tenant-a", "tenant-b"):
    (WORK / f"realms/{r}-realm.json").write_text(json.dumps(realm(r)))
subprocess.run(["docker", "run", "-d", "--rm", "--name", CONTAINER, "--network", "host",
                "-e", "KC_BOOTSTRAP_ADMIN_USERNAME=admin", "-e", "KC_BOOTSTRAP_ADMIN_PASSWORD=poc-admin",
                "-v", f"{WORK}/realms:/opt/keycloak/data/import:ro", IMAGE, "start-dev", "--import-realm"],
               check=True, capture_output=True)
for _ in range(120):
    if http("GET", f"{KC}/realms/tenant-b/.well-known/openid-configuration")[0] == 200:
        break
    time.sleep(0.5)
else:
    sys.exit("Keycloak did not start: " + subprocess.run(["docker", "logs", "--tail", "20", CONTAINER],
                                                         capture_output=True, text=True).stdout)
subprocess.run([BIN, "init", "--insecure", "true"], env=ENV, check=True, capture_output=True)
start_opencloud()
print(f"# {IMAGE}, work dir {WORK}\n\n## user logs in through Keycloak, DMS forwards the user's token")
tok = login("tenant-a", "dms-web", "maria")
at, sub = tok["access_token"], claims(tok["access_token"])["sub"]
s, u = me(at)
check(s == 200, "login with code + PKCE is accepted by OpenCloud", s)
check(u.get("onPremisesSamAccountName") == sub, "account is created on first use and keyed by the subject")
uid = u.get("id")
s, _ = admin("PUT", f"/users/{sub}", {"username": "maria.renamed", "email": "new@example.org",
                                    "firstName": "Maria", "lastName": "Renamed"})
s2, u2 = me(login("tenant-a", "dms-web", "maria.renamed")["access_token"])
check(s == 204 and u2.get("id") == uid, "same account after username and email change", f"{s}/{s2}")
admin("POST", "/users", {"username": "impostor", "enabled": True, "email": "maria@example.org", "emailVerified": True,
                         "firstName": "New", "lastName": "Person",
                         "credentials": [{"type": "password", "value": "poc-pass", "temporary": False}]})
imp = admin("GET", "/users?username=impostor&exact=true")[1][0]["id"]
admin("POST", f"/users/{imp}/role-mappings/realm", [admin("GET", "/roles/opencloudUser")[1]])
s, u3 = me(login("tenant-a", "dms-web", "impostor")["access_token"])
check(s == 200 and u3.get("id") not in (None, uid), "a new person with the old email gets a different account", s)

print("\n## tokens that must be refused")
s, _ = me(login("tenant-b", "dms-web", "maria")["access_token"])
check(s == 401, "token from another tenant's realm", s)
other = login("tenant-a", "other-app", "maria.renamed")["access_token"]
report("INFO", "audience of a token issued for another app", claims(other).get("aud"))
s, _ = me(other)
check(s == 401, "token issued for another application", s)
s, _ = me(login("tenant-a", "dms-web", "norole")["access_token"])
check(s in (401, 403), "user without an OpenCloud role", s)
h, p, sig = at.split(".")
forged = base64.urlsafe_b64encode(json.dumps({**claims(at), "sub": imp}).encode()).rstrip(b"=").decode()
check(me(f"{h}.{forged}.{sig}")[0] == 401, "token with a changed subject")
kid = json.loads(base64.urlsafe_b64decode(h + "=" * (-len(h) % 4)))["kid"]
none = base64.urlsafe_b64encode(json.dumps({"alg": "none", "typ": "JWT", "kid": kid}).encode()).rstrip(b"=").decode()
check(me(f"{none}.{p}.")[0] == 401, "unsigned token (alg none) with otherwise valid contents and key id")
short = login("tenant-a", "short-lived", "maria.renamed")["access_token"]
s1, _ = me(short)
time.sleep(4)
s2, _ = me(short)
check(s1 == 200 and s2 == 401, "expired token", f"{s1} then {s2}")

print("\n## DMS acts through its own service accounts (no user token)")
JSON = {"Content-Type": "application/json"}
SPACE_EDITOR = "58c63c02-1d89-4572-916a-870abc5a1b7d"  # built-in role id "SpaceEditor"
new_space = json.dumps({"name": "DMS documents", "driveType": "project"}).encode()
svc, prov = service_token(), service_token("dms-provisioner")
s, su = me(svc)
check(s == 200, "client-credentials token is accepted", s)
s, _, _ = oc(svc, "POST", "/graph/v1.0/drives", new_space, JSON)
check(s == 403, "daily service account (ordinary role) cannot create spaces", s)
s, b, _ = oc(prov, "POST", "/graph/v1.0/drives", new_space, JSON)
space = json.loads(b).get("id") if s == 201 else None
check(bool(space), "separate provisioning account can create a space", s)
s, b, _ = oc(prov, "POST", f"/graph/v1beta1/drives/{urllib.parse.quote(space or 'none')}/root/invite", json.dumps(
    {"recipients": [{"objectId": su.get("id"), "@libre.graph.recipient.type": "user"}], "roles": [SPACE_EDITOR]}).encode(), JSON)
check(s == 200, "and make the daily account an editor of it", s if s == 200 else b[:200])
file = f"/dav/spaces/{urllib.parse.quote(space or 'none')}/version.txt"
s, _, _ = oc(svc, "PUT", file, b"managed by the DMS")
for _ in range(40):
    s2, b, _ = oc(svc, "GET", file)
    if s2 != 425:
        break
    time.sleep(0.25)
check(s == 201 and s2 == 200 and b == b"managed by the DMS", "service account stores and reads a file", f"{s}/{s2}")
fresh = login("tenant-a", "dms-web", "maria.renamed")
s, _, _ = oc(fresh["access_token"], "GET", file)
check(s == 404, "a user's own token cannot reach files the DMS manages", s)

s, _, _ = oc(svc, "DELETE", f"/graph/v1.0/drives/{urllib.parse.quote(space or 'none')}")
check(s in (403, 404), "daily service account cannot disable the space", s)

print("\n## user is disabled in Keycloak")
admin("PUT", f"/users/{sub}", {"enabled": False})
s, b, _ = http("POST", f"{KC}/realms/tenant-a/protocol/openid-connect/token", {
    "grant_type": "refresh_token", "refresh_token": fresh["refresh_token"],
    "client_id": "dms-web", "client_secret": "poc-web"})
check(s == 400, "session can no longer be refreshed", s)
s, _ = me(fresh["access_token"])
c = claims(fresh["access_token"])
report("INFO", "access token issued before still works in OpenCloud", f"{s}, lifetime {c['exp'] - c['iat']}s")

print("\n## control: OpenCloud default settings")
server.send_signal(signal.SIGTERM)
try:
    server.wait(4)
except subprocess.TimeoutExpired:
    server.kill()
    server.wait()
ENV.pop("PROXY_OIDC_AUDIENCES")
start_opencloud()
admin("PUT", f"/users/{sub}", {"enabled": True})
s, _ = me(login("tenant-a", "other-app", "maria.renamed")["access_token"])
report("INFO", "without PROXY_OIDC_AUDIENCES, another application's token is accepted", f"{s == 200}, {s}")
print(f"\n# {fails} FAIL")
sys.exit(fails)
