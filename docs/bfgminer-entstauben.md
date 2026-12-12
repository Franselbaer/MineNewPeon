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

## Vorgehen

Je Punkt ein `feature/*`- oder `bug/*`-Branch im Fork, PR nach `dev`, Funktionstest grün, dann Release-Tag.
Ein USB-Gerät am Pi wäre für die Treiber-Timings nötig (offen, Martin fragen).
