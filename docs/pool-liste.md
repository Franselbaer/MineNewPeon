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
