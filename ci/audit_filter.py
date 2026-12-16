#!/usr/bin/env python3
"""Keeps only the findings of `cargo audit --json` that concern crates of the Stratum V2 proxy.

The lock file of the upstream repository covers the whole workspace (575 crates, many of them for other applications);
the image contains only translator_sv2. Usage:

  audit_filter.py <audit.json> <tree.txt> [<accepted.txt>]

audit.json: output of `cargo audit --json --file Cargo.lock`
tree.txt:   output of `cargo tree -p translator_sv2 --no-default-features --target all -e normal --prefix none --format '{p}'`
accepted.txt: advisory ids we accept for now (ci/audit-accepted.txt); they are printed but do not fail the check.
Exit status 1 when a vulnerability that is not accepted concerns a crate of the proxy (it is printed), 0 otherwise.
"""
import json
import re
import sys


def tree_crates(text):
    """Set of (name, version) from the lines "name vX.Y.Z (...)" of cargo tree."""
    return {(m.group(1), m.group(2)) for m in re.finditer(r"(?m)^(\S+) v(\S+)", text)}


def relevant(audit, crates):
    """Vulnerabilities of the audit report whose package is in the set of crates."""
    found = audit.get("vulnerabilities", {}).get("list", [])
    return [v for v in found if (v["package"]["name"], v["package"]["version"]) in crates]


def accepted_ids(text):
    """Advisory ids of the accepted file (first word of every line that is not empty or a comment)."""
    return {l.split()[0] for l in text.splitlines() if l.strip() and not l.lstrip().startswith("#")}


def main(argv):
    if len(argv) not in (3, 4):
        sys.exit(__doc__)
    with open(argv[1]) as f:
        audit = json.load(f)
    with open(argv[2]) as f:
        crates = tree_crates(f.read())
    if not crates:
        sys.exit("error: no crates found in the cargo tree output")
    accepted = set()
    if len(argv) == 4:
        with open(argv[3]) as f:
            accepted = accepted_ids(f.read())
    total = len(audit.get("vulnerabilities", {}).get("list", []))
    hits = relevant(audit, crates)
    failing = [v for v in hits if v["advisory"]["id"] not in accepted]
    print("%d crates in translator_sv2; the whole workspace has %d findings, %d concern the proxy, %d of them accepted"
          % (len(crates), total, len(hits), len(hits) - len(failing)))
    for v in hits:
        a, p = v["advisory"], v["package"]
        patched = ", ".join(v.get("versions", {}).get("patched", [])) or "none"
        print("%s%s %s %s: %s (patched: %s)" % ("accepted: " if v not in failing else "", a["id"], p["name"], p["version"], a["title"], patched))
    return 1 if failing else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
