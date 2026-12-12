# Pool-Liste für kleine Miner

Die Weboberfläche (Seite "Pools") zeigt Vorschläge aus `internal/poollist/pools.json`. Ein Klick trägt die URL in einen freien
Pool-Platz ein, Benutzername (eigene Bitcoin-Adresse) und Speichern bleiben bewusst Handarbeit.

## Regeln

- Jeder Eintrag hat `typ`: `solo` (Lotterie, Blockerlös nur beim eigenen Blockfund) oder `shared` (Anteilsauszahlung, z. B. PPLNS/FPPS).
  Die Oberfläche zeigt das als Plakette und erklärt den Unterschied. Bietet ein Betreiber beides, gibt es zwei Einträge.
- Nur Pools aufnehmen, die belegbar für kleine Miner taugen (niedrige Mindestschwierigkeit, Solo/Lotterie oder
  Schwierigkeitsanfrage). Jeder Eintrag braucht mindestens eine Quelle (URL).
- Keine Wallet-Adressen, keine Zugangsdaten in der Liste.
- Unseriöse oder eingestellte Pools nicht aufnehmen.
- `geprueft_am` setzen. Nach einem Jahr zeigt die Oberfläche einen Hinweis "älter als ein Jahr".

## Jährliche Prüfung

Am 1. Dezember legt `pool-review.yml` ein Issue mit Checkliste an. Die Prüfung ist Handarbeit oder wird einer Recherche-Sitzung
übergeben. Änderungen laufen als PR nach `dev`. Der Test `poollist_test.go` prüft das Format (URLs, Quellen, Pflichtfelder).

## Stand der ersten Fassung (12.12.2026)

- Recherche per Subagent aus öffentlichen Quellen. Viele Angaben stammen von Drittseiten (Händler-/Vergleichsseiten), nicht vom
  Betreiber. Die Oberfläche weist darauf hin. Bei der Jahresprüfung sind sie gegen die Betreiberseiten zu bestätigen.
- Stratum-V2-Endpunkte sind bewusst nicht eingetragen: Die Schlüssel kamen aus Drittquellen.
- Wichtig für langsame Miner: Erwartete Zeit pro Share = Schwierigkeit × 4,29 Mrd. / Hashrate (H/s). Bei 1 GH/s und Schwierigkeit
  10000 ist das rund ein Share alle 12 Stunden, bei Schwierigkeit 512 rund alle 37 Minuten. Pools mit sehr niedriger
  Mindestschwierigkeit sind für kleine Miner deshalb entscheidend.
- Ausgeschlossen wurden unter anderem große Pools mit Start-Schwierigkeit ab 16384, Parkseiten und Pools ohne öffentlichen Endpunkt.
