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
