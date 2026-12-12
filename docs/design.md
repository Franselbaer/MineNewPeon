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

### Miner per Weboberfläche wählen und nachinstallieren

Das Image enthält nur den Daemon. Unter "Miner" wählt man einen Eintrag aus dem Katalog
(`internal/miner/catalog.go`); der Daemon lädt das Paket für die eigene Architektur, prüft die
SHA-256-Summe, entpackt es nach `/var/lib/minenewpeon/miners/<id>/<version>/` (Datenpartition) und stellt das Backend um.
Die Pakete baut die Pipeline aus dem Quellcode (BFGMiner 5.5.0, bei Bedarf XMRig) und
veröffentlicht sie samt `catalog.json` mit Prüfsummen als Release-Dateien.
XMRig (GPL-3.0, CPU-Miner, eingebaute Spendengebühr) ist optional.

### Protokolle: Stratum V1 und V2

BFGMiner und cgminer sprechen nur Stratum V1. Für Pools mit Stratum V2 (`stratum2+tcp://`) schaltet der
Daemon den Translator-Proxy der Stratum Reference Implementation (Katalogeintrag `sv2-translator`)
vor den Miner: Miner -> `127.0.0.1` (V1) -> Proxy -> Pool (V2). Neue Protokolle kommen so als Katalogeintrag
oder Adapter dazu, ohne den Rest zu ändern.

#### Miner-Versionen direkt aus dem Fork laden

- Das Image enthält BFGMiner in der Version, die beim Image-Bau aktuell war (schreibgeschützt in der Wurzel unter `/opt/minenewpeon/miners/bfgminer/<version>/`).
- Unter "Miner" fragt die Weboberfläche die Releases von `Franselbaer/bfgminer` ab (GitHub-API), zeigt Versionen mit
  Datum und Änderungsnotizen und markiert die installierte.
- "Installieren" lädt das Paket `bfgminer-<version>-linux-<arch>.tar.gz` für die eigene Architektur
  (amd64, arm64, armhf) samt `SHA256SUMS`, prüft die Summe, entpackt in ein neues Versionsverzeichnis,
  schaltet den Symlink `current` auf der Datenpartition um und startet den Miner neu. Schlägt der Start fehl (API nach 60 s nicht erreichbar),
  schaltet der Daemon automatisch auf die vorherige Version zurück.
- Prüfsummen aus demselben Release schützen vor beschädigten Downloads, nicht vor einem manipulierten Release.
  Dafür kommt später eine Signatur (Schlüssel im Image fest hinterlegt), bis dahin ist der Fork-Besitzer die Vertrauensbasis.
- Das Laden geschieht nur auf Knopfdruck, nie automatisch. Ohne Internet läuft die mitgelieferte Version weiter.

### Aktuell bleiben (Bitcoin-Protokolländerungen, Post-Quantum u. a.)

Bitcoin wird sich in den nächsten Jahren mehrfach ändern. Deshalb gilt:

- Jeder Miner wird in der Pipeline aus dem Quellcode gebaut, nie als fremdes Binärpaket übernommen.
  Pro Miner gibt es `miners/<id>/source.env` (Upstream-URL, Tag oder Commit) und `miners/<id>/patches/*.patch`.
  BFGMiner 5.5.0 ist der Startpunkt; nötige Änderungen (Protokoll, Compiler, Bibliotheken) kommen als Patch
  oder als Fork-Commit in dieses Repo und laufen durch dieselben Tests.
- Eine geplante Pipeline (wöchentlich) prüft Upstream auf neue Tags und Commits der Miner und der
  Stratum-V2-Komponenten und öffnet dafür einen Pull Request mit angehobenem Stand. Test grün, merge, Release.
- Jedes Release veröffentlicht Pakete je Architektur und `catalog.json` mit Prüfsummen.
- Der Daemon prüft den Katalog, zeigt "Update verfügbar" und installiert Miner-Updates auf Knopfdruck (mit
  Rückfall auf die vorherige Version, wenn der Funktionstest nach dem Update fehlschlägt).
- Der Funktionstest läuft gegen einen Mock-Pool. Neue Protokollfeatures bekommen dort einen Testfall,
  bevor der Miner angepasst wird.

## Image

Basis: Raspberry Pi OS Lite (Debian, arm64 und armhf) mit guter USB-Treiber-Unterstützung.
Erzeugt in der Pipeline (pi-gen oder Rootfs-Overlay), enthält: BFGMiner 5.5.0, `minenewpeon`,
systemd-Dienste, Erststart-Setup (Hostname, Passwort). Kein lokaler Build.

## Pipeline (GitHub Actions)

Gestufte Kette, damit nicht dauernd alles läuft:

| Anlass | Läuft |
|---|---|
| Push auf `feature/*`, `bug/*` | Go prüfen |
| PR nach `dev`, Push auf `dev` | Go prüfen, Funktionstest mit echtem BFGMiner |
| PR nach `main`, Push auf `main` | wie `dev` |
| Tag `vX.Y.Z` (Release von `main`) | wie `dev`, dazu Binärdateien, Release und Raspberry-Pi-Images |

Die Pi-Images werden nur beim Release gebaut (Workflow `image.yml`, Basis Raspberry Pi OS Lite).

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
- Raspberry-Pi-1-Unterstützung (armv6) ist Ziel, kein Kann: Solche Miner entstehen meist aus alten Teilen zum Spaß, deshalb
  soll möglichst viel alte Hardware laufen.

## Versionierung und Releases

SemVer. Ein Tag `vX.Y.Z` löst `release.yml` aus: Tests, Binärdateien (amd64, arm64, arm) mit `SHA256SUMS`
und ein GitHub-Release mit generierten Notizen. Tags mit Suffix (`v0.1.0-rc1`) werden Vorabversionen.
Solange das Projekt vor 1.0 steht, gilt 0.y.z: neue Funktionen erhöhen y, Fehlerbehebungen z.
Der Branch-Ablauf entspricht dem des OSERP-Forks: `feature/*` und `bug/*` -> PR nach `dev` -> PR nach `main` -> Tag.

## BFGMiner-Fork

Der Dockerfile-Build liest `BFGMINER_REPO` und `BFGMINER_TAG`. Ein Fork `Franselbaer/bfgminer` ändert nur diese
beiden Werte. Änderungen am Miner passieren dort auf Branches mit eigenen Tags (`bfgminer-5.5.0-mnp.1`) und
laufen durch denselben Funktionstest.

## Versionierung und Releases

SemVer. Ein Tag `vX.Y.Z` löst `release.yml` aus: Tests, Binärdateien (amd64, arm64, arm) mit `SHA256SUMS`
und ein GitHub-Release mit generierten Notizen. Tags mit Suffix (`v0.1.0-rc1`) werden Vorabversionen.
Solange das Projekt vor 1.0 steht, gilt 0.y.z: neue Funktionen erhöhen y, Fehlerbehebungen z.
Der Branch-Ablauf entspricht dem des OSERP-Forks: `feature/*` und `bug/*`, PR nach `dev`, PR nach `main`, Tag.

## BFGMiner-Fork

Der Dockerfile-Build liest `BFGMINER_REPO` und `BFGMINER_TAG`. Ein Fork `Franselbaer/bfgminer` ändert nur diese
beiden Werte. Änderungen am Miner passieren dort auf Branches mit eigenen Tags (`bfgminer-5.5.0-mnp.1`) und
laufen durch denselben Funktionstest.

## HTTPS für die lokale Weboberfläche

Entscheidung (Martin, 12.12.2026): ein selbstsigniertes Serverzertifikat genügt vorerst. Der Browser zeigt eine
Warnung, die man einmal bestätigt. Eine eigene CA oder Let's Encrypt bleibt als spätere Option offen.

- Beim ersten Start erzeugt der Daemon (Go-Standardbibliothek) ein selbstsigniertes Zertifikat (ECDSA P-256,
  1 Jahr gültig) in `<state_dir>/tls/`: `server.key` (0600), `server.pem`, `server.fingerprint`. HTTP leitet auf HTTPS um.
- Der SHA-256-Fingerabdruck steht im Log, in `server.fingerprint` und auf der Seite `https.html` (angemeldet, über
  `GET /api/tls/info` mit Ablaufdatum und Namen), damit man ihn mit der Browserwarnung vergleichen kann.
- Namensliste (SAN), vor dem Ausstellen ermittelt:
  - Hostname des Systems, `minenewpeon.local` und `localhost`
  - der Name, den der Pi per DHCP bekommen hat (aus dem Lease des Netzwerkdienstes, je nach Image systemd-networkd,
    NetworkManager oder dhcpcd), auch mit der Domain aus dem Lease
  - alle lokalen IP-Adressen (v4 und v6, ohne Loopback)
- Der Daemon prüft die Liste bei jedem Start des Dienstes (also nach jedem Reboot) und danach einmal täglich. Zusätzlich löst ein Verbindungsaufbau mit einem Namen
  oder einer IP, die nicht im Zertifikat steht, sofort eine Neuprüfung aus (höchstens alle 5 Minuten). So kostet die
  Prüfung im Leerlauf nichts, und ein DHCP-Wechsel der IP wird beim nächsten Aufruf behoben. Weicht die Liste ab oder läuft
  das Zertifikat in weniger als 30 Tagen ab, stellt er ein neues aus (derselbe Schlüssel) und lädt es ohne Neustart (`tls.Config.GetCertificate`).
  Der Fingerabdruck ändert sich dabei, die Browserwarnung kann erneut erscheinen.
- Konfiguration: `listen_tls` (Standard `:443`), `http_redirect` (Standard `true`, HTTP auf `listen` antwortet mit 308 auf
  `https://<Host>/`) und `tls_enabled` (Standard `true`).
- HTTP-only bleibt als bewusster Schalter für Testumgebungen (`tls_enabled: false`).
- Das Passwort der Oberfläche (Basic Auth) setzt HTTPS voraus, sonst läuft es im Klartext durchs Netz.

## SD-Karte schonen (Image)

Ziel (Martin, 12.12.2026): keine Karte darf durch unser System nach einem Jahr kaputt sein. Wie lange eine bestimmte
Karte hält, muss nicht bekannt sein. Verzögerte Schreibvorgänge im Minutenbereich sind in Ordnung.

- **Wurzel schreibgeschützt** (`ro`), `/etc` und `/var` als tmpfs-Overlay. Ein Stromausfall kann das System nicht beschädigen.
- **Kleine Datenpartition** (ext4, `noatime,commit=600`) für `/var/lib/minenewpeon`: Konfiguration, Statistik, Zertifikate,
  nachinstallierte Miner-Versionen. Sie wird beim ersten Start auf die Kartengröße erweitert.
- **Logs im RAM**: `journald` mit `Storage=volatile` und kleiner Obergrenze, `/tmp` und `/var/tmp` als tmpfs, kein Swap
  (bei Bedarf `zram`). Schreibintensive Systemdienste (apt-Timer, Man-Indexer) aus.
- **Daemon**: Statistik im RAM, Sicherung alle 10 bis 30 Minuten (einstellbar) und beim sauberen Beenden.
  Konfiguration nur bei Änderung, dann sofort mit `fsync`. Zertifikate nur bei Neuausstellung.
- **Systemupdates** kommen über neue Images, nicht über `apt` auf dem Gerät. Miner-Updates gehen auf die Datenpartition.
- **Richtwert**: unter 500 MB Schreibmenge pro Tag auf der Karte. Gemessen wird die Menge mit `/proc/diskstats` nach
  einer Stunde Laufzeit und das Ergebnis in der Doku festgehalten.

## Unterstützte Raspberry-Pi-Modelle

- **arm64-Image**: Pi 3, 4, 5, Zero 2 (64 Bit).
- **armhf-Image**: Pi 2 und neuer im 32-Bit-Betrieb. Der BFGMiner-Build des Forks entsteht auf Debian-armhf (armv7).
- **Pi 1 und Pi Zero (armv6)** sind vorerst nicht unterstützt. Dafür müsste BFGMiner in einer Raspberry-Pi-OS-armhf-Umgebung
  (armv6-Baseline) gebaut werden. Das ist als Folgeaufgabe fest eingeplant, weil alte Hardware ausdrücklich unterstützt werden soll
  (Daemon mit `GOARM=6`, BFGMiner mit armv6-Flags, eigenes Image). Bei Entscheidungen schwache Geräte mitdenken: wenig RAM, wenig CPU, langsame Karten.

## Image-Bau (`image.yml`)

Nur bei einem Release-Tag. pi-gen (Action `usimd/pi-gen-action`) baut Raspberry Pi OS Lite (bookworm) plus die Stufe
`image/stage-mnp`: Daemon, mitgelieferte BFGMiner-Version aus einem Fork-Release (Prüfsumme geprüft) und systemd-Dienst.
Noch offen: schreibgeschützte Wurzel, Datenpartition, Erststart-Erweiterung, Zertifikatsdienst.
