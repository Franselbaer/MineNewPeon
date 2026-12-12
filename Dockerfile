# Test- und Laufzeit-Image: Daemon, BFGMiner 5.5.0 aus dem Quellcode und der Mock-Pool.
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
# Der Test nutzt denselben Fork-Stand wie die Images (Tag muss zu BFGMINER_TAG in den Image-Workflows passen).
ARG BFGMINER_REPO=https://github.com/Franselbaer/bfgminer.git
ARG BFGMINER_TAG=v5.5.3
# Die Untermodule nutzen git://-URLs, die GitHub nicht mehr bedient.
RUN git config --global url."https://github.com/".insteadOf git://github.com/ \
 && git clone --depth 1 --branch "${BFGMINER_TAG}" --recurse-submodules --shallow-submodules "${BFGMINER_REPO}" /bfgminer
WORKDIR /bfgminer
# CPU-Mining nur in diesem Test-Image: ohne USB-Gerät ist es der einzige Weg, echte Hashrate zu testen.
# Quellcode von 2018: neuere Compiler brauchen -fcommon und dürfen Warnungen nicht als Fehler werten.
# Version aus dem Tag, damit "bfgminer --version" die Fork-Version zeigt
RUN export BFG_VERSION="${BFGMINER_TAG#v}" \
 && ./autogen.sh \
 && CFLAGS="-O2 -fcommon -Wno-error -Wno-deprecated-declarations" ./configure --prefix=/opt/bfgminer --disable-opencl --without-sensors --enable-cpumining \
 && make -j"$(nproc)" && make install

FROM ghcr.io/franselbaer/mirror/debian@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && apt-get install -y --no-install-recommends \
    libcurl3-gnutls libjansson4 libudev1 libusb-1.0-0 libncursesw6 libevent-2.1-7 libevent-pthreads-2.1-7 libmicrohttpd12 libhidapi-libusb0 ca-certificates curl procps \
 && rm -rf /var/lib/apt/lists/*
ARG BFGMINER_TAG=v5.5.3
ENV EXPECT_BFG_VERSION=$BFGMINER_TAG
COPY --from=bfg /opt/bfgminer /opt/bfgminer
COPY --from=go /out/ /usr/local/bin/
COPY test/e2e.sh /usr/local/bin/e2e.sh
ENV PATH=/opt/bfgminer/bin:$PATH LD_LIBRARY_PATH=/opt/bfgminer/lib
# Fehlende Laufzeitbibliotheken sofort vollständig anzeigen statt eine nach der anderen.
RUN if ldd /opt/bfgminer/bin/bfgminer | grep "not found"; then exit 1; fi
CMD ["timeout", "-k", "5", "280", "/usr/local/bin/e2e.sh"]
