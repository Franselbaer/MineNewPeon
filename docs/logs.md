# Logs

All logs of the system live in `/var/log`, which is in RAM (the system is diskless). They are gone after a reboot and they
use memory, so none of them may grow without limit.

## Files

| File | Content |
| --- | --- |
| `minenewpeon.log` | the daemon: start, update, slot, pool and proxy decisions, errors |
| `miner.log` | BFGMiner: device scan, pool connection, every accepted share, the status line every 20 seconds |
| `proxy.log` | the Stratum V2 translator proxy |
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

## Not yet

The system log (`syslogd`) and the kernel messages go to files of their own, and a remote syslog host can be set in the web
interface: both are planned and not part of this change.
