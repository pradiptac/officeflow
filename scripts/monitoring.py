#!/usr/bin/env python3
"""Tests deployments/monitoring against the running stack: whether the programs give their numbers only
to those who know the token, whether every chart gets something, and whether operators get an email when a
program stops. Starts and stops Prometheus, and stops the provisioner for a moment. Needs an operator
(e2e and smoke make one), or makes one."""
import json, re, subprocess, sys, time, urllib.parse
from stack import AUTH, MAIL, ROOT, TRUST, check, compose, env, http, sql, tenantctl
import stack

FILES = ["--env-file", ".env", "-f", "deployments/monitoring/compose.yaml"]


def monitoring(*args):
    # Its compose file is another one than that of the stack, whatever COMPOSE_FILE says.
    return subprocess.run(["docker", "compose", *FILES, *args], cwd=ROOT, capture_output=True, text=True)


def wget(url, *headers):
    r = monitoring("exec", "-T", "prometheus", "wget", "-qO-", *[f"--header={h}" for h in headers], url)
    return r.stdout if r.returncode == 0 else r.stderr


def numbers(program, *authorization):
    """Asks a program itself, as Prometheus does."""
    r = subprocess.run(["docker", "run", "--rm", "--network", "dms_monitoring", *TRUST, "dms-web:dev", "node", "-e",
                        "const [url, a] = process.argv.slice(1); fetch(url, { headers: a ? { authorization: a } : {} }).then(async (r) => console.log(r.status, await r.text()))",
                        f"https://{program}:9090/metrics", *authorization], capture_output=True, text=True, timeout=60)
    return r.stdout or r.stderr


def ask(path, **query):
    return json.loads(wget(f"http://127.0.0.1:9090/api/v1/{path}?{urllib.parse.urlencode(query)}"))["data"]


def later(minutes):
    """Lets time pass for the alerts, so that the test need not wait."""
    sql(f"""UPDATE platform_alerts SET begun_at = begun_at - interval '{minutes} minutes', seen_at = seen_at - interval '{minutes} minutes', told_at = told_at - interval '{minutes} minutes';
        UPDATE platform_watch SET mailed_at = mailed_at - interval '{minutes} minutes'""")


def until(what, ready, seconds=45):
    end = time.time() + seconds
    while not (result := ready()) and time.time() < end:
        time.sleep(1)
    check(result, what, f"not within {seconds} seconds")
    return result


def mails(subject):
    found = json.loads(http(f"/api/v1/search?{urllib.parse.urlencode({'query': f'subject:"{subject}"'})}", MAIL)[1])["messages"]
    return [m for m in found if m["Created"] >= begun]


def failures():
    text = numbers("platform", "Bearer " + token)
    return float(re.search(r"^dms_logins_failed_total (\S+)", text, re.M)[1])


token = env["DMS_METRICS_TOKEN"]
begun = time.strftime("%Y-%m-%dT%H:%M:%S", time.gmtime())
already = "prometheus" in monitoring("ps", "--services", "--status", "running").stdout
r = monitoring("up", "--wait", "prometheus")
if r.returncode:
    sys.exit(r.stderr)
try:
    for program in ("api", "worker", "platform"):
        for wrong in ([], ["Bearer x"]):
            answer = numbers(program, *wrong)
            check(answer.startswith("401 ") and "dms_" not in answer, f"{program} gives no numbers {'with a wrong' if wrong else 'without a'} token", answer[:200])

    # An operator learns that a program is silent.
    if sql("SELECT count(*) FROM operators WHERE active") == "0":
        tenantctl("operator-add", "watch@host.example")
    status = lambda: json.loads(http("/api/v1/system/status", "platform.localhost:8080")[1]).get("status")
    until("the public status is ok", lambda: status() == "ok", 90)
    compose("stop", "provisioner")
    silent = "FROM platform_alerts WHERE kind = 'program_silent' AND program = 'provisioner' AND ended_at IS NULL"
    until("somebody notices that a program is silent", lambda: sql(f"SELECT count(*) {silent}") == "1")
    later(12)
    before = failures()
    until("operators get an email", lambda: mails("Urgent"))
    names = [m["ID"] for m in mails("Urgent")]
    text = names and json.loads(http(f"/api/v1/message/{names[0]}", MAIL)[1])["Text"]
    check(text and "The program “setup program” gives no sign of life" in text and "http://platform.localhost:8080/health" in text, "the email says what is wrong", str(text))
    compose("start", "provisioner")

    # Keycloak counts who fails.
    for _ in range(3):
        http("/realms/dev/protocol/openid-connect/token", AUTH, {"grant_type": "password", "client_id": "admin-cli", "username": "nobody", "password": "x"})
    until("failed logins are counted", lambda: failures() >= before + 3)

    end, up = time.time() + 60, {}
    while len(up) < 3 and time.time() < end:
        up = {t["labels"]["program"]: t for t in ask("targets", state="active")["activeTargets"] if t["health"] == "up"}
        time.sleep(1)
    check(sorted(up) == ["api", "platform", "worker"], "Prometheus gets the numbers of all programs", str(sorted(up)))
    time.sleep(16)  # a rate needs two rounds

    known = {n for n in ask("label/__name__/values") if n.startswith("dms_")}
    # Nothing has to be wrong during this test.
    quiet = {"dms_alerts", "dms_tenants_with_notice", "dms_problems", "dms_backup_age_seconds", "dms_destruction_list_age_seconds"}
    dashboard = json.loads((ROOT / "deployments/monitoring/dashboards/dms.json").read_text())
    queries = [(p["title"], t["expr"]) for p in dashboard["panels"] for t in p.get("targets", [])]
    named = {n for _, q in queries for n in re.findall(r"\bdms_\w+", q)}
    check(len(queries) > 25 and named - known <= quiet, "every number in the charts exists", str(sorted(named - known - quiet)))
    offered = {n for n in known if not n.endswith(("_bucket", "_sum", "_created"))}
    check(offered <= named, "every number is in a chart", str(sorted(offered - named)))
    for title, q in queries:
        q = q.replace("$__rate_interval_ms", "60000").replace("$__rate_interval", "1m")
        r = json.loads(wget("http://127.0.0.1:9090/api/v1/query?" + urllib.parse.urlencode({"query": q})) or '{"status": "no answer"}')
        check(r["status"] == "success", f"chart: {title}", f"{q}: {r}")
    leaked = [s for s in compose("run", "--rm", "-T", "tenantctl", "list").split() if re.fullmatch(r"[a-z][a-z0-9-]{2,}", s) and s not in ("active", "suspended", "provisioning")]
    text = json.dumps(ask("series", **{"match[]": '{__name__=~"dms_.+"}'}))
    check(leaked and not [s for s in leaked if f'"{s}"' in text], "no number names an organization", str([s for s in leaked if f'"{s}"' in text]))
finally:
    if not already:
        monitoring("down", "--volumes")
print(f"{stack.failed} failed")
sys.exit(stack.failed > 0)
