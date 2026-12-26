#!/usr/bin/env python3
"""Load test (ADR-046, docs/LOAD.md) on the running development stack.
  load.py prepare [DOCUMENTS]     fill the database with 100 organizations and about so many documents (1000000)
  load.py run [PEOPLE] [SECONDS]  let so many people work at the same time (300, for 60 seconds), and compare with the goals
  load.py admin                   open the slow pages of administrators
  load.py uploads [FILES]         20 people upload so many files together (100), until all are checked, stored and found
Before measuring, wait until the search index is complete. "make reset" removes the data; there is no other way."""
import hashlib, json, os, secrets, subprocess, sys, tempfile, time, uuid
from concurrent.futures import ThreadPoolExecutor
from stack import HOST, ROOT, Browser, check, sql
import stack

SECRET = ROOT / ".build/load-secret"
GOAL, WORST = 1000, 3000  # milliseconds for 95 and 99 of 100 clicks


def prepare(documents):
    if sql("SELECT to_regnamespace('load') IS NOT NULL") == "t":
        sys.exit("The data is there already. Use make reset first.")
    subprocess.run(["scripts/files.sh", "add", "load", "Load Test", "admin@load.example"], cwd=ROOT, check=True, capture_output=True)
    SECRET.parent.mkdir(exist_ok=True)
    SECRET.write_text(secrets.token_hex(16))
    begun = time.time()
    subprocess.run(["docker", "compose", "exec", "-T", "-e", f"PGOPTIONS=-c load.documents={documents} -c load.secret={SECRET.read_text()}", "postgres",
                    "psql", "-qX", "-U", "postgres", "-d", "dms", "-1", "-f", "-"], cwd=ROOT, check=True, stdin=(ROOT / "services/dms/loadtest/seed.sql").open(), stdout=subprocess.DEVNULL)
    sql("VACUUM ANALYZE")
    print(f"{sql('SELECT count(*) FROM documents')} documents, database of {sql('SELECT pg_size_pretty(pg_database_size(current_database()))')}, {time.time() - begun:.0f} seconds")


def people():
    """2000 of them: 40 percent in the large organization, 40 in those of medium size. Each knows documents that this person may see."""
    return json.loads(sql(f"""
        WITH chosen AS (SELECT * FROM load.person WHERE org = 1 AND p < 800 UNION ALL SELECT * FROM load.person WHERE org BETWEEN 2 AND 11 AND p < 80 UNION ALL SELECT * FROM load.person WHERE org > 11 AND p < 5)
        SELECT json_agg(json_build_object('host', CASE org WHEN 1 THEN 'load' ELSE 'load-' || org END || '.localhost:8080', 'admin', p = 0 AND org < 4,
            'session', encode(sha256(convert_to('{SECRET.read_text()}' || org || ' ' || p, 'UTF8')), 'hex'),
            'departments', (SELECT json_agg(department_id) FROM department_members m WHERE m.tenant_id = chosen.tenant AND m.user_id = chosen.id),
            'documents', x.ids, 'words', x.words) ORDER BY md5(id::text))
        FROM chosen CROSS JOIN LATERAL (SELECT json_agg(d.id) AS ids, json_agg(split_part(d.title, ' ', 1 + load.number(d.id::text) % 4)) AS words
            FROM (SELECT * FROM documents d WHERE d.tenant_id = chosen.tenant AND d.owner_id = chosen.id AND d.deleted_at IS NULL ORDER BY d.id DESC LIMIT 20) d) x WHERE x.ids IS NOT NULL"""))


def click(*args):
    with tempfile.TemporaryDirectory() as place:
        program = f"{place}/loadtest"
        subprocess.run(["go", "build", "-o", program, "./loadtest"], cwd=ROOT / "services/dms", check=True)
        with open(f"{place}/people.json", "w") as f:
            json.dump(people(), f)
        rows = json.loads(subprocess.run([program, "-people", f"{place}/people.json", *args], check=True, capture_output=True, text=True, env={**os.environ, "NO_PROXY": "*"}).stdout)
    print(f"{'':28}{'clicks':>8}{'failed':>8}{'half':>8}{'95 %':>8}{'99 %':>8}{'slowest':>9}   in milliseconds")
    for r in rows:
        print(f"{r['name']:28}{r['Clicks']:8}{r['Failed']:8}{r['Median']:8}{r['P95']:8}{r['P99']:8}{r['Slowest']:9}")
        for problem in r.get("Problems", []):
            print("    " + problem)
    return {r["name"]: r for r in rows}


def run(number, seconds):
    rows = click("-at-once", str(number), "-for", f"{seconds}s")
    check(rows["all"]["Failed"] == 0, "nothing failed", rows["all"]["Failed"])
    for name, r in rows.items():
        if r["Clicks"] >= 100:  # with fewer, one slow click decides
            check(r["P95"] <= GOAL and r["P99"] <= WORST, f"{name}: 95 of 100 wait less than {GOAL / 1000:g} seconds", r)


def uploads(number):
    """Texts of 200 kB from the people of the large organization, five at a time as in the browser."""
    mark = secrets.token_hex(6)

    def person(p):
        b = Browser()
        b.cookies[f"load.{HOST}"] = {"dms_session": hashlib.sha256(f"{SECRET.read_text()}1 {p}".encode()).hexdigest()}
        return b

    def send(i):
        b = person(i % 20)
        content = f"{mark} {i} {secrets.token_hex(100_000)}".encode()
        code, upload = b.api("load", "POST", "/uploads", {"name": f"{mark} {i}.txt", "size": len(content)}, {"Idempotency-Key": str(uuid.uuid4())})
        codes = code, b.api("load", "POST", "/documents", {"upload_id": upload.get("id")})[0], b.api("load", "PUT", f"/uploads/{upload.get('id')}/content", content)[0]
        return codes == (201, 202, 202) or codes

    begun = time.time()
    with ThreadPoolExecutor(20) as pool:
        wrong = [r for r in pool.map(send, range(number)) if r is not True]
    check(not wrong, f"{number} files are accepted after {time.time() - begun:.1f} seconds", wrong[:3])
    done = {"stored": f"SELECT count(*) FROM uploads WHERE name LIKE '{mark}%' AND state = 'stored'",
            "found, also by their text": f"SELECT count(*) FROM search_entries e JOIN document_versions v ON v.tenant_id = e.tenant_id AND v.document_id = e.document_id JOIN file_texts x ON x.tenant_id = v.tenant_id AND x.file_id = v.file_id WHERE v.name LIKE '{mark}%' AND x.state = 'read' AND e.indexed >= e.wanted"}
    for what, query in done.items():
        while (n := int(sql(query))) < number and time.time() - begun < 300:
            time.sleep(1)
        check(n == number, f"all are {what} after {time.time() - begun:.0f} seconds", n)
    code, answer = person(0).api("load", "GET", f"/search?q={mark}")
    check(code == 200 and answer["results"], "an administrator finds them", (code, answer))


match sys.argv[1:]:
    case ["prepare", *n]: prepare(int(n[0]) if n else 1000000)
    case ["run", *n]: run(int(n[0]) if n else 300, int(n[1]) if len(n) > 1 else 60)
    case ["uploads", *n]: uploads(int(n[0]) if n else 100)
    case ["admin"]: click("-admin")
    case _: sys.exit(__doc__)
sys.exit(1 if stack.failed else 0)
