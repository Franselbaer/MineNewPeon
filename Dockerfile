# Test- und Laufzeit-Image: Daemon, BFGMiner 5.5.0 aus dem Quellcode und der Mock-Pool.
FROM golang:1.24-bookworm@sha256:1a6d4452c65dea36aac2e2d606b01b4a029ec90cc1ae53890540ce6173ea77ac AS go
WORKDIR /src
COPY go.mod ./
COPY cmd ./cmd
COPY internal ./internal
COPY tools ./tools
ARG VERSION=dev
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/minenewpeon ./cmd/minenewpeon \
 && CGO_ENABLED=0 go build -trimpath -o /out/mockpool ./tools/mockpool

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e AS bfg
RUN apt-get update && apt-get install -y --no-install-recommends \
    build-essential autoconf automake libtool pkg-config git ca-certificates yasm \
    libcurl4-gnutls-dev libjansson-dev libudev-dev libusb-1.0-0-dev uthash-dev \
    libncurses-dev libevent-dev libmicrohttpd-dev libhidapi-dev libsensors-dev \
 && rm -rf /var/lib/apt/lists/*
ARG BFGMINER_REPO=https://github.com/luke-jr/bfgminer.git
ARG BFGMINER_REPO=https://github.com/luke-jr/bfgminer.git
ARG BFGMINER_TAG=bfgminer-5.5.0
# Die Untermodule nutzen git://-URLs, die GitHub nicht mehr bedient.
RUN git config --global url."https://github.com/".insteadOf git://github.com/ \
 && git clone --depth 1 --branch "${BFGMINER_TAG}" --recurse-submodules --shallow-submodules "${BFGMINER_REPO}" /bfgminer
WORKDIR /bfgminer
# CPU-Mining nur in diesem Test-Image: ohne USB-Gerät ist es der einzige Weg, echte Hashrate zu testen.
# Quellcode von 2018: neuere Compiler brauchen -fcommon und dürfen Warnungen nicht als Fehler werten.
RUN ./autogen.sh \
 && CFLAGS="-O2 -fcommon -Wno-error -Wno-deprecated-declarations" ./configure --prefix=/opt/bfgminer --disable-opencl --without-sensors --enable-cpumining \
 && make -j"$(nproc)" && make install

FROM debian:bookworm-slim@sha256:e67eeead736ff7bbe258ef088bff683635c561b1fcfefad0806c1df4ab49ce0e
RUN apt-get update && apt-get install -y --no-install-recommends \
    libcurl3-gnutls libjansson4 libudev1 libusb-1.0-0 libncursesw6 libevent-2.1-7 libevent-pthreads-2.1-7 libmicrohttpd12 libhidapi-libusb0 ca-certificates curl procps \
 && rm -rf /var/lib/apt/lists/*
COPY --from=bfg /opt/bfgminer /opt/bfgminer
COPY --from=go /out/ /usr/local/bin/
COPY test/e2e.sh /usr/local/bin/e2e.sh
ENV PATH=/opt/bfgminer/bin:$PATH LD_LIBRARY_PATH=/opt/bfgminer/lib
# Fehlende Laufzeitbibliotheken sofort vollständig anzeigen statt eine nach der anderen.
RUN if ldd /opt/bfgminer/bin/bfgminer | grep "not found"; then exit 1; fi
CMD ["timeout", "-k", "5", "280", "/usr/local/bin/e2e.sh"]
