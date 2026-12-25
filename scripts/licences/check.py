#!/usr/bin/env python3
"""Checks dependency licences against the policy in ADR-012 and writes an inventory.

Usage:  check.py OUTPUT.csv SOURCE...
A source is a syft JSON file (syft scan IMAGE -o syft-json=FILE), a CSV file with the
columns "module name" and "license", or the JSON of `pnpm licenses list --json`.

Exit code 1 if an application package has a licence that is refused or not known.
Operating system packages (apk, deb, rpm) are listed but do not fail the check: they
are separate programs in the image, and their terms are met by offering their source.
"""
import csv, json, re, sys
from pathlib import Path

ALLOWED = """0BSD AFL-2.1 Apache-2.0 Artistic-2.0 BlueOak-1.0.0 BSD-2-Clause BSD-2-Clause-Views BSD-3-Clause BSL-1.0 CC-BY-3.0
CC-BY-4.0 CC0-1.0 ISC MIT MIT-0 OFL-1.1 PSF-2.0 Python-2.0 Public-Domain Unicode-3.0 Unlicense WTFPL X11 Zlib""".split()
# File-level or library copyleft: fine when unmodified; changes to these files must be published.
CONDITIONAL = "CDDL-1.0 CDDL-1.1 EPL-1.0 EPL-2.0 LGPL-2.1 LGPL-3.0 MPL-2.0".split()
ALIASES = {"apache license 2.0": "Apache-2.0", "apache license, version 2.0": "Apache-2.0", "bsd": "BSD-3-Clause", "mit/x11": "MIT",
           "the apache software license, version 2.0": "Apache-2.0", "public domain": "Public-Domain", "mplv2.0": "MPL-2.0"}
# Checked by hand in the package's own licence file, because the scanner reports nothing usable.
_verified = json.loads((Path(__file__).parent / "verified.json").read_text())
VERIFIED = _verified["packages"]
NOTICES = _verified["notice_files"]  # checksums of attribution files that the scanner reports as unnamed licences
OS_TYPES = {"apk", "deb", "rpm"}


def verdict(licence):
    """allowed, conditional, refused or unknown for an SPDX-like expression. OR takes the best choice, AND the worst part."""
    licence = ALIASES.get(licence.strip().lower(), licence.strip())
    order = ["allowed", "conditional", "unknown", "refused"]
    depth, parts = 0, {"OR": [0], "AND": [0]}
    for m in re.finditer(r"\(|\)| OR | AND ", licence):
        depth += {"(": 1, ")": -1}.get(m.group(), 0)
        if depth == 0 and m.group().strip() in parts:
            parts[m.group().strip()] += [m.start(), m.end()]
    for op, pick in (("OR", min), ("AND", max)):
        if len(parts[op]) > 1:
            cuts = parts[op] + [len(licence)]
            return pick((verdict(licence[a:b]) for a, b in zip(cuts[::2], cuts[1::2])), key=order.index)
    if licence.startswith("(") and licence.endswith(")"):
        return verdict(licence[1:-1])
    name = re.sub(r"(-only|-or-later|\+)$", "", licence.split(" WITH ")[0])
    if name in ALLOWED:
        return "allowed"
    if name in CONDITIONAL or "WITH Classpath-exception" in licence:
        return "conditional"
    return "refused" if re.match(r"(AGPL|GPL|SSPL|BUSL|RSAL|Elastic|Commons-Clause|CC-BY-NC)", name) else "unknown"


def read(path):
    if path.suffix == ".csv":
        with open(path, newline="") as f:
            for row in csv.DictReader(f):
                name, _, version = row["module name"].rpartition("@")
                yield "npm", name, version, row["license"]
        return
    data = json.loads(path.read_text())
    if "artifacts" in data:
        for a in data["artifacts"]:
            found = sorted({x.get("spdxExpression") or x["value"] for x in a["licenses"]} - NOTICES.keys())
            # Several findings for one package mean several licence files, so all of them apply.
            yield a["type"], a["name"], a["version"], " AND ".join(f"({x})" if " " in x else x for x in found)
    else:
        for licence, packages in data.items():
            for p in packages:
                yield "npm", p["name"], " ".join(p["versions"]), "" if licence == "Unknown" else licence


def main():
    out, rows, failed = Path(sys.argv[1]), set(), 0
    for source in map(Path, sys.argv[2:]):
        for kind, name, version, licence in read(source):
            if name.startswith("github.com/pradiptac/officeflow/"):  # our own code
                continue
            licence = VERIFIED.get(name, {}).get("licence", licence)
            rows.add((source.name.split(".")[0], kind, name, version, licence, verdict(licence) if licence else "unknown"))
    with open(out, "w", newline="") as f:
        w = csv.writer(f, lineterminator="\n")
        w.writerow(["source", "type", "package", "version", "licence", "verdict"])
        w.writerows(sorted(rows))
    for kinds, title in ((False, "application packages"), (True, "operating system packages")):
        group = [r for r in rows if (r[1] in OS_TYPES) == kinds]
        print(f"{title}: " + ", ".join(f"{sum(r[5] == v for r in group)} {v}" for v in ("allowed", "conditional", "refused", "unknown")))
    for r in sorted(rows):
        if r[5] in ("refused", "unknown") and r[1] not in OS_TYPES:
            failed = 1
            print(f"  {r[5]}: {r[0]} {r[2]} {r[3]} [{r[4] or 'no licence found'}]")
    return failed


if __name__ == "__main__":
    sys.exit(main())
