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
does need work is the build, the dependencies and the path to Stratum V2 pools. Sources are listed at the end of this section;
several are news sites and aggregator pages, so details marked "reported" are not confirmed against primary sources.

How to read it: in Stratum mode the pool builds the coinbase transaction, the Merkle branch and the block template. The miner
only receives the pieces and hashes the 80-byte block header with SHA-256d. Consensus changes that touch transactions, scripts
or the coinbase therefore do not reach the miner. They matter for software that builds blocks itself (getblocktemplate/solo mode
through libblkmaker, pool software).

| Topic | State (as found) | Effect on BFGMiner | Action |
|---|---|---|---|
| SegWit (BIP 141), Taproot (BIP 340/341/342) | deployed | none in Stratum mode. In getblocktemplate mode libblkmaker would need the SegWit rules of BIP 145 (not checked, the submodule was not initialised in the fork checkout) | none; the web interface does not offer solo mode through bitcoind |
| BIP 54 Consensus Cleanup (timewarp fix, 64-byte transactions, coinbase nLockTime/nSequence rules, timestamp rule at difficulty boundaries) | specification "Complete" (reported: May 2026), active on the Bitcoin Inquisition test network, no activation parameters decided, reported earliest estimates 2027 to 2028 and open opposition by one large pool | none in Stratum mode; the pool must build compatible coinbases (some pools reported to do so already). Solo/getblocktemplate users would need the new coinbase rules | none now; watch the activation decision |
| BIP 110 Reduced Data Temporary Softfork | status "Closed" in the BIP repository (reported: failed to win miner support); some pools list endpoint variants for it | none | none; the pool list warns that endpoint variants change |
| BIP 360 Pay-to-Merkle-Root (post-quantum motivated output type) | Draft | none. It changes output types and wallets, not proof of work (still SHA-256d). Only the payout address a user enters at a pool might later use a new type, which the pool validates | none |
| BIP 310 Stratum protocol extensions, "version-rolling" (AsicBoost); BIP 320 (16 bits of nVersion for general use) | both Draft | the fork sends `mining.suggest_difficulty`, `mining.suggest_target` and `mining.extranonce.subscribe`, but not `mining.configure`, so it never rolls the version. Pools stay compatible because they only offer it when asked | low priority: only AsicBoost-capable hardware gains from it, and the old USB sticks the fork serves (Icarus, Block Erupter, BES, AMU) cannot use it |
| Stratum V2 | reported: Braiins Pool and DMND in production, ckpool reported to have gained V2 support in July 2026 (one source only), seven large pools (together reported about 75 % of hashrate) joined the working group in May 2026; many pools still V1 only | BFGMiner speaks V1 only | keep the plan: SRI translator proxy in front of BFGMiner (see design.md); the proxy is the way for old miners to reach V2 pools, so its priority rises as pools move |
| Proof of work | unchanged, SHA-256d; no BIP found that changes it | none | none |

What needs work regardless of Bitcoin:

- The build: `git://` submodule URLs, `-fcommon`, warnings (already on the list above).
- Dependencies: libusb, hidapi, libevent, jansson, curl, libudev (versions, deprecations). The code already talks `stratum+tls://` through curl.
- Connection problems seen on a real device: the pool `stratum.kano.is:3333` answers from a PC but ends in `Connection timed out after 30003 milliseconds` on the Pi. This is not a protocol change. The Diagnostics page of MineNewPeon v0.1.10 has a pool connection test (name lookup and TCP connect per address) to narrow it down; the result decides whether BFGMiner needs a fix (for example in its connect handling) or the network does.
- Maintenance: upstream `luke-jr/bfgminer` shows no activity in 2025 or 2026 in what could be found (a release tracker lists the last release as January 2018, version 5.5.0). The fork is therefore the only living line, which is the reason for this round.

Recommendation: do not rewrite the miner for Bitcoin protocol news. Do (1) the build and dependency clean-up, (2) the connect
diagnosis, (3) the V2 translator proxy, (4) optionally `mining.configure` with version rolling once suitable hardware is in use,
(5) re-check this table when BIP 54 gets activation parameters or a new Bitcoin Core release changes the Stratum-relevant
behaviour of pools.

Sources: [BIP list](https://github.com/bitcoin/bips) (headers of BIP 54, 110, 141, 145, 310, 320, 360 read directly),
[BIP 310](https://github.com/bitcoin/bips/blob/master/bip-0310.mediawiki),
[BIP 54 on bips.dev](https://bips.dev/54), [Bitcoin Optech: consensus cleanup](https://bitcoinops.org/en/topics/consensus-cleanup-soft-fork/),
[bitcoin-dev: BIP 54 on Bitcoin Inquisition](https://groups.google.com/g/bitcoindev/c/wOVjJoLDWfA),
[CoinDesk: pools with 75 % of hashrate join the Stratum V2 effort](https://www.coindesk.com/markets/2026/05/11/bitcoin-mining-pools-with-75-of-btc-hashrate-join-open-standard-for-block-construction),
[D-Central: Stratum V1 vs V2 support matrix](https://d-central.tech/data/stratum-protocol-matrix/),
[releasealert.dev: luke-jr/bfgminer](https://releasealert.dev/github/luke-jr/bfgminer).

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
