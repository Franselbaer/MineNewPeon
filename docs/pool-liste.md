# Pool list for small miners

The web interface (page "Pools") shows suggestions from `internal/poollist/pools.json`. One click enters the URL into a free
pool slot; the user name (your own Bitcoin address) and saving are deliberately left to the user.

## Rules

- Every entry has `typ`: `solo` (lottery, block reward only when you find a block yourself) or `shared` (share-based payout,
  e.g. PPLNS/FPPS). The interface shows this as a badge and explains the difference. If an operator offers both, there are two entries.
- Only add pools that demonstrably suit small miners (low minimum difficulty, solo/lottery, or difficulty request).
  Every entry needs at least one source (URL).
- No wallet addresses and no credentials in the list.
- Do not add dubious or discontinued pools.
- Set `geprueft_am` (date last reviewed). After one year the interface shows a note "older than a year".

## Yearly review

On 1 December `pool-review.yml` opens an issue with a checklist. The review is done by hand or handed to a research session.
Changes go through a PR into `dev`. The test `poollist_test.go` checks the format (URLs, sources, required fields).

## State of the first version (2026-12-12)

- Research by a subagent from public sources. Many details come from third-party sites (shops, comparison sites), not from the
  operator. The interface says so. At the yearly review they must be confirmed against the operators' sites.
- Stratum V2 endpoints are deliberately not listed: the keys came from third-party sources.
- Important for slow miners: expected time per share = difficulty x 4.29 billion / hashrate (H/s). At 1 GH/s and difficulty
  10000 that is about one share every 12 hours, at difficulty 512 about every 37 minutes. Pools with a very low minimum
  difficulty are therefore decisive for small miners.
- Excluded, among others: large pools with a start difficulty of 16384 or more, parked sites and pools without a public endpoint.
