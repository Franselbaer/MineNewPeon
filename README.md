# MineNewPeon

Neuaufbau von [MinePeon](https://mineforeman.com/minepeon/) (Neil Fincham, GPLv3, 2014 eingestellt):
ein schlankes Linux-Image für Raspberry Pi mit automatisch gestartetem Miner und einer einfachen
Weboberfläche zum Steuern und Auswerten. Gedacht für Hobby-Hardware (USB-ASIC und FPGA-Sticks), nicht als Gewinnprojekt.

Status: Vorabversion (v0.1.5). Der Daemon läuft und wird in der Pipeline gegen einen echten BFGMiner getestet.
Das Raspberry-Pi-Image (Alpine Linux, zuerst für den Pi 1) wird beim Release gebaut und im Emulator getestet, ist aber noch nicht auf echter Hardware geprüft.
Wie man es installiert, steht in der [Installationsanleitung](docs/install.md).

## Schnellstart

Hinweis: Der Raspberry Pi 1 wird unterstützt, ist aber langsam. Der Start dauert mehrere Minuten und die Oberfläche braucht Geduld (Einzelheiten in der Installationsanleitung).

1. Aus den [Releases](https://github.com/Franselbaer/MineNewPeon/releases) das Image laden:
   `alpine-armv6` für den Raspberry Pi 1. Images für Pi 2 bis 5 folgen.
2. Mit dem [Raspberry Pi Imager](https://www.raspberrypi.com/software/) (Eintrag "Eigenes Image verwenden") auf eine SD-Karte oder einen USB-Stick schreiben.
3. Optional, aber empfohlen: auf dem Laufwerk `ALPINE` (Boot-Partition) die Datei `minenewpeon-password` mit dem gewünschten Passwort anlegen (siehe Anleitung). Ohne Datei gilt das Standardpasswort `minenewpeon`, die Oberfläche verlangt dann sofort ein neues.
4. Pi mit Netzwerkkabel (der Router muss per DHCP eine Adresse vergeben) und Miner-Sticks starten, im Browser
   `https://<IP-Adresse>` öffnen (im Router nachsehen) oder den Namen, den der Router dem Pi per DHCP zugewiesen hat.
   `minenewpeon.local` geht im Alpine-Image noch nicht. Die Zertifikatswarnung bestätigen (siehe Anleitung),
   Passwort ändern, Pool eintragen, fertig.

Raspberry Pi 1 und Zero (ARMv6) werden noch nicht unterstützt, sind aber als Ziel fest eingeplant: Möglichst viel alte Hardware soll laufen.

## Was es kann (und was noch fehlt)

| Bereich | Stand |
|---|---|
| Daemon mit Weboberfläche: Status, Graphen (Stunde bis Jahr), Pools, Settings, Passwort | gebaut |
| BFGMiner als Standard-Miner, überwacht und neu gestartet | gebaut |
| Pool-Vorschläge für kleine Miner (solo und shared), Erklärungen per Mouseover | gebaut |
| Funktionstest in der Pipeline: echter BFGMiner 5.5.0, Mock-Pool, CPU-Mining mit Zeitlimit | gebaut |
| BFGMiner-Fork mit Paketen für amd64, arm64 und armhf | gebaut |
| Miner-Versionen per Weboberfläche aus dem Fork nachladen, Prüfsumme, Rückfall bei Fehlstart | gebaut |
| Stratum-V2-Pools über Translator-Proxy | geplant |
| HTTPS mit selbstsigniertem Zertifikat, Namen folgen DHCP-Name und IP | gebaut |
| Signierte Releases (Ed25519 über SHA256SUMS) | vorbereitet, noch ohne Schlüssel |
| Alpine-Image für den Pi 1 (ARMv6, rund 70 MB, System im RAM, Datenpartition), Starttest im Emulator | gebaut, nicht auf Hardware geprüft |
| Images für Pi 2 bis 5 (armv7, aarch64) | geplant, BFGMiner-Pakete sind gebaut |
| Raspberry Pi Zero (kein Ethernet) | später |
| XMRig als optionaler zweiter Miner | geplant |

Der Entwurf steht in [docs/design.md](docs/design.md), die Installation in [docs/install.md](docs/install.md), die Aufräum-Liste für BFGMiner in
[docs/bfgminer-entstauben.md](docs/bfgminer-entstauben.md), die Pflege der Pool-Liste in [docs/pool-liste.md](docs/pool-liste.md).

## Dienste und Datenfluss

Normalfall mit einem Stratum-V1-Pool:

```mermaid
flowchart LR
    B["Browser"] -->|"HTTPS, Passwort"| D["minenewpeon<br/>Weboberfläche, Supervisor, Statistik"]
    D -->|"startet und überwacht"| M["BFGMiner"]
    D -.->|"JSON-API, nur 127.0.0.1:4028"| M
    M -->|"USB"| U["ASIC- und FPGA-Sticks"]
    M -->|"Stratum V1"| P["Pool"]
```

Mit einem Stratum-V2-Pool schaltet der Daemon einen Übersetzer davor. BFGMiner und cgminer sprechen nur V1:

```mermaid
flowchart LR
    D["minenewpeon"] -->|"startet"| M["BFGMiner"]
    D -->|"startet"| X["Stratum-V2-<br/>Translator-Proxy"]
    M -->|"Stratum V1, nur lokal"| X
    X -->|"Stratum V2, verschlüsselt"| P2["Pool mit V2"]
    M -->|"Stratum V1, direkt"| P1["Pool mit V1"]
```

Austauschbare Miner: Der Daemon spricht über eine Backend-Schnittstelle mit dem Miner. BFGMiner ist der Standard,
weitere Miner kommen als Adapter dazu.

```mermaid
flowchart TB
    W["Weboberfläche"] --> L["Daemon-Logik"]
    L --> I{{"Backend-Schnittstelle"}}
    I --> A1["cgminer-API-Adapter<br/>BFGMiner, cgminer, sgminer"]
    I -.->|"optional, geplant"| A2["XMRig-Adapter"]
    I -.->|"später"| A3["weitere Miner"]
    L --> S["Statistik<br/>Ringpuffer und SVG-Graphen"]
    L --> Y["System<br/>Temperatur, Last, Reboot"]
```

## Woher die Miner kommen

Das Image enthält eine BFGMiner-Version. Weitere Versionen lädt die Weboberfläche auf Knopfdruck aus den Releases des
eigenen Forks, prüft die Prüfsumme und kann bei einem Fehler zur vorherigen Version zurückschalten.

```mermaid
flowchart LR
    U["luke-jr/bfgminer<br/>Upstream, Stand 2018"] -->|"Fork"| F["Franselbaer/bfgminer"]
    F -->|"Pipeline: bauen für amd64, arm64, armhf"| R["Release mit<br/>Paketen und SHA256SUMS"]
    R -->|"beim Image-Bau"| I["Raspberry-Pi-Image"]
    R -->|"Knopfdruck in der Oberfläche"| G["Gerät: neue Version<br/>auf der Datenpartition"]
    G -->|"Start schlägt fehl"| Z["automatisch zurück<br/>auf die alte Version"]
```

## Aufbau des Images (geplant)

Auf SD-Karten sind Schreibzugriffe das Risiko. Die Wurzel ist deshalb schreibgeschützt, nur eine kleine Datenpartition wird beschrieben.

```mermaid
flowchart TB
    subgraph Karte["SD-Karte"]
        BOOT["Boot"]
        ROOT["Wurzel, schreibgeschützt<br/>System, minenewpeon, erste BFGMiner-Version"]
        DATA["Datenpartition ext4, commit=600<br/>Konfiguration, Statistik, Zertifikate, nachgeladene Miner"]
    end
    RAM["RAM: Logs, tmpfs"] -.-> ROOT
```

## Pipeline und Releases

Nichts wird lokal gebaut. Auf `feature/*` und `bug/*` läuft nur die schnelle Go-Prüfung. Der Funktionstest mit echtem
BFGMiner läuft bei Pull Requests und auf `dev` und `main`. Ein Release-Tag baut Binärdateien und Images.

```mermaid
flowchart LR
    F["feature/* oder bug/*"] -->|"Go-Prüfung"| PR1["Pull Request nach dev"]
    PR1 -->|"Go-Prüfung und<br/>Funktionstest mit BFGMiner"| DEV["dev"]
    DEV -->|"Pull Request"| MAIN["main"]
    MAIN -->|"Tag vX.Y.Z, SemVer"| REL["Release:<br/>Binärdateien, Prüfsummen, Pi-Images"]
```

`main` und `dev` sind geschützt: Änderungen nur per Pull Request, kein Force-Push.

## Entwickeln

Es wird nichts lokal installiert oder gebaut. Alles läuft in GitHub Actions (Go-Prüfung, Funktionstest im Container mit
BFGMiner 5.5.0 aus dem Quellcode, Mock-Pool unter `tools/mockpool`). Der Test begrenzt sich selbst auf höchstens
280 Sekunden und einen CPU-Kern.

## Lizenz

GPL-3.0, siehe [LICENSE](LICENSE). Code und Gestaltung sind eine Neuentwicklung nach dem Funktionsbild
von MinePeon; es wird kein MinePeon-Code übernommen.
