# Monitoring API (v1)

Read-only JSON interface for scripts and monitoring tools. It is off until you switch it on on the page **Api** of the web interface. The REST interface (`/api/v1`) and `/metrics` are switched on and off separately; they share the tokens.

## Access

- **HTTPS only.** While HTTPS is on, the interface does not exist on plain HTTP (404). Monitoring tools that cannot check the
  self-signed certificate can skip the check (`curl -k`, Prometheus `insecure_skip_verify: true`, Home Assistant `verify_ssl: false`),
  but then someone on the network could read the token. Better: download the certificate on the page Api and trust that file
  (`curl --cacert minenewpeon.pem`). The certificate changes when the name or IP address of the device changes.
- **Token required.** Header `Authorization: Bearer <token>`. Without a valid token the answer is `401` and holds no information.
  The browser password is not accepted here. While the default password is active the interface does not exist.
- **Tokens** are created on the page Api: 256 random bits, prefix `mnp_`. The token is shown once. Only its SHA-256 is stored,
  so a lost token cannot be shown again: revoke it and create a new one. At most 10 tokens. Each token has a right (`scope`).
  Today only `read` exists; `write` is prepared for endpoints that change something and will get separate tokens.
- The token never goes into the URL (it would end up in logs).

## Endpoints

All `GET` (and `HEAD`), version in the path. Field names will not change inside `v1`; new fields can be added.

| Path | Content |
|------|---------|
| `/api/v1` | version and list of endpoints |
| `/api/v1/status` | summary: miner state, hashrate (MH/s), shares, hardware errors, device count, system values, alerts |
| `/api/v1/devices` | one entry per mining device (temperature, MH/s, shares, errors, last share) |
| `/api/v1/pools` | pools as the miner reports them (status, shares, last share) |
| `/api/v1/system` | CPU temperature, load, uptime and memory (`mem_total_bytes`, `mem_available_bytes`, `mem_used_percent`) of the device |
| `/api/v1/proxy` | the Stratum V2 translator proxy: `configured`, `available`, `running`, `uptime_secs`, `upstreams` (host, port, priority; no keys or user names), `settings` (what the daemon set for the proxy), `note`. `/api/v1/status` has the same block as `proxy` while a Stratum V2 pool is active |
| `/api/v1/diag` | the whole diagnostics page in one answer: all sections as `{title, text}` (kernel messages, USB, memory, storage, A/B boot, the logs of the daemon, miner and proxy; not the system log and not the remote syslog host) and the connection test of every configured pool |
| `/metrics` | the same data in the Prometheus text format, see below |

Pools that run through the Stratum V2 translator proxy appear as one entry with the URL "Stratum V2 pools, through the local
proxy" (the miner sees only the proxy). `/metrics` has `minenewpeon_sv2_proxy_up`, `_uptime_seconds`, `_upstreams`, `_shares_per_minute` and
`_min_miner_hashrate_hashes_per_second` while the proxy is configured. See [stratum-v2.md](stratum-v2.md). `/api/v1/diag` has a section "Stratum V2 proxy output" while the proxy runs.

`miner.state` is `running`, `no_pool` (no pool enabled, the miner is stopped on purpose) or `error` (the miner does not answer,
with `miner.error`). Every answer has `api_version` and `generated_at` (time of the snapshot, UTC).

The API returns `best_share` unrounded. The web interface shows it as a whole number from 100 up and with at most two decimals below that.

`/api/v1/status` also carries `blocks_found` (blocks the miner has found; kept across restarts of the miner and the device in
`blocks.json` on the data partition) and `last_block_at` (time of the last one, only after the first block). `/metrics` has
`minenewpeon_blocks_found_total`. The web interface shows a note on the status page when a block was found.

`/api/v1/diag` follows the switch of `/api/v1` (no switch of its own) and the cache time like all other answers. The pool tests
take a few seconds, so the snapshot is built in the background and a request never waits for it, except the very first one after
the start (up to 30 s). Secrets are redacted as on the web page.

## Prometheus and Grafana

`GET /metrics` gives the snapshot in the Prometheus text format (base units: seconds, bytes, hashes per second). It uses the same
token, cache and rate limit as `/api/v1`. Scrape no more often than the cache time (default 300 s; an interval of 60 s is fine
too, the answer then repeats). Prometheus example:

```
scrape_configs:
  - job_name: minenewpeon
    scrape_interval: 60s
    scheme: https
    authorization:
      credentials: mnp_...        # or credentials_file
    tls_config:
      insecure_skip_verify: true  # or ca_file: minenewpeon.pem
    static_configs:
      - targets: ["minenewpeon.local"]
```

Grafana reads the data from Prometheus (data source type Prometheus). Metrics: `minenewpeon_hashrate_hashes_per_second`,
`minenewpeon_device_hashrate_hashes_per_second{device="BES0"}`, `minenewpeon_pool_up{url="..."}`, `minenewpeon_accepted_shares_total`,
`minenewpeon_cpu_temperature_celsius`, `minenewpeon_load{period="1m"}`, `minenewpeon_memory_available_bytes` and more.
Values the miner does not report (a device temperature of 0) are left out.

## Cache

All answers come from one status snapshot, kept in memory. It is renewed in the background when it is older than the cache time
(default 300 s, 5 to 3600). However many clients ask, the miner is asked at most once per interval, and requests never wait for
the miner (only the very first one after the start does). A snapshot with a miner error is renewed after 15 s at the latest.
Answers carry `Cache-Control: private, max-age=<remaining>`, `Age` and an `ETag`; a matching `If-None-Match` gets `304`.

## Rate limit

Per minute (fixed window): 60 requests per token and 10 per client address for requests without a valid token (both can be
changed on the page Api; 0 turns the token limit off). Over the limit the answer is `429` with `Retry-After` (seconds);
`RateLimit-Limit`, `RateLimit-Remaining` and `RateLimit-Reset` show the budget. Requests with a wrong token count against the
address limit, which slows down guessing. The counters live in memory and start again with the daemon.

## Example

```
curl --cacert minenewpeon.pem -H "Authorization: Bearer mnp_..." https://minenewpeon.local/api/v1/status
```
