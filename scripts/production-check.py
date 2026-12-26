#!/usr/bin/env python3
"""Whether a real server is ready (docs/PRODUCTION.md). Usage: scripts/production.sh check [ADDRESS]
With ADDRESS nobody asks the DNS where the names lead; use it before the DOMAIN leads to this server.
Exit code is the number of things that are not right."""
import json, os, re, shutil, socket, ssl, subprocess, sys, time, urllib.parse
from pathlib import Path

ROOT = Path(__file__).resolve().parent.parent
env = {k: v.strip("'\"") for k, v in (line.split("=", 1) for line in (ROOT / ".env").read_text().splitlines() if "=" in line and line[0] != "#")}
DOMAIN, ADDRESS = env["DMS_DOMAIN"], sys.argv[1] if len(sys.argv) > 1 else None
wrong = 0


def check(ok, name, advice=""):
    global wrong
    wrong += not ok
    print(f"{'  ok  ' if ok else 'WRONG '} {name}" + (f"\n         {advice}" if not ok and advice else ""), flush=True)


def run(*args):
    r = subprocess.run(args, cwd=ROOT, capture_output=True, text=True)
    return r.stdout.strip() if r.returncode == 0 else ""


def leads_to(name):
    try:
        return {a[4][0] for a in socket.getaddrinfo(name, 443, type=socket.SOCK_STREAM)}
    except OSError:
        return set()


trust = ssl.create_default_context()
for file in (ROOT / ".https/authorities").glob("*"):
    trust.load_verify_locations(file)


def ask(name, path="/", port=443):
    """One request, as a browser would send it: code, headers, content and the end of the certificate."""
    ends, answer = 0, b""
    try:
        with socket.create_connection((ADDRESS or name, port), 10) as s:
            if port == 443:
                s = trust.wrap_socket(s, server_hostname=name)
                ends = ssl.cert_time_to_seconds(s.getpeercert()["notAfter"])
            s.sendall(f"GET {path} HTTP/1.0\r\nHost: {name}\r\n\r\n".encode())
            while part := s.recv(65536):
                answer += part
    except OSError as e:
        return 0, str(e), "", ends
    head, _, body = answer.decode(errors="replace").partition("\r\n\r\n")
    return int(head.split()[1]), head.lower(), body, ends


print("This computer")
memory = os.sysconf("SC_PAGE_SIZE") * os.sysconf("SC_PHYS_PAGES") / 2**30
check(memory > 15, f"{memory:.0f} GB of memory", "16 GB are the least, 32 GB for 100 organizations: docs/LOAD.md")
free = shutil.disk_usage(run("docker", "info", "-f", "{{.DockerRootDir}}") or "/").free / 2**30
check(free > 50, f"{free:.0f} GB free on the disk for the documents", "50 GB are the least")
version = run("docker", "version", "-f", "{{.Server.Version}}")
check(int((version or "0").split(".")[0]) >= 28, f"Docker {version}", "Version 28 or newer is needed")
driver = run("docker", "info", "-f", "{{.LoggingDriver}}")
check(driver in ("local", "journald"), "logs cannot fill the disk", f'They go to "{driver}", which keeps everything. Write {{"log-driver": "local"}} into /etc/docker/daemon.json and restart Docker')
check(run("timedatectl", "show", "-p", "NTPSynchronized", "--value") == "yes", "the clock is right", "Codes for signing in depend on it: timedatectl set-ntp true")
check(all(run("systemctl", "is-active", f"dms-{t}.timer") == "active" for t in ("storage", "backup", "note", "https", "compare")) and run("systemctl", "is-enabled", "dms.service") == "enabled",
      "backups, certificate and storage run by themselves", "scripts/production.sh timers")

print("Settings")
for name in (".env", ".env.dns", ".tenants", ".https"):
    if (ROOT / name).exists():
        check((ROOT / name).stat().st_mode & 0o077 == 0, f"only the administrator can read {name}", f"chmod go= {name}")
check(run("git", "describe", "--tags", "--exact-match") == f"v{env['DMS_VERSION']}" and not run("git", "status", "--porcelain"),
      f"exactly version {env['DMS_VERSION']}, nothing changed", "git status; scripts/production.sh update VERSION")
check(env.get("DMS_SMTP_HOST") and re.fullmatch(r"\S+@\S+\.\S+", env.get("DMS_SMTP_FROM", "")), "a mail server and a sender", "DMS_SMTP_HOST, DMS_SMTP_FROM")
check(env.get("DMS_BACKUP_DAYS", "").isdigit(), "certificates of destruction say when backups are gone", "DMS_BACKUP_DAYS")
check(env.get("DMS_BACKUP_URL", "").startswith("https://") and env.get("DMS_BACKUP_RECIPIENT"), "a place for backups, and keys", "docs/BACKUP.md")
check("//store:" not in env.get("DMS_BACKUP_URL", ""), "backups are at another place")
check(not list(ROOT.glob("recovery*")), "the keys for restoring are not here", "Take the file away from this server: docs/BACKUP.md")
check(not env.get("SECRETS_CHANGING"), "no change of passwords was interrupted", "scripts/secrets.sh continue")

print("From outside")
if not ADDRESS:
    names = {n: leads_to(n) for n in (DOMAIN, f"auth.{DOMAIN}", f"platform.{DOMAIN}", f"any-{os.getpid()}.{DOMAIN}")}
    check(names[DOMAIN] and len(set(map(frozenset, names.values()))) == 1, f"{DOMAIN} and all names below it lead to one place", str(names))
code, head, _, ends = ask(DOMAIN)
days = (ends - time.time()) / 86400
check(code == 200, f"https://{DOMAIN} answers with a certificate that browsers trust", head[:200])
check(days > 10, f"the certificate is good for {days:.0f} more days", "docs/PRODUCTION.md, “HTTPS”")
check("strict-transport-security" in head, "browsers never come back without encryption")
code, head, _, _ = ask(f"any.{DOMAIN}", port=80)
check(code == 301 and f"location: https://any.{DOMAIN}/" in head, "without encryption there is only the way to HTTPS", head[:200])
code, head, body, _ = ask(f"platform.{DOMAIN}", "/api/v1/system/status")
state = json.loads(body) if code == 200 else {}
check(state.get("status") == "ok", "all programs run", body[:300] or head[:200])
check(ask(f"auth.{DOMAIN}", "/admin/")[0] == 404 and ask(f"auth.{DOMAIN}", "/realms/master/")[0] == 404, "the administration of Keycloak is not public")
ports = {m for m in re.findall(r"(\S+?):(\d+)->", run("docker", "ps", "--format", "{{.Ports}}").replace(",", " ")) if m[0] not in ("127.0.0.1", "[::1]")}
check({p for _, p in ports} == {"80", "443"}, "only the ports 80 and 443 are open", str(ports))

print("Backups")
backups = run("scripts/backup.sh", "list")
check(backups, "there is a backup", "scripts/backup.sh run")
print("\nEverything is right." if not wrong else f"\nNot right: {wrong}.", "What no program can see: the list in docs/PRODUCTION.md.")
sys.exit(wrong)
