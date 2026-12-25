"""Proof-of-concept lifecycle of one tenant's file platform: create, backup, restore, delete.

A tenant is a Keycloak realm, an S3 user with its own bucket, and an OpenCloud container
with a config and data directory. Not production code: secrets are kept in the
tenant directory (mode 0600) instead of a secret manager, and backups are not encrypted.
"""
import concurrent.futures as cf
import hashlib, json, os, re, secrets, shutil, ssl, subprocess, time, uuid
import urllib.error, urllib.parse, urllib.request
from pathlib import Path

import boto3
from botocore.config import Config
from botocore.exceptions import ClientError

OPENCLOUD = "opencloudeu/opencloud:9.1.2@sha256:f0ca354de614f4196ce67e9a2bd896baf3b08e77fe5794ba3c7905b056cf0d66"
KEYCLOAK = "quay.io/keycloak/keycloak:26.8.4"
# Services the DMS replaces or does not use (ADR-005, Solr search, no direct users).
UNUSED = "web,idp,search,thumbnails,sse,ocm,ocs,webfinger,app-provider,app-registry,auth-app,activitylog,userlog,clientlog,eventhistory"
OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}), urllib.request.HTTPSHandler(
    context=ssl._create_unverified_context()))  # local proof, self-signed certificate


class Error(Exception):
    pass


def run(*cmd, ok=(0,), **kw):
    r = subprocess.run([str(c) for c in cmd], capture_output=True, text=True, **kw)
    if r.returncode not in ok:
        raise Error(f"{cmd[0]} {cmd[1]} failed: {(r.stderr or r.stdout).strip()[-400:]}")
    return r.stdout.strip()


def http(method, url, body=None, headers=None, timeout=30):
    if isinstance(body, dict):
        body = urllib.parse.urlencode(body).encode()
    try:
        with OPENER.open(urllib.request.Request(url, data=body, method=method, headers=headers or {}), timeout=timeout) as r:
            return r.status, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.read()
    except OSError as e:
        return 0, repr(e).encode()


def sha256(path):
    with open(path, "rb") as f:
        return hashlib.file_digest(f, "sha256").hexdigest()


class Platform:
    """Shared infrastructure the tenants run on."""

    def __init__(self, root, network, kc_url, kc_password, s3_url, s3_container, s3_root, kc_db_env):
        self.root, self.network, self.kc_url, self.kc_password = Path(root), network, kc_url, kc_password
        self.s3_url, self.s3_container, self.s3_root, self.kc_db_env = s3_url, s3_container, s3_root, kc_db_env

    # Keycloak
    def kc(self, method, path, body=None):
        s, b = http("POST", f"{self.kc_url}/realms/master/protocol/openid-connect/token", {
            "grant_type": "password", "client_id": "admin-cli", "username": "admin", "password": self.kc_password})
        if s != 200:
            raise Error(f"Keycloak admin login: {s}")
        s, b = http(method, f"{self.kc_url}/admin/realms{path}", json.dumps(body).encode() if body is not None else None,
                    {"Authorization": "Bearer " + json.loads(b)["access_token"], "Content-Type": "application/json"})
        return s, json.loads(b) if b[:1] in (b"{", b"[") else b

    def export_realm(self, realm, out):
        """Full export with users, password hashes and signing keys; a second Keycloak process reads the database."""
        out.mkdir(parents=True)
        out.chmod(0o777)
        run("docker", "run", "--rm", "--network", self.network, *self.kc_db_env, "-v", f"{out}:/out", KEYCLOAK,
            "export", "--realm", realm, "--users", "same_file", "--file", "/out/realm.json")
        out.chmod(0o700)

    # S3
    def s3_admin(self, *args, ok=(0,)):
        return run("docker", "exec", self.s3_container, "versitygw", "admin", "--endpoint-url", "http://127.0.0.1:7070",
                   "--access", self.s3_root[0], "--secret", self.s3_root[1], *args, ok=ok)

    def s3(self, access, secret):
        return boto3.client("s3", endpoint_url=self.s3_url, aws_access_key_id=access, aws_secret_access_key=secret,
                            region_name="us-east-1", config=Config(s3={"addressing_style": "path"}, proxies={},
                                                                   retries={"max_attempts": 3}, max_pool_connections=16))


class Tenant:
    def __init__(self, platform, name):
        if not re.fullmatch(r"[a-z][a-z0-9-]{1,30}", name):
            raise Error("invalid tenant name")
        self.p, self.name = platform, name
        self.dir = platform.root / name
        self.realm = self.bucket = self.container = f"dms-{name}"
        self.state = json.loads((self.dir / "state.json").read_text()) if (self.dir / "state.json").exists() else {}

    # helpers
    def save(self):
        tmp = self.dir / "state.tmp"
        with open(os.open(tmp, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
            json.dump(self.state, f, indent=1)
        tmp.replace(self.dir / "state.json")

    @property
    def url(self):
        return f"https://127.0.0.1:{self.state['port']}"

    def token(self, client="dms-service"):
        s, b = http("POST", f"{self.p.kc_url}/realms/{self.realm}/protocol/openid-connect/token", {
            "grant_type": "client_credentials", "client_id": client, "client_secret": self.state["clients"][client]["secret"]})
        if s != 200:
            raise Error(f"token for {client}: {s}")
        return json.loads(b)["access_token"]

    def call(self, method, path, body=None, headers=None, client="dms-service", token=None):
        return http(method, self.url + path, body, {"Authorization": f"Bearer {token or self.token(client)}", **(headers or {})})

    def s3(self):
        return self.p.s3(self.state["s3_access"], self.state["s3_secret"])

    def objects(self):
        for page in self.s3().get_paginator("list_objects_v2").paginate(Bucket=self.bucket):
            yield from (o["Key"] for o in page.get("Contents", []))

    def leftovers(self):
        """Resources that exist for this tenant name."""
        found = []
        if self.dir.exists():
            found.append("directory")
        if run("docker", "ps", "-aq", "--filter", f"name=^{self.container}$"):
            found.append("container")
        if self.p.kc("GET", f"/{self.realm}")[0] == 200:
            found.append("realm")
        if re.search(rf"^{re.escape(self.bucket)}\s", self.p.s3_admin("list-buckets"), re.M):
            found.append("bucket")
        if re.search(rf"^{re.escape(self.bucket)}\s", self.p.s3_admin("list-users"), re.M):
            found.append("s3 user")
        return found

    # steps; each can be repeated, so an interrupted create or restore is finished by running it again
    def ensure_state(self, port, services):
        self.dir.mkdir(mode=0o700, parents=True, exist_ok=True)
        if not self.state:
            self.state = {"name": self.name, "port": port, "exclude": services, "s3_access": self.bucket,
                          "s3_secret": secrets.token_urlsafe(32), "clients": {
                              c: {"secret": secrets.token_urlsafe(32), "subject": str(uuid.uuid4())}
                              for c in ("dms-service", "dms-provisioner")}}
            self.save()

    def ensure_realm(self, exported=None):
        if self.p.kc("GET", f"/{self.realm}")[0] == 200:
            return
        mapper = lambda n, kind, cfg: {"name": n, "protocol": "openid-connect", "protocolMapper": kind, "config": cfg}
        roles = {"dms-service": "opencloudUser", "dms-provisioner": "opencloudSpaceAdmin"}
        rep = exported or {
            "realm": self.realm, "enabled": True, "sslRequired": "none",
            "roles": {"realm": [{"name": r} for r in roles.values()]},
            "clients": [{"clientId": c, "secret": v["secret"], "publicClient": False, "standardFlowEnabled": False,
                         "serviceAccountsEnabled": True, "protocolMappers": [
                             mapper("audience", "oidc-audience-mapper",
                                    {"included.custom.audience": self.realm, "access.token.claim": "true"}),
                             mapper("name", "oidc-hardcoded-claim-mapper",
                                    {"claim.name": "name", "claim.value": c, "jsonType.label": "String",
                                     "access.token.claim": "true"})]} for c, v in self.state["clients"].items()],
            "users": [{"id": v["subject"], "username": f"service-account-{c}", "enabled": True,
                       "serviceAccountClientId": c, "realmRoles": [roles[c]]} for c, v in self.state["clients"].items()]}
        s, b = self.p.kc("POST", "", rep)
        if s not in (201, 409):
            raise Error(f"create realm: {s} {b}")

    def ensure_bucket(self):
        if not re.search(rf"^{re.escape(self.bucket)}\s", self.p.s3_admin("list-users"), re.M):
            self.p.s3_admin("create-user", "-a", self.state["s3_access"], "-s", self.state["s3_secret"], "-r", "user")
        if not re.search(rf"^{re.escape(self.bucket)}\s", self.p.s3_admin("list-buckets"), re.M):
            self.p.s3(*self.p.s3_root).create_bucket(Bucket=self.bucket)
        self.p.s3_admin("change-bucket-owner", "-b", self.bucket, "-o", self.state["s3_access"])

    def ensure_instance(self):
        for d in ("config", "data"):
            (self.dir / d).mkdir(mode=0o700, exist_ok=True)
            os.chown(self.dir / d, 1000, 1000)
        env = {
            "OC_URL": self.url, "PROXY_HTTP_ADDR": "0.0.0.0:9200", "OC_INSECURE": "true", "OC_LOG_LEVEL": "error",
            "OC_EXCLUDE_RUN_SERVICES": self.state["exclude"], "OC_OIDC_ISSUER": f"http://keycloak:8080/realms/{self.realm}",
            "PROXY_OIDC_ACCESS_TOKEN_VERIFY_METHOD": "jwt", "PROXY_OIDC_SKIP_USER_INFO": "true",
            "PROXY_OIDC_AUDIENCES": self.realm, "PROXY_USER_OIDC_CLAIM": "sub", "PROXY_USER_CS3_CLAIM": "username",
            "PROXY_AUTOPROVISION_ACCOUNTS": "true", "PROXY_AUTOPROVISION_CLAIM_USERNAME": "sub",
            "GRAPH_USERNAME_MATCH": "none", "PROXY_ROLE_ASSIGNMENT_DRIVER": "oidc",
            "PROXY_ROLE_ASSIGNMENT_OIDC_CLAIM": "realm_access.roles", "STORAGE_USERS_DRIVER": "decomposeds3",
            "STORAGE_USERS_DECOMPOSEDS3_ENDPOINT": "http://s3:7070", "STORAGE_USERS_DECOMPOSEDS3_REGION": "us-east-1",
            "STORAGE_USERS_DECOMPOSEDS3_BUCKET": self.bucket, "STORAGE_USERS_DECOMPOSEDS3_ACCESS_KEY": self.state["s3_access"],
            "STORAGE_USERS_DECOMPOSEDS3_SECRET_KEY": self.state["s3_secret"]}
        with open(os.open(self.dir / "env", os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
            f.writelines(f"{k}={v}\n" for k, v in env.items())
        mounts = ["-v", f"{self.dir}/config:/etc/opencloud", "-v", f"{self.dir}/data:/var/lib/opencloud"]
        if not (self.dir / "config/opencloud.yaml").exists():
            run("docker", "run", "--rm", *mounts, OPENCLOUD, "init", "--insecure", "true")
        if not run("docker", "ps", "-aq", "--filter", f"name=^{self.container}$"):
            run("docker", "run", "-d", "--name", self.container, "--network", self.p.network, "--label", f"dms.tenant={self.name}",
                "--stop-timeout", "30", "-p", f"127.0.0.1:{self.state['port']}:9200", "--env-file", self.dir / "env", *mounts, OPENCLOUD)
        else:
            run("docker", "start", self.container)
        self.wait_ready()

    def wait_ready(self, seconds=60):
        """Users and files are served by different OpenCloud services, and the user part is up first."""
        end, space = time.time() + seconds, self.state.get("space")
        while time.time() < end:
            if self.call("GET", "/graph/v1.0/me")[0] == 200 and (not space or self.call(
                    "PROPFIND", f"/dav/spaces/{urllib.parse.quote(space)}", None, {"Depth": "0"})[0] == 207):
                return
            time.sleep(0.3)
        raise Error(f"{self.name} is not ready: " + run("docker", "logs", "--tail", "5", self.container))

    def ensure_space(self):
        if self.state.get("space"):
            return
        js = {"Content-Type": "application/json"}
        me = json.loads(self.call("GET", "/graph/v1.0/me")[1])["id"]
        s, b = self.call("GET", "/graph/v1.0/me/drives", client="dms-provisioner")
        space = next((d["id"] for d in json.loads(b).get("value", []) if d["name"] == "DMS documents"), None)
        if not space:
            s, b = self.call("POST", "/graph/v1.0/drives", json.dumps({"name": "DMS documents", "driveType": "project"}).encode(),
                             js, client="dms-provisioner")
            if s != 201:
                raise Error(f"create space: {s}")
            space = json.loads(b)["id"]
        s, b = self.call("POST", f"/graph/v1beta1/drives/{urllib.parse.quote(space)}/root/invite", json.dumps({
            "recipients": [{"objectId": me, "@libre.graph.recipient.type": "user"}],
            "roles": ["58c63c02-1d89-4572-916a-870abc5a1b7d"]}).encode(), js, client="dms-provisioner")
        if s not in (200, 409):
            raise Error(f"add daily account to space: {s} {b[:200]}")
        self.state["space"] = space
        self.save()

    # lifecycle
    def create(self, port, exclude=UNUSED):
        self.ensure_state(port, exclude)
        with cf.ThreadPoolExecutor(2) as ex:
            for f in [ex.submit(self.ensure_realm), ex.submit(self.ensure_bucket)]:
                f.result()
        self.ensure_instance()
        self.ensure_space()
        return self

    def backup(self, dest, stop=False):
        """Metadata is copied before the objects: a blob is stored before its file becomes readable and never changes
        afterwards, so every file that was readable before the copy finds its blob. Uploads in flight may be
        restored unreadable, so back up the DMS database first. manifest.json is written last."""
        dest = Path(dest)
        dest.mkdir(mode=0o700, parents=True)
        t0 = time.time()
        with cf.ThreadPoolExecutor(1) as ex:
            realm = ex.submit(self.p.export_realm, self.realm, dest / "realm")
            if stop:
                run("docker", "stop", self.container)
            try:
                # tar exits 1 when a file changed while it was read, which is expected on a running instance
                run("tar", "--xattrs", "--numeric-owner", "-C", self.dir, "-cf", dest / "instance.tar", "state.json", "config", "data",
                    ok=(0,) if stop else (0, 1))
                s3, keys = self.s3(), list(self.objects())

                def fetch(key):
                    path = dest / "objects" / key
                    path.parent.mkdir(parents=True, exist_ok=True)
                    try:
                        s3.download_file(self.bucket, key, str(path))
                    except ClientError as e:
                        if e.response["Error"]["Code"] not in ("404", "NoSuchKey"):  # purged since the listing
                            raise
                with cf.ThreadPoolExecutor(16) as pool:
                    list(pool.map(fetch, keys))
            finally:
                if stop:
                    run("docker", "start", self.container)
                    self.wait_ready()
            down = time.time() - t0 if stop else 0
            realm.result()
        files = {str(f.relative_to(dest)): sha256(f) for f in sorted(dest.rglob("*")) if f.is_file()}
        (dest / "manifest.json").write_text(json.dumps(
            {"tenant": self.name, "image": OPENCLOUD, "created": time.strftime("%FT%TZ", time.gmtime()), "files": files}))
        return {"seconds": time.time() - t0, "downtime": down, "objects": len(files) - 2}

    @classmethod
    def restore(cls, platform, name, src):
        src, t = Path(src), cls(platform, name)
        if not (src / "manifest.json").exists():
            raise Error("backup is incomplete: no manifest")
        manifest = json.loads((src / "manifest.json").read_text())
        if manifest["tenant"] != name:
            raise Error(f"backup belongs to tenant {manifest['tenant']}")
        have = {str(f.relative_to(src)) for f in src.rglob("*") if f.is_file()} - {"manifest.json"}
        if have != set(manifest["files"]) or any(sha256(src / f) != h for f, h in manifest["files"].items()):
            raise Error("backup is damaged: checksums do not match the manifest")
        if found := t.leftovers():
            raise Error(f"tenant already exists ({', '.join(found)}); restore never overwrites")
        t.dir.mkdir(mode=0o700, parents=True)
        run("tar", "--xattrs", "--xattrs-include=*", "--numeric-owner", "-C", t.dir, "-xpf", src / "instance.tar")
        t.state = json.loads((t.dir / "state.json").read_text())
        t.ensure_realm(json.loads((src / "realm/realm.json").read_text()))
        t.ensure_bucket()
        s3 = t.s3()
        with cf.ThreadPoolExecutor(16) as pool:
            list(pool.map(lambda f: s3.upload_file(str(src / f), t.bucket, f.removeprefix("objects/")),
                          [f for f in manifest["files"] if f.startswith("objects/")]))
        t.ensure_instance()
        return t

    def delete(self, confirm):
        """Destroys the tenant's live data. Backups are separate and expire under their own policy."""
        if confirm != self.name:
            raise Error("confirmation does not match the tenant name")
        if run("docker", "ps", "-aq", "--filter", f"name=^{self.container}$"):
            if run("docker", "inspect", "-f", '{{index .Config.Labels "dms.tenant"}}', self.container) != self.name:
                raise Error("container was not created by this tool")
            run("docker", "rm", "-f", self.container)
        s3 = self.s3()
        for u in s3.list_multipart_uploads(Bucket=self.bucket).get("Uploads", []):
            s3.abort_multipart_upload(Bucket=self.bucket, Key=u["Key"], UploadId=u["UploadId"])
        with cf.ThreadPoolExecutor(16) as pool:
            list(pool.map(lambda k: s3.delete_object(Bucket=self.bucket, Key=k), list(self.objects())))
        s3.delete_bucket(Bucket=self.bucket)
        self.p.s3_admin("delete-user", "-a", self.state["s3_access"])
        self.p.kc("DELETE", f"/{self.realm}")
        shutil.rmtree(self.dir)
