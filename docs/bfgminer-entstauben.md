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

## Approach

One `feature/*` or `bug/*` branch in the fork per item, PR into `dev`, functional test green, then a release tag.
A USB device on the Pi would be needed for the driver timings (open, ask the maintainer).
