# Monitoring API (v1)

Read-only JSON interface for scripts and monitoring tools. It is off until you switch it on on the page **Api** of the web interface.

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
| `/api/v1/system` | CPU temperature, load, uptime of the device |

`miner.state` is `running`, `no_pool` (no pool enabled, the miner is stopped on purpose) or `error` (the miner does not answer,
with `miner.error`). Every answer has `api_version` and `generated_at` (time of the snapshot, UTC).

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
