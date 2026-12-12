# Entwurf MineNewPeon

## Funktionsumfang (nach Vorlage MinePeon 0.2.4.6)

Menü: Status, Pools, Settings, Plugins (später), About.

- **Status**: Graphen Stunde / Tag / Woche / Monat / Jahr (Hashrate), Temperatur, CPU-Last (1/5/15 min),
  Miner-Version, Miner-Laufzeit, Systemlaufzeit, Best Share; Tasten Miner neu starten, Reboot, Shutdown;
  Tabelle Pools (URL, User, Status, Accepted, Rejected, Discarded, Diff, Best) und Geräte
  (Name, ID, Temp, Hashrate, Accept, Reject, Error, Utility, Last Share).
- **Pools**: bis zu vier Pools (URL, User, Passwort), Speichern startet den Miner mit neuer Konfiguration neu.
- **Settings**: Zeitzone, Sprache, Passwort der Oberfläche, erwartete Geräteanzahl und erwartete Hashrate
  (Alarm bei Unterschreitung), E-Mail-Alarm mit SMTP (optional Auth).
- Auf die Spendenfunktion des Originals wird verzichtet.

## Architektur

Ein Go-Daemon `minenewpeon` (statische Binärdatei, eingebettete Oberfläche, keine Laufzeit-Abhängigkeiten):

```
Browser -> web (HTTP, Login) -> Dienst-Logik
                                 |-- miner.Backend  (austauschbar)
                                 |-- stats  (Ringpuffer je Zeitraum, eigene SVG-Graphen, JSON-Datei)
                                 |-- system (Temperatur, Last, Uptime, Reboot, Shutdown, Zeitzone)
                                 `-- alert  (SMTP)
```

### Austauschbare Miner (`internal/miner`)

```go
type Backend interface {
    Name() string
    Version(ctx) (string, error)
    Summary(ctx) (Summary, error)    // Hashrate, Accepted, Rejected, Best Share, Uptime
    Devices(ctx) ([]Device, error)
    Pools(ctx) ([]PoolStatus, error)
    Command() ([]string, error)       // Aufruf mit der aktuellen Konfiguration
    WriteConfig(Config) error         // Pools und Optionen in die Konfigdatei des Miners
}
```

- Der Daemon startet und überwacht den Miner als Kindprozess (Neustart bei Absturz, Neustart auf Wunsch).
- `bfgminer` (Standard, Version 5.5.0 aus Quellen gebaut) und `cgminer`/`sgminer` sprechen denselben
  JSON-API-Dialekt auf Port 4028 (nur lokal): ein Adapter `cgminerapi` deckt sie ab.
- Andere Miner (z. B. cpuminer-opt, xmrig) bekommen je einen eigenen Adapter hinter derselben Schnittstelle.
- Wahl des Backends in `/etc/minenewpeon/config.json` (`"miner": "bfgminer"`).

## Image

Basis: Raspberry Pi OS Lite (Debian, arm64 und armhf) mit guter USB-Treiber-Unterstützung.
Erzeugt in der Pipeline (pi-gen oder Rootfs-Overlay), enthält: BFGMiner 5.5.0, `minenewpeon`,
systemd-Dienste, Erststart-Setup (Hostname, Passwort). Kein lokaler Build.

## Pipeline (GitHub Actions)

1. `go vet`, `go test` mit Race-Detektor, Lint.
2. Cross-Build `linux/arm`, `linux/arm64`, `linux/amd64`.
3. BFGMiner 5.5.0 aus dem Quellcode bauen (Docker, gecacht), Prüfung `bfgminer --version`.
4. **Funktionstest**: Container mit echtem BFGMiner und einem Mock-Stratum-Pool; der Daemon wird dagegen
   gestartet. Geprüft werden: Miner läuft, API erreichbar, Pool "Alive", Weboberfläche liefert Status,
   Pool ändern -> Miner startet neu und nutzt den neuen Pool, Login, Graphen-Endpunkte.
5. Adapter-Tests gegen einen Fake-API-Server (deckt andere Miner ab).
6. Auf Tags `v*`: Image bauen und als Release-Artefakt veröffentlichen.

## Offene Punkte

- Stick-/Geräte-Erkennung ohne Hardware nur über Mock/`--benchmark` testbar, echte USB-Geräte nicht in der CI.
- Raspberry-Pi-1-Unterstützung (armv6) nur, wenn BFGMiner dort sauber baut.
