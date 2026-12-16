#!/usr/bin/env python3
"""Helpers for the scheduled Alpine update (.github/workflows/alpine-update.yml).

Only the Python standard library is used. Sub-commands:

  current <versions.env>            print ALPINE_VER of the file
  latest-patch <branch>             newest patch version of an Alpine branch, e.g. "3.24" -> "3.24.5"
  newest-branch                     newest Alpine branch on the mirror, e.g. "3.25"
  bump <versions.env> <version> [<base-images.txt>]
                                    write the pins of <version> into the file (archives, netboot files, container);
                                    with the second file also the source line of the mirror copy of the container

The values come from the original sources: the Alpine mirror (latest-releases.yaml, netboot files) and the Docker Hub
registry (digest of the multi-arch container, which the builds then pull from our ghcr copy with the same digest). The build checks every pin again, so a wrong value fails the build
instead of shipping.
"""
import datetime
import base64
import hashlib
import os
import re
import sys
import time
import urllib.error
import urllib.request

MIRROR = "https://dl-cdn.alpinelinux.org/alpine"
REGISTRY = "https://registry-1.docker.io/v2/library/alpine/manifests/"
# The builds pull the container from our own copy (same digest, no Docker Hub rate limit); spiegel.yml makes the copy from ci/base-images.txt
MIRROR_IMAGE = "ghcr.io/franselbaer/mirror/alpine"
SOURCE_IMAGE = "docker.io/library/alpine"
TOKEN_URL = "https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/alpine:pull"

# Mirror directory -> name of the variable in versions.env (the Pi 1 archive is called "armhf")
RPI_ARCHS = {"armhf": "ALPINE_RPI_SHA256_ARMV6", "armv7": "ALPINE_RPI_SHA256_ARMV7", "aarch64": "ALPINE_RPI_SHA256_AARCH64"}
# Netboot files for the QEMU boot test: mirror directory -> prefix of the variables in versions.env
NETBOOT = {"armv7": "NETBOOT", "aarch64": "NETBOOT_AARCH64"}
NETBOOT_FILES = {"vmlinuz-lts": "VMLINUZ", "initramfs-lts": "INITRAMFS", "modloop-lts": "MODLOOP"}


def fetch(url, headers=None, retries=5, method="GET", sleep=time.sleep):
    """Returns (body, response headers). Retries network errors, 5xx and 429 (rate limit) with growing waits (15 s, 30 s, ...)."""
    last = None
    for i in range(retries):
        try:
            req = urllib.request.Request(url, headers=headers or {}, method=method)
            with urllib.request.urlopen(req, timeout=120) as r:
                return r.read(), r.headers
        except urllib.error.HTTPError as e:
            if e.code < 500 and e.code != 429:
                raise
            last = e
        except urllib.error.URLError as e:
            last = e
        if i < retries - 1:
            sleep(15 * (i + 1))
    raise last


def parse_rpi_entries(text):
    """Entries (version, file, sha256) of the flavor alpine-rpi from a latest-releases.yaml."""
    out = []
    for block in re.split(r"(?m)^-\s*$", text):
        f = dict(re.findall(r"(?m)^  (\w+): (\S+)\s*$", block))
        if f.get("flavor") == "alpine-rpi" and "version" in f and "file" in f and "sha256" in f:
            out.append((f["version"], f["file"], f["sha256"]))
    return out


def version_key(v):
    return tuple(int(x) for x in v.split("."))


def latest_patch(branch, fetcher=fetch):
    text = fetcher("%s/v%s/releases/armv7/latest-releases.yaml" % (MIRROR, branch))[0].decode()
    versions = [v for v, _, _ in parse_rpi_entries(text) if v.startswith(branch + ".")]
    if not versions:
        raise SystemExit("no alpine-rpi release found for branch v%s" % branch)
    return max(versions, key=version_key)


def parse_branches(html):
    """Branches (without "v") that are release branches ("v3.24/"), not "edge" or "latest-stable"."""
    return sorted(set(re.findall(r'href="v(\d+\.\d+)/"', html)), key=version_key)


def newest_branch(fetcher=fetch):
    branches = parse_branches(fetcher(MIRROR + "/")[0].decode())
    if not branches:
        raise SystemExit("no release branch found on the mirror")
    return branches[-1]


def rpi_sha256(version, arch, fetcher=fetch):
    branch = ".".join(version.split(".")[:2])
    text = fetcher("%s/v%s/releases/%s/latest-releases.yaml" % (MIRROR, branch, arch))[0].decode()
    want = "alpine-rpi-%s-%s.tar.gz" % (version, arch)
    for v, f, s in parse_rpi_entries(text):
        if f == want:
            return s
    raise SystemExit("%s is not in latest-releases.yaml of %s (is it not the newest patch version?)" % (want, arch))


def netboot_sha256(version, arch, name, fetcher=fetch):
    branch = ".".join(version.split(".")[:2])
    body = fetcher("%s/v%s/releases/%s/netboot-%s/%s" % (MIRROR, branch, arch, version, name))[0]
    return hashlib.sha256(body).hexdigest()


def docker_login_headers(environ=None):
    """Basic authentication for the Docker Hub token request when DOCKERHUB_USERNAME and DOCKERHUB_TOKEN are set.
    With a login the rate limit counts per account and not per runner address. Without it the request is anonymous."""
    env = os.environ if environ is None else environ
    user, token = env.get("DOCKERHUB_USERNAME", ""), env.get("DOCKERHUB_TOKEN", "")
    if not user or not token:
        return {}
    return {"Authorization": "Basic " + base64.b64encode(("%s:%s" % (user, token)).encode()).decode()}


def container_digest(version, fetcher=fetch, environ=None):
    """Digest of the multi-arch manifest list of docker.io/library/alpine:<version>."""
    import json
    token = json.loads(fetcher(TOKEN_URL, headers=docker_login_headers(environ))[0])["token"]
    accept = ", ".join([
        "application/vnd.oci.image.index.v1+json",
        "application/vnd.docker.distribution.manifest.list.v2+json",
    ])
    _, headers = fetcher(REGISTRY + version, headers={"Authorization": "Bearer " + token, "Accept": accept}, method="HEAD")
    d = headers.get("Docker-Content-Digest", "")
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", d):
        raise SystemExit("no digest for alpine:%s" % version)
    return d


def set_var(text, name, value):
    new, n = re.subn(r"(?m)^%s=.*$" % re.escape(name), lambda m: "%s=%s" % (name, value), text)
    if n != 1:
        raise SystemExit("%s is not exactly once in versions.env" % name)
    return new


def read_var(text, name):
    m = re.search(r"(?m)^%s=(\S+)$" % re.escape(name), text)
    if not m:
        raise SystemExit("%s is missing in versions.env" % name)
    return m.group(1)


def set_base_image(path, branch, digest):
    """Writes the line "alpine <branch> <source>@<digest>" into ci/base-images.txt (replaces the alpine line)."""
    with open(path) as f:
        lines = f.read().split("\n")
    line = "alpine %s %s@%s" % (branch, SOURCE_IMAGE, digest)
    idx = [i for i, l in enumerate(lines) if l.startswith("alpine ")]
    if len(idx) > 1:
        raise SystemExit("more than one alpine line in base-images.txt")
    if idx:
        lines[idx[0]] = line
    else:
        end = len(lines) - 1 if lines and lines[-1] == "" else len(lines)
        lines.insert(end, line)
    with open(path, "w") as f:
        f.write("\n".join(lines))


def bump(path, version, fetcher=fetch, today=None, base_images=None, environ=None):
    with open(path) as f:
        text = f.read()
    for arch, var in RPI_ARCHS.items():
        text = set_var(text, var, rpi_sha256(version, arch, fetcher))
    for arch, prefix in NETBOOT.items():
        for name, key in NETBOOT_FILES.items():
            text = set_var(text, "%s_%s_SHA256" % (prefix, key), netboot_sha256(version, arch, name, fetcher))
    digest = container_digest(version, fetcher, environ)
    text = set_var(text, "ALPINE_IMAGE", "%s@%s" % (MIRROR_IMAGE, digest))
    if base_images:
        set_base_image(base_images, ".".join(version.split(".")[:2]), digest)
    text = set_var(text, "ALPINE_VER", version)
    day = (today or datetime.date.today()).isoformat()
    text = re.sub(r"(?m)^# SHA-256 of alpine-rpi-.*$",
                  "# SHA-256 of alpine-rpi-%s-<arch>.tar.gz, fetched from the Alpine mirror on %s (latest-releases.yaml)." % (version, day), text)
    with open(path, "w") as f:
        f.write(text)


def main(argv):
    if len(argv) >= 3 and argv[1] == "current":
        with open(argv[2]) as f:
            print(read_var(f.read(), "ALPINE_VER"))
    elif len(argv) == 3 and argv[1] == "latest-patch":
        print(latest_patch(argv[2]))
    elif len(argv) == 2 and argv[1] == "newest-branch":
        print(newest_branch())
    elif len(argv) in (4, 5) and argv[1] == "bump":
        bump(argv[2], argv[3], base_images=argv[4] if len(argv) == 5 else None)
    else:
        sys.exit(__doc__)


if __name__ == "__main__":
    main(sys.argv)
