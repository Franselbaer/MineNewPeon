# Dusting off BFGMiner (a round of its own)

The fork `Franselbaer/bfgminer` starts at upstream 5.5.0 (2018). That state is old. It is brought up to date in a round of its
own, separate from building MineNewPeon. The fork's first version was `v5.5.1`, then SemVer. From 5.5.5 on, documents, code
comments and commit messages in the fork are written in English.

## Collected list

- Build with current compilers: today only with `-fcommon -Wno-error -Wno-deprecated-declarations`. Fix the warnings and
  `-fcommon` properly so the flags can go.
- Submodules are fetched over `git://` URLs (GitHub no longer serves them): switch to `https://` (`.gitmodules`), not only
  with a build workaround.
- Check dependencies: libusb, hidapi, libevent, libmicrohttpd, jansson, curl (versions, deprecations).
- Difficulty and number ranges: check and test the handling of very large difficulties and best-share values (mock pool with
  small and large `mining.set_difficulty` values).
- Request pool difficulty (suggestion/`--request-diff`): check the option and its behaviour, offer it per pool in the web interface.
- Time and queue parameters (scan-time, queue, expiry, driver timing, e.g. Icarus): tune for today's difficulty and small
  hashrates, test with a real device.
- Stratum: V1 stays, V2 through the translator proxy. Watch protocol changes of Bitcoin (including post-quantum).
- Keep drivers for older devices; do not build dead ones (e.g. OpenCL/GPU) but leave them in the source.
- Tests: the functional test with a mock pool runs in MineNewPeon; add tests of its own for the fork.
- The fork's pipeline outputs `bfgminer --help` and the driver list as an artefact, to document the options.

## Does BFGMiner have to catch up with Bitcoin? (research, 2026-12-12)

Short answer: for hashing through a Stratum V1 pool, no Bitcoin change since 2018 forces a code change in BFGMiner. What
does need work is the build, the dependencies and Stratum V2. The first pass of this research was checked against primary
sources (BIP repository, Bitcoin Core, stratumprotocol.org, ckpool, GitHub); items that stay secondary are marked.

How to read it: in Stratum mode the pool builds the coinbase transaction, the Merkle branch and the block template. The miner
only receives the pieces and hashes the 80-byte block header with SHA-256d. Consensus changes that touch transactions, scripts
or the coinbase therefore do not reach the miner. They matter for software that builds blocks itself (getblocktemplate/solo mode
through libblkmaker, pool software). The block header and the proof of work (SHA-256d) are unchanged by every BIP found.

| Topic | State (verified) | Effect on BFGMiner | Action |
|---|---|---|---|
| SegWit (BIP 141), Taproot (BIP 340/341/342) | deployed | none in Stratum mode. In getblocktemplate mode libblkmaker already supports the `segwit` rule (BIP 145); the library is archived, its last commit on master is from 2018-02 | none; the web interface does not offer solo mode through bitcoind |
| BIP 54 Consensus Cleanup | `Status: Complete` since 2026-05-22 (BIP v1.0.0). Bitcoin Core PR #35793 (open since 2026-07-24) implements it for regtest only; Core master has no mainnet deployment parameters, activation "to be considered separately". Claims about activation dates and opposition by one pool could not be confirmed and are treated as rumour | none in Stratum mode. For pools and solo miners: coinbase `nLockTime` = height - 1, coinbase `nSequence` not 0xffffffff, timestamp of the first block of a retarget period at least the previous block's timestamp minus 7200 s (and the last block of a period at least the timestamp of the period's first block), 64-byte transactions invalid, legacy sigop limit. Core 29 and newer already build compatible templates | none now; watch the activation decision |
| BIP 110 Reduced Data Temporary Softfork | `Status: Closed` since 2026-08-09 ("chain split with stalled mining"). Deployment was bit 4, 55 % threshold, mandatory signalling at height 965664. Secondary sources report only about 51 of 2016 blocks signalled | none | none |
| BIP 360 Pay-to-Merkle-Root (post-quantum motivated output type) | Draft | none. It changes output types and wallets, not proof of work. Only the payout address entered at a pool might later use a new type, which the pool validates | none |
| BIP 310 Stratum protocol extensions, "version-rolling" (AsicBoost); BIP 320 (16 bits of nVersion for general use) | both still Draft | the fork sends `mining.suggest_difficulty`, `mining.suggest_target` and `mining.extranonce.subscribe`, but not `mining.configure`, so it never rolls the version. `mining.configure` is opt-in; no pool was found that rejects a client which never sends it (absence of evidence only) | low priority: only AsicBoost-capable hardware gains from it, and the old USB sticks the fork serves (Icarus, Block Erupter, BES, AMU) cannot use it |
| Stratum V2 | production per stratumprotocol.org: Braiins Pool, DMND (with miner-selected templates), CKPool (solo), several solo pools (for example Public Pool, Blitzpool) and MARA Foundation; Foundry and Luxor work in progress. ckpool announced an experimental V2 solo endpoint on 2026-07-20 and its repository contains V2 code for ckpool and ckproxy. Seven pools (AntPool, Block Inc., DMND, F2Pool, Foundry, MARA Foundation, SpiderPool) joined the working group on 2026-05-07 (primary: stratumprotocol.org); the figure "about 75 % of hashrate" is CoinDesk's own estimate from pool shares, not a statement of the working group. Joining is not deployment, and no pool has announced the end of V1 | BFGMiner speaks V1 only | see "Teaching BFGMiner Stratum V2" below |
| Proof of work | unchanged, SHA-256d | none | none |

What needs work regardless of Bitcoin:

- The build: `git://` submodule URLs, `-fcommon`, warnings (already on the list above).
- Dependencies: libusb, hidapi, libevent, jansson, curl, libudev (versions, deprecations). The code already talks `stratum+tls://` through curl.
- Connection problems seen on a real device: the pool `stratum.kano.is:3333` answers from a PC but ends in `Connection timed out after 30003 milliseconds` on the Pi. This is not a protocol change. The Diagnostics page of MineNewPeon v0.1.10 has a pool connection test (name lookup and TCP connect per address) to narrow it down.
- Maintenance: upstream `luke-jr/bfgminer` has its last commit on the default branch from 2021-10-26 and a last push to any branch on 2023-06-18; nothing in 2025 or 2026 (issues opened in 2026 by an automated agent are spam, not maintainer activity). The GitLab mirror is older (2015). The fork is therefore the only living line, which is the reason for this round.

### Teaching BFGMiner Stratum V2

Question from the maintainer: can BFGMiner speak V2 directly instead of through a translator proxy? Technically yes, but it is
a project of its own, not a patch. What a native client needs:

- A Noise handshake (Noise_NX over secp256k1 with ElligatorSwift key exchange, ChaCha20-Poly1305, SHA-256) with a check of
  the pool's authority signature, then encrypted framing of every message. This is the heavy part: it needs a library with the
  ElligatorSwift module (libsecp256k1) or an own implementation, plus an AEAD implementation.
- The mining sub-protocol with binary messages: `SetupConnection`, `OpenStandardMiningChannel`, `NewMiningJob`,
  `SetNewPrevHash`, `SubmitSharesStandard`, `SetTarget`. For devices that only hash a header, standard channels are simpler
  than V1: the pool sends the Merkle root, there is no coinbase or extranonce handling in the miner.
- Mapping to BFGMiner's pool and work structures, a new pool scheme (for example `stratum2+tcp://`), and reconnect, failover
  and error handling like the V1 code has. Job Declaration (miners choosing their own templates) is a further step and not needed to mine.
- Tests against a mock V2 pool (the mock pool in `tools/mockpool` is V1 only) and against the Stratum Reference Implementation pool.

Options, in order of effort:

1. **Translator proxy** (Stratum Reference Implementation, Rust): no change to BFGMiner, works for any V1 miner, needs a
   build for ARMv6 and some RAM on a Pi 1. Fastest path; already planned in design.md.
2. **Port the V2 client from ckpool/ckproxy** (C, by Con Kolivas, now with V2 and a Noise implementation, last commit seen
   2026-12-09): the language matches BFGMiner. Licence compatibility (both GPL family) and code quality must be checked first
   before it is treated as a base; this has not been done.
3. **Own implementation in BFGMiner** from the specification: most work, full control.

Recommendation: do option 1 first so users can reach V2 pools soon, then evaluate option 2 in a time-boxed spike (can the
handshake and one standard channel be ported and tested against the SRI test pool?). Decide on a native client after the spike.

### Recommendation overall

Do not rewrite the miner for Bitcoin protocol news. Do (1) the build and dependency clean-up, (2) the connect diagnosis, (3) the
V2 translator proxy, (4) the time-boxed spike on a native V2 client, (5) optionally `mining.configure` with version rolling once
suitable hardware is in use, (6) re-check this table when BIP 54 gets activation parameters.

Sources: [BIP repository](https://github.com/bitcoin/bips) (BIP 54, 110, 141, 145, 310, 320, 360 read directly),
[BIP 310](https://github.com/bitcoin/bips/blob/master/bip-0310.mediawiki),
[Bitcoin Core PR 35793](https://github.com/bitcoin/bitcoin/pull/35793),
[Stratum V2 deployment status](https://stratumprotocol.org/),
[working group news, 2026-05-07](https://stratumprotocol.org/blog/new-members/),
[CoinDesk, 2026-05-11](https://www.coindesk.com/markets/2026/05/11/bitcoin-mining-pools-with-75-of-btc-hashrate-join-open-standard-for-block-construction),
[ckpool](https://github.com/ckolivas/ckpool), [libblkmaker](https://github.com/bitcoin/libblkmaker),
[luke-jr/bfgminer](https://github.com/luke-jr/bfgminer).

## Which miner hardware BFGMiner does not know (research, 2026-12-14)

Checked in the source of the fork (driver list, `README.ASIC`, `configure.ac`) and in the sources of the actively
maintained `cgminer` fork of Kano (`kanoi/cgminer`, last commit 2026-07-02, GPL-3.0; the GekkoScience driver is in
`driver-gekko.c`, 7.6k lines).

| Device | Chip | BFGMiner (fork, from 5.5.5) | Note |
|---|---|---|---|
| Block Erupter (AMU, BES), Antminer U1 to U3, Cairnsmore, other Icarus devices | various | yes (`icarus`, `antminer`, `erupter`) | what the devices in use run on |
| GekkoScience Compac | BM1384 | yes, through the `antminer` driver (`--set compac:clock=...`) | in `README.ASIC` |
| GekkoScience 2Pac | BM1384 | probably (same chip), untested | |
| GekkoScience NewPac | BM1387 | **no** | no BM1387 code in the tree |
| GekkoScience Compac F | BM1397 | **no** | the most common USB stick today |
| GekkoScience Terminus R606/R909 | BM1387/BM1397 class | **no** | hubs with many chips |
| Boards with the newer chips BM1362 and BM1370 | BM1362, BM1370 | **no** | the Gekko driver of Kano already handles them |
| Avalon Nano (2018, A3233 dongle) | A3233 | probably through the Icarus protocol | |
| Avalon Nano 3 and 3S (2024) | A3197S class | not applicable | stand-alone devices with their own firmware, web interface and pool settings; no host miner is needed |
| Bitaxe, NerdQAxe, NerdMiner (ESP32 boards) | BM1366/1368/1370 and software | not applicable | speak Stratum themselves, no USB miner protocol |
| Antminer S9 and newer, Whatsminer | | not applicable | stand-alone devices |

So the gap is the **GekkoScience family from the NewPac on** (NewPac, Compac F, Terminus). They are the sensible USB sticks
for a Raspberry Pi host today.

### Ways to close the gap

Decision of 2026-12-15: MineNewPeon stays with BFGMiner for now, and the Stratum V2 translator proxy comes first. The options
below are kept for later.

1. **Offer Kano's `cgminer` as a second miner in MineNewPeon.** The supervisor and the cgminer-style API on port 4028 already
   exist, and `cgminer` speaks the same API. Since v0.1.21 the miner comes only with the system image (the page for installing
   miner versions is gone), so a second miner would ship in the image as well. It
   supports the Gekko sticks and, according to the fork's README, Icarus devices on the same machine. Needed: build it for
   Alpine (musl) on armv6, armv7 and aarch64 as packages in the same release format as the BFGMiner ones, a device-scan
   configuration for it, and a note in the interface about which miner suits which stick. Cost: a build workflow and tests,
   no driver work. It keeps one miner running at a time, as today.
2. **Port the Gekko driver to BFGMiner.** The driver is tied to cgminer's USB layer (`usb_write`, `usb_transfer_data`,
   direct CP210x GPIO control for reset and power) and to its work and thread model. BFGMiner has a different low-level layer
   (`lowl-usb`, `lowl-vcom`) and device API, so this is a real port of several thousand lines, with hardware tests that need
   the sticks. License is compatible (GPL-3.0). Worth it only if running BFGMiner and these sticks together is a goal.
3. **Do nothing for the sticks** and document that they need `cgminer`.

Recommendation: (1) after the Alpine step, as a separate feature. (2) only if (1) shows a concrete need. A different idea
outside this document: MineNewPeon could also *monitor* stand-alone miners on the network (Bitaxe, Nano 3S) through their HTTP
APIs, next to its own USB devices; that belongs to the monitoring round.

Open: which of these devices are in use. Only the USB miners of the testing rig (AMU, BES) are known to work today.

### Version rolling (AsicBoost, BIP 310) belongs to the new sticks

The newer chips (BM1387, BM1397 and later) reach their rated efficiency only with **version rolling**: the pool allows the
miner to change bits of the block version, and the chip uses several midstates per job. It is a Stratum V1 extension
(`mining.configure`, BIP 310), not Stratum V2. BFGMiner does not send `mining.configure` (checked in the fork) and has no
handling for the version bits, so even a ported driver for these chips would run without it.

How it works in the `cgminer` of Kano (`util.c`, `cgminer.c`, `driver-gekko.c`), as a reference:

1. After the connection the miner sends `mining.configure` with `version-rolling` and the mask `ffffffff`.
2. The pool answers with `version-rolling: true` and the mask it allows (`version-rolling.mask`). The miner stores it per pool.
3. A driver that supports it asks for the mask. The work gets the rolled version bits per midstate (`vmask`).
4. When a nonce is found, the share is submitted with the version bits as the additional last parameter of `mining.submit`.
5. `--gekko-noboost` switches it off for the Gekko sticks; without a mask from the pool the device mines with one midstate.

For BFGMiner this is a closed piece of work that has to come together with the driver of such a chip:
`mining.configure` and the mask per pool in the Stratum code, the version bits in the work structure and in the share
submission, and multi-midstate jobs in the driver. Devices of the Icarus family (AMU, BES) gain nothing from it.

Consequence for the options above: with option 1 (`cgminer` as a second miner) version rolling comes along for free; with
option 2 (porting the driver) it is part of the port and must not be left out, otherwise the sticks run at a fraction of their
efficiency. Whichever way is chosen, new sticks are only supported properly once version rolling works.

## Solo mining with an own node: addresses and `libblkmaker` (checked 2026-12-14)

In pool mode (Stratum V1) the pool builds coinbase and Merkle tree, so changes to transaction formats or signature schemes
do not reach the miner: BFGMiner contains no signature code (no secp256k1, no EC calls). Only **solo mining against an own
node** (`getblocktemplate`) builds the block in the miner, through the bundled library `libblkmaker`:

- The payout address becomes the output script of the coinbase through `blkmk_address_to_script` (`libblkmaker`, `base58.c`)
  and `libbase58`. This handles **Base58 addresses only** (`1...` and `3...`, the tests use exactly those). `bech32` and
  `bech32m` addresses (`bc1q...`, `bc1p...`, Taproot) are not handled; there is no `bech32` code in the library at all.
- `libblkmaker` knows the `segwit` rule and computes the witness commitment, so blocks with witness data are built correctly.
- The library is archived; the last commit is from 2018-02-19. It will not get new address or output types.

What this means: a new address or output type (Bech32m already today, a post-quantum output type once there is consensus
and an activation; at the time of writing there is none) cannot be used as a solo payout address. Pool mining is not
affected, because there the pool parses the user name. If solo mining against an own node is to be supported properly:
add `bech32`/`bech32m` decoding next to `blkmk_address_to_script` (small, self-contained) and take `libblkmaker` into the fork
as a maintained copy instead of a submodule. No action before there is a use for it.

## Stale and discarded work on fast pool changes

Observation (maintainer, 2026-12-12, about 8 GH/s, good experience with public-pool.io): on shared pools new work can arrive
so fast that slow devices do not finish scanning their nonce range, especially at high difficulty. Result: many discarded
and stale shares.

- Show the figures from the API (`summary`: Discarded, Stale, Getworks) in the interface and warn at a high rate (e.g. above 5 %).
- Check and offer the tuning options: scan time per device, expiry (`--expiry`), queue (`--queue`), driver timing.
- Test: mock pool with frequent `mining.notify` (clean_jobs) and high difficulty against the CPU miner, measure the stale rate.

## Branches in the fork worth a look

The fork contains many upstream branches. Interesting for this round: `cksuggest` (probably a difficulty suggestion to the pool),
`retrodiff`, `opt_sha256d`, `segwit`, `zeusminer-support`. Before taking one over, check what it changes and whether it builds.

## Bundled third-party code (checked 2026-12-14)

BFGMiner carries code from other projects, pinned at the state of 2017/2018. Nobody has looked at newer versions since the fork
began. Build trouble showed the effect once: `git.ozlabs.org` (home of ccan) stopped answering from the CI runners on 2026-12-14,
and the builds hung until a limit was added. The pipelines now take ccan from the GitHub mirror `rustyrussell/ccan` (same pinned
commit); the hash makes sure the content is the same.

| Component | How it is included | Pinned state | Upstream now |
|---|---|---|---|
| ccan (C utility modules) | submodule `ccan-upstream`, from `git.ozlabs.org` | `118708ed`, 2017-12-22 | active; about 375 commits since, last 2026-09-14. BFGMiner uses only five modules (`build_assert`, `cast`, `compiler`, `opt`, `typesafe_cb`, see `ccan.bfg/Makefile.am`); 26 commits touch them (24 files, about 900 lines changed, mostly tests) |
| libblkmaker (block templates, solo mining) | submodule, `bitcoin/libblkmaker` | `c7a1c127`, 2017-12-23 | archived (read-only) since 2024; 9 commits ahead (up to 2018-02); no bech32 |
| libbase58 | submodule, `luke-jr/libbase58` | `16c25276`, 2015-06-05 | 22 commits ahead, last push 2023-05 |
| knc-asic (KnC driver support) | submodule, `KnCMiner/knc-asic` | `e75c9ba3`, 2014-12-03 | 13 commits ahead, last push 2020-10; company defunct, hardware obsolete |
| gnulib snapshot (`lib/`: `memchr`, `memmem`, `strtok_r`, `sigaction`, `signal.h`, `stddef.h`, `stdint.h`, `string.h`) | copied into the tree, built as `libgnu.a` | state of 2011 (files touched in 2021) | gnulib is active; the replacements are only needed on systems without these functions |
| SHA-256 code (`sha2.c` after Olivier Gay, 2005/2007, and the `sha256_*.c` variants from cgminer, 2013) | copied into the tree | 2013 | stable algorithm; only speed matters (see `opt_sha256d` branch) |

libbase58 is built from the bundled copy only if no system library is found (`auto`); libblkmaker is not used from the system
(`no`). Both are therefore frozen at the state above on the Pi images.

What to do (no decision yet):

1. **ccan:** only `opt` matters in practice. It parses the command-line options of BFGMiner. Later fixes include a bad memory
   access on an empty usage message (2023), integer helpers that now require non-NULL arguments and a bare `-` treated as an
   operand (2026), and removal of `sprintf` (2025). One change breaks the interface: the "show" callbacks of `opt` take an
   explicit length since 2023, so BFGMiner's own callbacks would have to be adapted. Update the pin only if it builds with a
   current compiler and the functional test stays green. The `-Wno-error -fcommon` flags hide warnings that newer ccan has
   already removed.
2. **libblkmaker:** the 9 later commits are small; take them over if they fix something in templates or `segwit`. Because the
   upstream is archived, the real work belongs to the solo-mining item (addresses, bech32) in the section above. If we need to
   change it, the fork takes over the code as its own copy (a fork of the submodule under `Franselbaer`).
3. **libbase58:** check the 22 commits (build system, speed, checks). Low risk.
4. **knc-asic:** leave it, or remove the KnC driver from the Pi build if it makes build or size trouble. No hardware.
5. **gnulib snapshot:** check which functions the musl and glibc systems of the Pi images already have. Probably most of the
   `lib/` directory can be dropped from the build, which makes it smaller and removes code from 2011.
6. **SHA-256 variants:** the vector variants are for x86 and PowerPC, so the Pi most likely builds only the generic one (not
   checked). Probably nothing to do for the Pi.
7. **Mirror policy:** the pipelines should never depend on a small private server (as with `git.ozlabs.org`). If a source is
   not on GitHub, mirror it or use the GitHub mirror and pin the commit by hash. A copy of ccan in our own organisation is not
   needed now; it becomes necessary if the GitHub mirror disappears.

## Approach

One `feature/*` or `bug/*` branch in the fork per item, PR into `dev`, functional test green, then a release tag.
A USB device on the Pi would be needed for the driver timings (open, ask the maintainer).
