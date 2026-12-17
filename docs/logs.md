# Logs

All logs of the system live in `/var/log`, which is in RAM (the system is diskless). They are gone after a reboot and they
use memory, so none of them may grow without limit.

## Files

| File | Content |
| --- | --- |
| `minenewpeon.log` | the daemon: start, update, slot, pool and proxy decisions, errors |
| `miner.log` | BFGMiner: device scan, pool connection, every accepted share, the status line every 20 seconds |
| `proxy.log` | the Stratum V2 translator proxy |
| `system.log` | everything the other services log through syslog (udev, network, clock, login) |
| `kernel.log` | the kernel messages (`dmesg`), in the same form: `[   54.594574] message` |
| `minenewpeon-stderr.log` | only a crash of the daemon itself (Go runtime); normally empty |

Miner and proxy logs have a marker line at every start and exit of the program, for example
`2026-12-17T04:53:04Z --- exited: exit status 1`, so the output before a restart stays readable next to the restart.
A line that the program prints twice in a row (BFGMiner prints some messages on both outputs) is written once.

## Size and rotation

- A log file is rotated at **1 MB** or after **24 hours**, whichever comes first (an empty file is not rotated).
- The old file is compressed with gzip and becomes `name.log.1.gz`; older generations move up to `name.log.5.gz`, the
  oldest one is deleted. So a log keeps 5 compressed generations plus the current file.
- All logs together may use **8 MB**. If they get over it, the oldest compressed files are deleted first.
- The miner log fills about 1.7 MB per day, nearly all of it lines for accepted shares: it reaches back about three days.
- Compressing a 1 MB file takes a fraction of a second on a Pi 1 and needs about 1 MB of RAM for a moment.

## Diagnostics page

The page shows the last 100 lines of each log (the kernel messages from `dmesg`, the daemon, the miner and the proxy). It
reads them from the log files, so the lines reach back over restarts of a program and over a rotation (after a rotation the
newest compressed generation fills up the lines). If `/var/log` cannot be used, the daemon logs to the standard error output
and miner and proxy keep their last 300 lines in memory only, as before.

## How the system and kernel logs get there

- **Services** log to `/dev/log`. The BusyBox `syslogd` of the system keeps that socket (so nothing is lost while the daemon
  restarts) and forwards every message by UDP to `127.0.0.1:5514`, where the daemon listens and writes `system.log`. The options
  are in `/etc/conf.d/syslog` of the image. Loopback only: the port is not reachable from the network.
- `syslogd` also keeps a local copy in `/var/log/messages` (at most 256 KB and one rotated file). It has what is logged before
  the daemon listens (early boot) and while the daemon restarts.
- **Kernel messages** are read by the daemon from `/dev/kmsg`. The first start reads everything since the boot; after a restart
  of the daemon it continues at the end, so nothing is written twice. The Diagnostics page shows the kernel part from `dmesg`,
  which has the whole ring buffer.

## Not yet

A remote syslog host that can be set in the web interface is planned and not part of this change.
