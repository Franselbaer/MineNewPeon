#!/usr/bin/env python3
"""Offline tests for ci/alpine_update.py (run: python3 -m unittest discover -s ci)."""
import datetime
import hashlib
import os
import tempfile
import unittest

import alpine_update as au

YAML = """---
-
  title: "Raspberry Pi"
  desc: |
    First generation Pis.
  branch: v3.24
  arch: armv7
  version: 3.24.5
  flavor: alpine-rpi
  file: alpine-rpi-3.24.5-armv7.tar.gz
  size: 1
  sha256: %s
  sha512: ff
-
  title: "Raspberry Pi Disk Image"
  branch: v3.24
  arch: armv7
  version: 3.24.5
  flavor: alpine-rpi
  file: alpine-rpi-3.24.5-armv7.img.gz
  sha256: 1111111111111111111111111111111111111111111111111111111111111111
-
  title: "Raspberry Pi"
  branch: v3.24
  arch: armv7
  version: 3.24.4
  flavor: alpine-rpi
  file: alpine-rpi-3.24.4-armv7.tar.gz
  sha256: 2222222222222222222222222222222222222222222222222222222222222222
-
  title: "Netboot"
  version: 3.24.6
  flavor: alpine-netboot
  file: alpine-netboot-3.24.6-armv7.tar.gz
  sha256: 3333333333333333333333333333333333333333333333333333333333333333
""" % ("a" * 64)

INDEX = '<a href="../">../</a><a href="edge/">edge/</a><a href="latest-stable/">latest-stable/</a>' \
        '<a href="v3.9/">v3.9/</a><a href="v3.10/">v3.10/</a><a href="v3.24/">v3.24/</a><a href="v3.25/">v3.25/</a>'

ENV = """# Pinned versions
ALPINE_VER=3.24.4
# SHA-256 of alpine-rpi-3.24.4-<arch>.tar.gz, fetched from the Alpine mirror on 2026-12-14 and checked against the .sha256 there.
ALPINE_RPI_SHA256_ARMV6=0
ALPINE_RPI_SHA256_ARMV7=0
ALPINE_RPI_SHA256_AARCH64=0
ALPINE_IMAGE=docker.io/library/alpine@sha256:0
NETBOOT_VMLINUZ_SHA256=0
NETBOOT_INITRAMFS_SHA256=0
NETBOOT_MODLOOP_SHA256=0
NETBOOT_AARCH64_VMLINUZ_SHA256=0
NETBOOT_AARCH64_INITRAMFS_SHA256=0
NETBOOT_AARCH64_MODLOOP_SHA256=0
"""


BASE = """# comment
golang 1.24-bookworm docker.io/library/golang@sha256:aa
alpine 3.24 docker.io/library/alpine@sha256:bb
debian bookworm docker.io/library/debian@sha256:cc
"""


def fake_fetch(url, headers=None, retries=3, method="GET"):
    if url.endswith("latest-releases.yaml"):
        arch = url.split("/")[-2]
        return YAML.replace("armv7", arch).encode(), {}
    if url == au.MIRROR + "/":
        return INDEX.encode(), {}
    if url == au.TOKEN_URL:
        return b'{"token": "t"}', {}
    if url.startswith(au.REGISTRY):
        assert headers["Authorization"] == "Bearer t" and method == "HEAD"
        return b"", {"Docker-Content-Digest": "sha256:" + "d" * 64}
    if "/netboot-" in url:
        return url.encode(), {}
    raise AssertionError("unexpected URL " + url)


class Tests(unittest.TestCase):
    def test_parse_rpi_entries_only_rpi_tarballs_and_images(self):
        got = au.parse_rpi_entries(YAML)
        self.assertEqual([g[1] for g in got], [
            "alpine-rpi-3.24.5-armv7.tar.gz", "alpine-rpi-3.24.5-armv7.img.gz", "alpine-rpi-3.24.4-armv7.tar.gz"])

    def test_latest_patch_ignores_other_flavors(self):
        self.assertEqual(au.latest_patch("3.24", fake_fetch), "3.24.5")

    def test_version_order_is_numeric(self):
        self.assertEqual(max(["3.24.9", "3.24.10"], key=au.version_key), "3.24.10")

    def test_newest_branch_is_numeric_and_skips_edge(self):
        self.assertEqual(au.parse_branches(INDEX), ["3.9", "3.10", "3.24", "3.25"])
        self.assertEqual(au.newest_branch(fake_fetch), "3.25")

    def test_set_var_needs_exactly_one_match(self):
        self.assertIn("ALPINE_VER=3.24.5", au.set_var(ENV, "ALPINE_VER", "3.24.5"))
        with self.assertRaises(SystemExit):
            au.set_var(ENV, "NOPE", "x")

    def test_rpi_sha256_wants_the_newest_patch(self):
        self.assertEqual(au.rpi_sha256("3.24.5", "armhf", fake_fetch), "a" * 64)
        with self.assertRaises(SystemExit):  # 3.24.4 is not the newest patch version any more, the value is not trusted
            au.rpi_sha256("3.24.3", "armhf", fake_fetch)

    def test_set_base_image_adds_a_missing_line_before_the_end(self):
        with tempfile.TemporaryDirectory() as d:
            bp = os.path.join(d, "b.txt")
            with open(bp, "w") as f:
                f.write("# c\ngolang 1 x@sha256:aa\n")
            au.set_base_image(bp, "3.25", "sha256:" + "e" * 64)
            with open(bp) as f:
                self.assertEqual(f.read(), "# c\ngolang 1 x@sha256:aa\nalpine 3.25 docker.io/library/alpine@sha256:" + "e" * 64 + "\n")

    def test_fetch_retries_rate_limit_and_server_errors_but_not_404(self):
        import urllib.error
        import urllib.request

        class Answer:  # what urlopen returns
            headers = {}
            def __enter__(self): return self
            def __exit__(self, *a): return False
            def read(self): return b"ok"

        def serve(*codes):  # urlopen replacement: one HTTP status per call, 200 when the list is used up
            todo = list(codes)
            def urlopen(req, timeout=0):
                if todo:
                    raise urllib.error.HTTPError(req.full_url, todo.pop(0), "x", {}, None)
                return Answer()
            return urlopen

        real, waits = urllib.request.urlopen, []
        try:
            urllib.request.urlopen = serve(429, 503)
            self.assertEqual(au.fetch("http://x", sleep=waits.append)[0], b"ok")
            self.assertEqual(waits, [15, 30])
            urllib.request.urlopen = serve(404)
            with self.assertRaises(urllib.error.HTTPError):
                au.fetch("http://x", sleep=waits.append)
            self.assertEqual(waits, [15, 30])  # no wait for a 404
        finally:
            urllib.request.urlopen = real

    def test_docker_login_only_with_both_values(self):
        self.assertEqual(au.docker_login_headers({}), {})
        self.assertEqual(au.docker_login_headers({"DOCKERHUB_USERNAME": "u"}), {})
        self.assertEqual(au.docker_login_headers({"DOCKERHUB_USERNAME": "u", "DOCKERHUB_TOKEN": "t"}),
                         {"Authorization": "Basic dTp0"})

    def test_container_digest_sends_the_login_to_the_token_endpoint_only(self):
        seen = {}

        def fetcher(url, headers=None, retries=3, method="GET"):
            seen[url] = dict(headers or {})
            return fake_fetch(url, headers, retries, method)
        au.container_digest("3.24.5", fetcher, {"DOCKERHUB_USERNAME": "u", "DOCKERHUB_TOKEN": "t"})
        self.assertEqual(seen[au.TOKEN_URL], {"Authorization": "Basic dTp0"})
        self.assertNotIn("Basic", seen[au.REGISTRY + "3.24.5"].get("Authorization", ""))

    def test_container_digest(self):
        self.assertEqual(au.container_digest("3.24.5", fake_fetch), "sha256:" + "d" * 64)

    def test_bump_writes_every_pin(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "versions.env")
            with open(p, "w") as f:
                f.write(ENV)
            bp = os.path.join(d, "base-images.txt")
            with open(bp, "w") as f:
                f.write(BASE)
            au.bump(p, "3.24.5", fake_fetch, today=datetime.date(2026, 12, 20), base_images=bp)
            with open(p) as f:
                t = f.read()
            with open(bp) as f:
                base = f.read()
        want = hashlib.sha256((au.MIRROR + "/v3.24/releases/armv7/netboot-3.24.5/vmlinuz-lts").encode()).hexdigest()
        self.assertIn("ALPINE_VER=3.24.5\n", t)
        for var in au.RPI_ARCHS.values():
            self.assertIn("%s=%s\n" % (var, "a" * 64), t)
        self.assertIn("NETBOOT_VMLINUZ_SHA256=%s\n" % want, t)
        self.assertIn("ALPINE_IMAGE=ghcr.io/franselbaer/mirror/alpine@sha256:" + "d" * 64 + "\n", t)
        self.assertEqual(base, BASE.replace("alpine 3.24 docker.io/library/alpine@sha256:bb",
                                            "alpine 3.24 docker.io/library/alpine@sha256:" + "d" * 64))
        self.assertIn("# SHA-256 of alpine-rpi-3.24.5-<arch>.tar.gz, fetched from the Alpine mirror on 2026-12-20", t)
        self.assertNotIn("=0\n", t)


if __name__ == "__main__":
    unittest.main()
