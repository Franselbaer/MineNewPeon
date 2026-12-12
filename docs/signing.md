# Signierte Releases

Eine Prüfsumme im selben Release schützt nur vor beschädigten Downloads. Damit auch ein manipuliertes Release auffällt, signiert die
Pipeline die Datei `SHA256SUMS` jedes Releases mit Ed25519 und legt `SHA256SUMS.sig` dazu. Der Daemon prüft die Signatur mit
festen, eingebauten öffentlichen Schlüsseln (`internal/verify/keys.txt`) und danach die Prüfsumme des Pakets.

Stand: vorbereitet, noch nicht scharf. Solange `keys.txt` leer ist, signiert die Pipeline nicht (Hinweis im Lauf) und
`verify.Enforced()` ist `false`. Die Signaturprüfung im Installer wird erst mit eingetragenen Schlüsseln verlangt.

## Einrichtung (einmalig, durch Martin)

Zwei getrennte Schlüssel, damit ein Verlust nur ein Repo trifft: einer für `MineNewPeon`, einer für `bfgminer`.
Die privaten Schlüssel erscheinen nirgends im Chat, in Logs oder im Repo.

1. Schlüssel erzeugen (OpenSSL 3, auf dem Mac vorhanden), im Beispiel für MineNewPeon:

   ```
   cd "$(mktemp -d)"
   openssl genpkey -algorithm ed25519 -out mnp-release.pem
   openssl pkey -in mnp-release.pem -pubout -outform DER | tail -c 32 | base64
   ```

   Die letzte Zeile ist der öffentliche Schlüssel (44 Zeichen, base64). Für den Fork dasselbe mit `bfgminer-release.pem`.

2. Den privaten Schlüssel in den Passwortmanager legen (Dateiinhalt von `*.pem`). Ohne Sicherung ist er bei Verlust weg, und alle
   Geräte bräuchten ein neues Image.

3. Den privaten Schlüssel als Secret ins jeweilige Repo legen (liest aus der Datei, nichts erscheint im Terminal):

   ```
   gh secret set RELEASE_SIGNING_KEY -R Franselbaer/MineNewPeon < mnp-release.pem
   gh secret set RELEASE_SIGNING_KEY -R Franselbaer/bfgminer < bfgminer-release.pem
   ```

4. Die lokalen `.pem`-Dateien löschen: `rm mnp-release.pem bfgminer-release.pem`.

5. Die beiden öffentlichen Schlüssel (je eine Zeile) in `internal/verify/keys.txt` eintragen, mit Kommentar davor, per Pull Request.
   Ab dann ist `Enforced()` wahr. Rotation: neuen öffentlichen Schlüssel zusätzlich eintragen, Image und Release mit dem neuen
   signieren, den alten erst nach einer Übergangszeit entfernen.

6. Empfohlen, in GitHub unter Settings, Environments: Umgebung `release` anlegen mit "Required reviewers" (du), das Secret dorthin
   verschieben und in den Release-Workflows `environment: release` ergänzen. Dann kann nur ein freigegebener Tag-Lauf signieren.

## Signatur prüfen von Hand

```
openssl pkey -pubin -inform DER -in <(printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'; echo '<PUBLIC-KEY-BASE64>' | base64 -d) -out pub.pem
openssl pkeyutl -verify -rawin -pubin -inkey pub.pem -in SHA256SUMS -sigfile SHA256SUMS.sig
sha256sum -c SHA256SUMS --ignore-missing
```

## Format

- `SHA256SUMS`: Ausgabe von `sha256sum`, eine Zeile je Datei.
- `SHA256SUMS.sig`: rohe 64-Byte-Ed25519-Signatur über den Dateiinhalt (`openssl pkeyutl -sign -rawin`). Als base64-Text wird sie ebenfalls akzeptiert.
- `keys.txt`: ein öffentlicher Schlüssel (32 Byte, base64) pro Zeile.

## Noch offen

- Der Katalog-Installer in der Weboberfläche ruft `verify.VerifySums` und `verify.CheckFile` auf, bevor er etwas entpackt.
- Image-Bau: `SHA256SUMS` der Images signieren, öffentlichen Schlüssel ins Image einbauen.
- Zusätzlich GitHub Artifact Attestations für Herkunftsnachweise (`gh attestation verify`), nur als Bonus für Menschen.
