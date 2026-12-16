#!/usr/bin/env python3
"""Offline tests for ci/audit_filter.py."""
import unittest

import audit_filter as af

TREE = """translator_sv2 v0.9.2 (/work/translator)
serde_json v1.0.149
tokio v1.52.3 (*)
rustls v0.23.40
"""

AUDIT = {"vulnerabilities": {"list": [
    {"advisory": {"id": "RUSTSEC-1", "title": "serde_json overflow"}, "package": {"name": "serde_json", "version": "1.0.149"},
     "versions": {"patched": [">=1.0.150"]}},
    {"advisory": {"id": "RUSTSEC-2", "title": "zip extraction"}, "package": {"name": "zip", "version": "3.0.0"},
     "versions": {"patched": []}},
    {"advisory": {"id": "RUSTSEC-3", "title": "old rustls"}, "package": {"name": "rustls", "version": "0.21.12"},
     "versions": {"patched": []}},
]}}


class Tests(unittest.TestCase):
    def test_tree_crates(self):
        self.assertEqual(af.tree_crates(TREE), {("translator_sv2", "0.9.2"), ("serde_json", "1.0.149"),
                                                ("tokio", "1.52.3"), ("rustls", "0.23.40")})

    def test_only_crates_of_the_tree_count_and_the_version_must_match(self):
        hits = af.relevant(AUDIT, af.tree_crates(TREE))
        self.assertEqual([h["advisory"]["id"] for h in hits], ["RUSTSEC-1"])  # zip is not in the tree, rustls 0.21 is another version

    def test_accepted_ids_ignore_comments_and_reasons(self):
        self.assertEqual(af.accepted_ids("# c\n\nRUSTSEC-1 serde_json waiting for upstream\n  RUSTSEC-9 x y\n"), {"RUSTSEC-1", "RUSTSEC-9"})

    def test_no_findings(self):
        self.assertEqual(af.relevant({"vulnerabilities": {"list": []}}, af.tree_crates(TREE)), [])
        self.assertEqual(af.relevant({}, af.tree_crates(TREE)), [])


if __name__ == "__main__":
    unittest.main()
