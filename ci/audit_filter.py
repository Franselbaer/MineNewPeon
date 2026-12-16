#!/usr/bin/env python3
"""Keeps only the findings of `cargo audit --json` that concern crates of the Stratum V2 proxy.

The lock file of the upstream repository covers the whole workspace (575 crates, many of them for other applications);
the image contains only translator_sv2. Usage:

  audit_filter.py <audit.json> <tree.txt>

audit.json: output of `cargo audit --json --file Cargo.lock`
tree.txt:   output of `cargo tree -p translator_sv2 --no-default-features --target all -e normal --prefix none --format '{p}'`
Exit status 1 when a vulnerability concerns a crate of the proxy (it is printed), 0 otherwise.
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


def main(argv):
    if len(argv) != 3:
        sys.exit(__doc__)
    with open(argv[1]) as f:
        audit = json.load(f)
    with open(argv[2]) as f:
        crates = tree_crates(f.read())
    if not crates:
        sys.exit("error: no crates found in the cargo tree output")
    total = len(audit.get("vulnerabilities", {}).get("list", []))
    hits = relevant(audit, crates)
    print("%d crates in translator_sv2; the whole workspace has %d findings, %d concern the proxy" % (len(crates), total, len(hits)))
    for v in hits:
        a, p = v["advisory"], v["package"]
        patched = ", ".join(v.get("versions", {}).get("patched", [])) or "none"
        print("%s %s %s: %s (patched: %s)" % (a["id"], p["name"], p["version"], a["title"], patched))
    return 1 if hits else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
