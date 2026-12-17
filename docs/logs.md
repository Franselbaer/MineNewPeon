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

The daemon also writes one line to the system logger when it starts (`minenewpeon vX started`) and when the remote syslog
setting is saved. The line takes the same way as every other system message, so a `system.log` that stays empty
(nothing else writes to the system logger on this device) still shows that the way works.

## Remote syslog

Under **Settings > Remote syslog** the logs can be copied to a syslog host in the network (a Linux machine with rsyslog, a NAS,
a log server). Off by default.

- **Setting:** host (name or IP address), port (default 514), protocol UDP or TCP, and a switch for the lines of the miner for
  accepted shares. The setting applies at once, no restart.
- **Name of the device:** the sender field of every message tells devices apart when there are several. By default it is the
  IP address of the device on the way to the syslog host (the address can change with DHCP: use a fixed lease, or give the device
  a name). An own name (letters, digits, dot, dash, underscore, up to 64) replaces the address.
- **What goes out:** every line that is written to one of the log files: daemon, miner, proxy, system and kernel. Format
  RFC 5424: `<priority>1 time host program - - - line`. The host field is the name or IP address of the device (see above), the program is
  `minenewpeon`, `bfgminer`, `translator_sv2`, `system` or `kernel`. System and kernel lines keep their own priority; the
  daemon, miner and proxy use the facilities local0, local1 and local2 (the proxy lines with `ERROR` and `WARN` as error and
  warning).
- **Lines for accepted shares** are sent by default: they are the sign that the miner is alive. Most of what the miner prints is
  such lines (about 1.7 MB per day in the log), so the switch can leave them out; rejected shares and everything else still go.
- **UDP** is one datagram per line, fast, and a lost line is not noticed. **TCP** is one line per message ending in a newline,
  with a new connection after an error.
- **If the host is down** the lines wait in a queue of 500; when it is full the oldest lines are dropped (the page shows how
  many). The device tries again after 1 s, 2 s, 4 s and so on, at most every 30 s, and then sends what waits. Dropped lines
  are not sent later; the log files on the device have them.
- **Status:** the settings page and the Diagnostics page show whether lines go out, how many were sent or dropped, and the
  last error. For UDP an error shows only when the system reports one (for example an unreachable host); a closed port on
  the other side may stay unnoticed.
- **Not encrypted.** Syslog over UDP or TCP is plain text. The lines have the pool addresses and the user name of the pool
  (usually a wallet address). Use it in a network you trust. TLS is not available yet.
- A token of the monitoring interface cannot read this setting, and the diagnostics it reads do not name the syslog host.

To try it, a receiver can be as small as `nc -ul 514` (UDP) or `nc -l 514` (TCP) on the log host, or `rsyslog` with `imudp` or
`imtcp` switched on.
