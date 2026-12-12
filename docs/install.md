# Installation

Stand: v0.1.5, Vorabversion. Das Image (Alpine Linux) startet in der Pipeline im Emulator (QEMU) und besteht dort die Funktionstests,
ist aber noch nicht auf echter Hardware geprüft. Erstes Ziel ist der Raspberry Pi 1.
Rückmeldungen und Fehler bitte als Issue im Repository melden.

> **Der Raspberry Pi 1 wird unterstützt, braucht aber Geduld.** Er hat nur einen Prozessor mit 700 MHz und 256 bis 512 MB
> Arbeitsspeicher. Der Start dauert mehrere Minuten (vor allem das Laden der Treiber), die erste Anmeldung nach dem Start
> einige Sekunden, und die Oberfläche reagiert langsamer als auf einem PC. Das ist normal: kurz warten, nicht mehrfach
> klicken, nicht den Strom ziehen. Für das reine Mining ist er ausreichend, die Hashrate kommt aus den USB-Minern.

## Was man braucht

- Raspberry Pi 1 (Model B/B+). Pi 2 bis 5 folgen mit eigenen Images; der Pi Zero fehlt vorerst (kein Ethernet-Anschluss, siehe unten)
- SD-Karte mit mindestens 8 GB, Netzteil, Netzwerkkabel (WLAN ist im Image nicht eingerichtet)
- USB-Miner (ASIC- oder FPGA-Sticks), am besten an einem Hub mit eigener Stromversorgung
- Einen Pool-Zugang (Bitcoin-Adresse oder Pool-Konto)

## Das richtige Image

Auf der Seite [Releases](https://github.com/Franselbaer/MineNewPeon/releases) gibt es das Image:

| Image | Geräte |
|---|---|
| `minenewpeon-<version>-alpine-armv6.img.xz` | Raspberry Pi 1 (ARMv6). Rund 70 MB. Die Pakete für Pi 2 bis 5 (armv7, aarch64) sind gebaut, die zugehörigen Images folgen. |

Die früheren Images auf Basis von Raspberry Pi OS werden nicht mehr gebaut; Alpine ist die künftige Basis aller Images.

Zu jedem Image gibt es eine Datei `<Image>.sha256`. Vor dem Schreiben die Prüfsumme der heruntergeladenen Datei vergleichen:

```
shasum -a 256 <Image>.img.xz     # macOS und Linux, Ergebnis mit dem Inhalt der .sha256-Datei vergleichen
```

Ab dem Zeitpunkt, an dem Signaturschlüssel hinterlegt sind (siehe [signing.md](signing.md)), liegt auch eine Signatur dabei.
Bis dahin ist die Prüfsumme nur ein Schutz gegen Übertragungsfehler, nicht gegen einen manipulierten Download.

## Auf SD-Karte oder USB-Stick schreiben

Die Images schreibt man mit dem [Raspberry Pi Imager](https://www.raspberrypi.com/software/) (kostenlos, für macOS, Windows und Linux).
Er schreibt auf SD-Karten und auf USB-Sticks oder -Festplatten.

1. Raspberry Pi Imager installieren und starten.
2. Beim Gerät und beim Betriebssystem ganz unten "Eigenes Image verwenden" wählen und die heruntergeladene `.img.xz`-Datei auswählen
   (nicht vorher entpacken, der Imager kann das).
3. Das Ziellaufwerk wählen, schreiben, warten bis der Imager fertig meldet. Alle Daten auf dem Ziellaufwerk gehen verloren,
   deshalb das richtige Laufwerk prüfen.

Von einem USB-Stick starten nur neuere Modelle (Pi 4 und 5) ohne Weiteres; bei älteren Modellen ist die SD-Karte der
normale Weg. Das Image ist für die Schonung von SD-Karten ausgelegt (siehe [design.md](design.md)).

Anpassungen des Imagers (WLAN, Benutzer, SSH) sind für dieses Image nicht vorgesehen.

## Erster Start

**Voraussetzung: Netzwerkkabel mit DHCP.** Beim ersten Hochfahren muss der Pi über den Ethernet-Anschluss per DHCP eine
IP-Adresse bekommen (normaler Router, kein festes Netz nötig). Das Zertifikat für HTTPS wird aus dem Gerätenamen, dem
per DHCP erhaltenen Namen und den IP-Adressen des Geräts erzeugt. Ohne Adresse fehlen diese Namen im Zertifikat, und die
Oberfläche ist nicht sauber erreichbar. Bekommt der Pi später eine neue Adresse oder einen neuen Namen, erneuert er das
Zertifikat selbst.

Die Reihenfolge ist fest vorgesehen:

1. Hochfahren mit Kabel und DHCP, Zertifikat entsteht.
2. Per Weboberfläche anmelden und das Passwort ändern. Solange das Standardpasswort gilt, ist alles andere gesperrt.
3. Erst nach der Passwortänderung gehen die übrigen Teile auf. Dazu zählen die Oberfläche selbst und der Miner-Betrieb;
   SSH und WLAN sind so eingeplant, dass sie sich erst danach einschalten (noch nicht gebaut). Vor der Passwortänderung läuft
   kein SSH.

1. SD-Karte einlegen, Netzwerkkabel und Miner-Sticks anschließen, Strom anschließen.
2. Der erste Start dauert auf dem Pi 1 etwa eine bis zwei Minuten. Der Dienst `minenewpeon` startet automatisch und startet danach den Miner.
3. Die IP-Adresse des Geräts im Router nachsehen (oder den vom DHCP vergebenen Namen `minenewpeon` nutzen, wenn der Router
   ihn auflöst) und im Browser `https://<IP-Adresse>` öffnen. Der Name `minenewpeon.local` funktioniert im Alpine-Image noch
   nicht (es fehlt der mDNS-Dienst, ist eingeplant).
4. Der Browser warnt vor dem Zertifikat. Das Gerät erzeugt ein eigenes, selbst signiertes Zertifikat, deshalb ist die Warnung
   normal. Unter "Erweitert" bestätigen ("Trotzdem fortfahren"). Auf der Seite **HTTPS** steht der Fingerabdruck des
   Zertifikats; wer sichergehen will, vergleicht ihn mit dem in der Browserwarnung angezeigten.
5. Anmeldung: Benutzername beliebig, Passwort wie unter "Anfangspasswort festlegen" oder das Standardpasswort.

### Anfangspasswort festlegen

Das Passwort legt man vor dem ersten Start auf der Karte fest:

1. Nach dem Schreiben mit dem Imager die Karte (oder den Stick) kurz herausziehen und wieder einstecken. Der Computer zeigt
   dann ein Laufwerk namens `ALPINE`.
2. Dort eine Textdatei `minenewpeon-password` anlegen (ohne Endung). Sie enthält nur das Passwort in einer Zeile,
   8 bis 200 Zeichen, ohne Steuerzeichen.
3. Laufwerk auswerfen, Karte in den Pi stecken und starten.

Beim ersten Start übernimmt der Daemon das Passwort und löscht die Datei. Das Passwort steht nirgends im Log.
Die Anmeldung nutzt nur das Passwort; als Benutzername geht ein beliebiger Name, zum Beispiel `admin`.
Ändern kann man es später unter Settings.

### Ohne Passwortdatei: Standardpasswort

Fehlt die Datei oder ist das Passwort unbrauchbar (zu kurz, zu lang, Steuerzeichen), gilt das Standardpasswort
**`minenewpeon`** (Benutzername beliebig, zum Beispiel `admin`). Weil es öffentlich in dieser Anleitung steht, ist es nur
eine Starthilfe:

- Solange es gilt, ist die Oberfläche gesperrt. Nach der Anmeldung landet man auf der Seite **Settings** mit einem roten
  Hinweis, alle anderen Seiten leiten dorthin um und die Schnittstellen antworten mit 403.
- Erst nach dem Setzen eines neuen Passworts (mindestens 8 Zeichen, nicht wieder `minenewpeon`) wird die Oberfläche
  freigegeben. Danach mit dem neuen Passwort neu anmelden.
- Auch die Konfiguration (Pools, Pfade) wird bis dahin nicht ausgeliefert.
- Wer im Netz zuerst ein Passwort setzt, übernimmt das Gerät. Deshalb den ersten Start nur im eigenen, vertrauten Netz
  machen und das Passwort sofort ändern.
- Das Gerät sollte bis dahin nur im eigenen Netz hängen. Ein Pi mit Standardpasswort darf nicht aus dem Internet erreichbar sein.

Besser ist es, die Passwortdatei zu nutzen, dann gilt das Standardpasswort nie.

## Einrichten

1. **Pools:** Seite "Pools". Vorschläge für kleine Miner sind markiert als *solo* (ein Block gewinnt alles, selten, aber
   ganz) oder *shared* (viele kleine Anteile, regelmäßig). Die Erklärungen stehen als Mouseover an den (i)-Symbolen.
   Als Benutzername meist die eigene Bitcoin-Adresse, oft mit Zusatz `.name` für den Miner; das Passwort ist meist `x`.
2. **Miner:** Seite "Miner". Das Image bringt BFGMiner 5.5.4 mit. Neuere Versionen lassen sich dort nachladen
   und umschalten; schlägt der Start fehl, schaltet der Daemon nach 60 Sekunden zur vorherigen Version zurück.
3. **Settings:** Bei der Ersteinrichtung eine einzige Seite: Passwort (Pflicht) und Zeitzone (Standard `Europe/Berlin`), ein Klick auf
   "Save and sign in". Später getrennt: Zeitzone, erwartete Geräte und Hashrate für Warnungen, und **Passwort ändern**.
4. **Diagnostics:** Kernelmeldungen, erkannte USB-Geräte und serielle Anschlüsse, Treiber, udev, Speicher und Log, zum Kopieren.
   Hilft bei Problemen mit USB-Minern, ohne dass man an die Konsole muss.
5. **Status:** Graphen (Stunde bis Jahr), Temperatur, Last, erkannte Geräte, Pools, Neustart von Miner oder Gerät.

## Ohne Image ausprobieren

Das Binary `minenewpeon` gibt es für Linux auf amd64, arm64 und arm. Es braucht einen installierten BFGMiner:

```
./minenewpeon -config config.json
```

Die Beispielkonfiguration steht in `image/stage-mnp/00-install/files/config.json`. Ohne USB-Geräte meldet BFGMiner keine
Geräte, die Oberfläche läuft trotzdem. Auf einem Mac mit Parallels geht das in einer Debian-arm64-VM; das Pi-Image selbst
startet dort nicht, weil es die Pi-Firmware zum Booten braucht.

## Bekannte Einschränkungen in v0.1.5

- Das System läuft im Arbeitsspeicher (Alpine, "diskless"); auf die Karte geschrieben wird nur die Datenpartition `MNPDATA`
  (Konfiguration, Passwort, Zertifikat, Verlauf). Updates des Systems kommen als neues Image, nicht per `apk upgrade`.
  Der Weg, dabei die Daten zu behalten (nur die Systempartition ersetzen), ist noch nicht gebaut.
- Der Miner startet erst, wenn mindestens ein Pool aktiv eingetragen ist. Nach einem Absturz wartet der Daemon mindestens
  10 Sekunden bis zum Neustart.
- Die Oberfläche lädt auf dem Pi 1 spürbar langsamer als auf einem PC (700-MHz-Prozessor, HTTPS). Die Passwortprüfung wird
  zwischengespeichert, Graphen laden einmal pro Minute und nur bei sichtbarem Tab.
- CPU-Mining ist im BFGMiner enthalten, wird vom Daemon aber nie eingeschaltet (zu hohe Dauerlast für die Geräte).
- Stratum-V2-Pools werden noch nicht unterstützt (BFGMiner spricht nur V1).
- Kein WLAN, kein SSH im Image. Geplant: SSH schaltet sich erst nach der Passwortänderung in der Weboberfläche ein und
  nutzt dieses Passwort, danach ist WLAN-Einrichtung vorgesehen.
- Der Pi Zero fehlt vorerst: er ist durch den Ablauf beim ersten Start (Ethernet mit DHCP) vorerst
  nicht nutzbar, weil er keinen Ethernet-Anschluss hat. Das wird später gesondert angeschaut.
- Releases sind noch nicht signiert.

## Update ohne Datenverlust

Ab der Version, die diese Funktion enthält, aktualisiert sich das Gerät über die Weboberfläche (**Settings**, Abschnitt
**Software update**). Passwort, Pools und Einstellungen bleiben erhalten, weil nur die Konfigurationsdatei auf der
Boot-Partition (`minenewpeon.apkovl.tar.gz`: Daemon, BFGMiner, Systemeinstellungen) ausgetauscht wird, nie die
Datenpartition.

Ablauf: neueste Version abfragen, Datei laden, SHA-256 prüfen, Inhalt prüfen, Boot-Partition kurz beschreibbar
einhängen, neue Datei unter einem Hilfsnamen schreiben, die alte als `minenewpeon.apkovl.tar.gz.bak` sichern,
umbenennen, wieder schreibgeschützt einhängen, neu starten. Bei Stromausfall vor dem Umbenennen bleibt die alte Datei
unverändert. Bootet das Gerät nach einem Update nicht richtig, SD-Karte an einen PC stecken und die `.bak`-Datei
wieder in `minenewpeon.apkovl.tar.gz` umbenennen.

Grenzen: Kernel, Firmware und das Alpine-Grundsystem ändert dieser Weg nicht, dafür braucht es weiterhin ein neues
Image (dabei geht die Datenpartition verloren). Die Prüfsumme stammt aus demselben Release wie die Datei, sie schützt
vor Übertragungsfehlern, noch nicht vor einem manipulierten Release. Die Signatur kommt später.
