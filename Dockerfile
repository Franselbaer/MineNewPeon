# Test and runtime image: daemon, BFGMiner 5.5.x from source and the mock pool.
FROM ghcr.io/franselbaer/mirror/golang@sha256:1a6d4452c65dea36aac2e2d606b01b4a029ec90cc1ae53890540ce6173ea77ac AS go
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
COPY tools ./tools
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/minenewpeon ./cmd/minenewpeon \
 && CGO_ENABLED=0 go build -trimpath -o /out/mockpool ./tools/mockpool

FROM ghcr.io/franselbaer/mirror/debian@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e AS bfg
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential autoconf automake libtool pkg-config git ca-certificates yasm \
    libcurl4-gnutls-dev libjansson-dev libudev-dev libusb-1.0-0-dev uthash-dev \
    libncurses-dev libevent-dev libmicrohttpd-dev libhidapi-dev libsensors-dev \
 && rm -rf /var/lib/apt/lists/*
# The test uses the same fork state as the images (the tag must match BFGMINER_TAG in the image workflows).
ARG BFGMINER_REPO=https://github.com/Franselbaer/bfgminer.git
ARG BFGMINER_TAG=v5.5.6
# The submodules use git:// URLs, which GitHub no longer serves.
# git.ozlabs.org (ccan) does not answer from the runners any more: take the GitHub mirror (the commit is pinned by its hash).
RUN git config --global url."https://github.com/".insteadOf git://github.com/ \
 && git config --global url."https://github.com/rustyrussell/ccan.git".insteadOf git://git.ozlabs.org/~ccan/ccan \
 && timeout 600 git clone --depth 1 --branch "${BFGMINER_TAG}" --recurse-submodules --shallow-submodules "${BFGMINER_REPO}" /bfgminer
WORKDIR /bfgminer
# CPU mining only in this test image: without a USB device it is the only way to test a real hashrate.
# Source code from 2018: newer compilers need -fcommon and must not treat warnings as errors.
# Version from the tag, so that "bfgminer --version" shows the fork version
RUN export BFG_VERSION="${BFGMINER_TAG#v}" \
 && ./autogen.sh \
 && CFLAGS="-O2 -fcommon -Wno-error -Wno-deprecated-declarations" ./configure --prefix=/opt/bfgminer --disable-opencl --without-sensors --enable-cpumining \
 && make -j"$(nproc)" && make install

FROM ghcr.io/franselbaer/mirror/debian@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && apt-get install -y --no-install-recommends \
    libcurl3-gnutls libjansson4 libudev1 libusb-1.0-0 libncursesw6 libevent-2.1-7 libevent-pthreads-2.1-7 libmicrohttpd12 libhidapi-libusb0 ca-certificates curl procps \
 && rm -rf /var/lib/apt/lists/*
ARG BFGMINER_TAG=v5.5.6
ENV EXPECT_BFG_VERSION=$BFGMINER_TAG
COPY --from=bfg /opt/bfgminer /opt/bfgminer
COPY --from=go /out/ /usr/local/bin/
COPY test/e2e.sh /usr/local/bin/e2e.sh
ENV PATH=/opt/bfgminer/bin:$PATH LD_LIBRARY_PATH=/opt/bfgminer/lib
# Show missing runtime libraries completely at once instead of one after the other.
RUN if ldd /opt/bfgminer/bin/bfgminer | grep "not found"; then exit 1; fi
CMD ["timeout", "-k", "5", "280", "/usr/local/bin/e2e.sh"]
