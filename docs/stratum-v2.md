# Stratum V2 pools

BFGMiner only speaks Stratum V1. MineNewPeon serves pools with Stratum V2 through the translator proxy of the Stratum reference
implementation ([stratum-mining/sv2-apps](https://github.com/stratum-mining/sv2-apps), `translator_sv2`, MIT or Apache-2.0).
The proxy ships with the image. The daemon starts it only while a Stratum V2 pool is active.

```mermaid
flowchart LR
    M["BFGMiner"] -- "Stratum V1<br>127.0.0.1:34255" --> P["Translator proxy"]
    P -- "Stratum V2<br>(encrypted)" --> Pool["Pool"]
```

## Use a V2 pool

On the page **Pools** enter the address of the pool in this form:

```
stratum2+tcp://host:port/KEY
```

- `KEY` is the public key of the pool authority. The pool publishes it (a Base58 string of about 50 characters). Without the key
  the proxy cannot check that it talks to the right pool, so the page refuses the address.
- `port` is optional; the default is 3336.
- **User** is the pool login (often your Bitcoin address, with `.worker` if the pool wants it). The **password** is not used by
  Stratum V2 and is ignored.
- A V2 pool can sit anywhere in the list. The list order is still the priority. All V2 pools together appear to the miner as one
  local pool, at the place of the first V2 pool. The proxy fails over between the V2 pools in the order of the list and goes
  back to a higher one when it answers again. Example: list `V1-A, V2-B, V1-C, V2-D` gives the miner `V1-A, proxy, V1-C`, and the
  proxy tries `V2-B` first and `V2-D` second.
- The page **Pools** has a status line above the list while a V2 pool is active: proxy running (with run time, the pools in
  priority order and the settings), proxy not running, or proxy missing in this system.
- The status page shows the V2 pools as one entry, "Stratum V2 pools, through the local proxy". The share counters there are the
  ones the miner sees. The page **Diagnostics** has a section "Stratum V2 proxy output" and the connection test of every pool.

## What to know

- **BFGMiner 5.5.7 or newer.** The pool entry for the proxy is `stratum+tcp://127.0.0.1:34255#transparency=0`. BFGMiner
  normally asks every pool for the transaction list of the job (`mining.get_transactions`); the proxy does not know that
  method and closes the connection, so BFGMiner reconnected again and again and the status page stayed empty. The option
  switches the request off for the proxy only.
- **BFGMiner 5.5.6** was the first version that the proxy accepts at all. Older versions send `mining.authorize` with the text id `"auth"`. The translator proxy only accepts
  numeric request ids, treats that request as a notification and closes the connection, so the local pool stays "Dead".

- **Clock.** The encrypted connection checks a certificate of the pool with a validity period, so the clock must be right within
  a few seconds. The device synchronises with NTP at the start. If a V2 pool never connects, look at the proxy output for
  `InvalidCertificate`.
- **Start order.** The proxy opens its local port only after it has set up the encrypted connection to the pool (a second or
  more on a small device). The daemon starts the proxy first and starts the miner when the port accepts connections, after
  15 seconds at the latest (message `proxy: not listening ... starting the miner anyway`). Without that wait the miner
  found the port closed, dropped to the next pool and came back to the proxy only after its retry pause and stability
  period.
- **Memory.** The proxy is a static program of about 8 MB. It is part of the overlay, which lives in RAM, and it needs some RAM
  while it runs. On a Pi 1 about 110 MB are free; see the Diagnostics page after the first start with a V2 pool.
- **Local only.** The proxy listens on `127.0.0.1`, because Stratum V1 is not encrypted. The monitoring server and the telemetry of
  the proxy are not built in.
- **Without the proxy** (a system without the file `/opt/minenewpeon/sv2/translator_sv2`) V2 pools are left out and the status page
  says so.
- The pool test on the page Diagnostics only checks the network connection (name, TCP), not the protocol.

## Settings and monitoring

The daemon sets the proxy values itself; they are not changeable in the web interface, because wrong values only make the shares
worse (the proxy adjusts the difficulty by itself):

| Value | Setting |
| --- | --- |
| Miner connects to | `127.0.0.1:34255` |
| Starting difficulty | from the expected hashrate of the device (1 GH/s when unknown) |
| Share rate aimed at | 6 shares per minute, difficulty adjustment (vardiff) on |
| Channels | all miners in one channel to the pool, 4 bytes extranonce2 |
| Job refresh | after 60 s without a new job |

Read them with `GET /api/proxy` (web interface, password) or `GET /api/v1/proxy` (monitoring interface, token). The answer lists
whether the proxy is configured, available and running, its run time, the pools (host, port, priority) and the settings. Keys and
user names of the pools are not in it. `/api/v1/status` carries the same block as `proxy` while a V2 pool is active. `/metrics` has
`minenewpeon_sv2_proxy_up`, `_uptime_seconds`, `_upstreams`, `_shares_per_minute` and `_min_miner_hashrate_hashes_per_second`.
Which pool the proxy is connected to right now cannot be read (its own monitoring is not built in); the proxy output on the
Diagnostics page shows the connection messages.

## Build and licences

The image workflow builds `translator_sv2` from source for `armv6` (Pi 1), `armv7` and `aarch64` (musl, static, with
`cargo-zigbuild`, Rust 1.88, `cargo --locked`, without the `monitoring` feature). The source is pinned by tag and commit in
`.github/workflows/image-alpine.yml` (`SV2_TAG`, `SV2_COMMIT`); the job fails if the tag no longer points at that commit. It checks
that the ARMv6 binary really is ARMv6 (an ARMv7 instruction would crash a Pi 1) and starts the binary once under QEMU.

The directory `/opt/minenewpeon/sv2/` on the device holds the program, `LICENSE-MIT`, `LICENSE-APACHE` and
`THIRD-PARTY-LICENSES.txt` (name, version and licence of every crate in the build).

To move to a newer proxy, change the four `SV2_*` lines (and the build tool versions if needed) in a pull request; the image
build is the test. Read the release notes of sv2-apps first: configuration keys have changed between versions, and the file written
by `internal/sv2` must still be accepted.

## Not done yet

- Only one pool was tried on hardware: a Pi 1 with nine sticks ran through the proxy against `public-pool.io` (V2) from
  2026-12-16 (4887 shares accepted and none rejected in the first 7.5 hours). The pipeline itself cannot reach a V2 pool;
  its tests cover the address check, the plan and the proxy file. In the first night the proxy exited with status 1 three
  times and was started again by the daemon; the cause was not visible then, because the output of the proxy was only kept
  for the last 60 lines. Since v0.1.27 the proxy has a log file with a marker at every exit ([logs.md](logs.md)).
- The pool list of the Pools page ("suggestions") has no V2 entries, because the keys were not verified at the operators.
- Job declaration and solo mining through the proxy are not offered.
