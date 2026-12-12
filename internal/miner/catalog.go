package miner

// Entry beschreibt einen installierbaren Miner. Pakete werden erst auf Wunsch
// über die Weboberfläche geladen, per SHA-256 geprüft und nach <MinersDir>/<ID>/ entpackt.
type Entry struct {
	ID          string `json:"id"`
	// Kind: "miner" oder "proxy" (z. B. Stratum-V2-Übersetzer, den der Daemon vor den Miner schaltet).
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Backend     string `json:"backend"`     // Adapter im Daemon
	Binary      string `json:"binary"`      // Pfad der Programmdatei im Paket
	License     string `json:"license"`
	Algorithms  string `json:"algorithms"`  // z. B. "SHA-256 (ASIC, FPGA)"
	// Pakete je Architektur (GOARCH): URL und SHA-256.
	Packages map[string]Package `json:"packages"`
}

type Package struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// DefaultCatalog liefert den eingebauten Katalog. Prüfsummen der selbst gebauten
// Pakete trägt die Release-Pipeline ein (catalog.json im Release).
func DefaultCatalog() []Entry {
	return []Entry{
		{
			ID: "bfgminer", Kind: "miner", Name: "BFGMiner 5.5.0", Backend: "bfgminer", Binary: "bin/bfgminer",
			License: "GPL-3.0", Algorithms: "SHA-256 (ASIC, FPGA)",
			Description: "Modularer Miner für ASIC- und FPGA-Geräte per USB. Standard.",
		},
		{
			ID: "cgminer", Kind: "miner", Name: "cgminer", Backend: "cgminer", Binary: "bin/cgminer",
			License: "GPL-3.0", Algorithms: "SHA-256 (ASIC, FPGA)",
			Description: "Klassischer Miner mit derselben API wie BFGMiner.",
		},
		{
			ID: "xmrig", Kind: "miner", Name: "XMRig", Backend: "xmrig", Binary: "bin/xmrig",
			License: "GPL-3.0", Algorithms: "RandomX, CryptoNight u. a. (CPU), kein Bitcoin",
			Description: "CPU-Miner mit eingebauter Spendengebühr (Standard 1 %). Optional.",
		},
		{
			ID: "sv2-translator", Kind: "proxy", Name: "Stratum V2 Translator Proxy", Backend: "sv2proxy", Binary: "bin/translator_sv1",
			License: "MIT/Apache-2.0", Algorithms: "Stratum V1 (Miner) zu Stratum V2 (Pool)",
			Description: "Stratum Reference Implementation. Lässt V1-Miner wie BFGMiner an V2-Pools arbeiten.",
		},
	}
}
