# BFGMiner entstauben (eigene Runde)

Der Fork `Franselbaer/bfgminer` startet bei Upstream 5.5.0 (2018). Der Stand ist alt. In einer eigenen Runde,
getrennt vom Aufbau von MineNewPeon, wird er aktualisiert. Erste Version des Forks: `v5.5.1`, danach SemVer.

## Sammelliste

- Bau mit aktuellen Compilern: heute nur mit `-fcommon -Wno-error -Wno-deprecated-declarations`. Warnungen und
  `-fcommon` sauber beheben, damit die Flags weg können.
- Untermodule laden über `git://`-URLs (GitHub bedient sie nicht mehr): auf `https://` umstellen (`.gitmodules`),
  nicht nur per Build-Workaround.
- Abhängigkeiten prüfen: libusb, hidapi, libevent, libmicrohttpd, jansson, curl (Versionen, Deprecations).
- Schwierigkeit und Zahlenbereiche: Verarbeitung sehr großer Schwierigkeiten und Best-Share-Werte prüfen und testen
  (Mock-Pool mit kleinen und großen `mining.set_difficulty`-Werten).
- Pool-Schwierigkeit anfragen (Vorschlag/`--request-diff`): Option und Verhalten prüfen, in der Weboberfläche pro Pool anbieten.
- Zeit- und Warteschlangen-Parameter (scan-time, queue, expiry, Treiber-Timing z. B. Icarus): auf heutige
  Schwierigkeit und kleine Hashraten abstimmen, mit echtem Gerät testen.
- Stratum: V1 bleibt, V2 über den Translator-Proxy. Protokoll-Änderungen von Bitcoin (u. a. Post-Quantum) beobachten.
- Treiber für ältere Geräte behalten, Totes (z. B. OpenCL/GPU) nicht bauen, aber im Quelltext lassen.
- Tests: Funktionstest mit Mock-Pool läuft in MineNewPeon; für den Fork eigene Tests ergänzen.
- Pipeline im Fork gibt `bfgminer --help` und die Treiberliste als Artefakt aus, um Optionen zu belegen.

## Veraltete und verworfene Arbeit bei schnellen Pool-Wechseln

Beobachtung (Martin, 12.12.2026, rund 8 GH/s, gute Erfahrungen mit public-pool.io): Bei geteilten Pools kann neue Arbeit
so schnell kommen, dass langsame Geräte ihren Nonce-Bereich nicht fertig scannen, vor allem wenn die Schwierigkeit hoch ist.
Folge: viele verworfene (Discarded) und veraltete (Stale) Shares.

- Kennzahlen aus der API (`summary`: Discarded, Stale, Getworks) in der Oberfläche anzeigen und bei hoher Quote (z. B. über 5 %) warnen.
- Stellschrauben prüfen und anbieten: Scan-Zeit je Gerät, Verfallszeit (`--expiry`), Warteschlange (`--queue`), Treiber-Timing.
- Test: Mock-Pool mit häufigem `mining.notify` (clean_jobs) und hoher Schwierigkeit gegen den CPU-Miner, Stale-Quote messen.

## Branches im Fork, die sich anzusehen lohnen

Der Fork enthält viele Upstream-Branches. Für diese Runde interessant: `cksuggest` (vermutlich Schwierigkeitsvorschlag an den Pool),
`retrodiff`, `opt_sha256d`, `segwit`, `zeusminer-support`. Vor einer Übernahme prüfen, was sie ändern und ob sie bauen.

## Vorgehen

Je Punkt ein `feature/*`- oder `bug/*`-Branch im Fork, PR nach `dev`, Funktionstest grün, dann Release-Tag.
Ein USB-Gerät am Pi wäre für die Treiber-Timings nötig (offen, Martin fragen).
