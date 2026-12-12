# MineNewPeon

Neuaufbau von [MinePeon](https://mineforeman.com/minepeon/) (Neil Fincham, GPLv3, 2014 eingestellt):
ein schlankes Linux-Image für Raspberry Pi mit automatisch gestartetem Miner und einer einfachen
Weboberfläche zum Steuern und Auswerten.

Status: Entwurf, im Aufbau. Siehe [docs/design.md](docs/design.md).

## Ziel

- Linux für den Raspberry Pi mit guter USB-Unterstützung (ASIC-/FPGA-Stick-Miner)
- [BFGMiner](https://github.com/luke-jr/bfgminer) 5.5.0 startet automatisch (Standard-Miner)
- weitere Miner-Software austauschbar (Backend-Schnittstelle)
- Weboberfläche: Status, Graphen (Stunde bis Jahr), Pools, Einstellungen, Neustart/Reboot/Shutdown, Alarme
- alles wird in der Pipeline gebaut und getestet, lokal ist nichts nötig

## Lizenz

GPL-3.0, siehe [LICENSE](LICENSE). Code und Gestaltung sind eine Neuentwicklung nach dem Funktionsbild
von MinePeon; es wird kein MinePeon-Code übernommen.
