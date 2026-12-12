package miner

// Entry describes an installable miner. Packages are only downloaded on request
// through the web interface, checked by SHA-256 and unpacked to <MinersDir>/<ID>/.
type Entry struct {
	ID string `json:"id"`
	// Kind: "miner" or "proxy" (e.g. a Stratum V2 translator that the daemon puts in front of the miner).
	Kind        string `json:"kind"`
	Name        string `json:"name"`
	Description string `json:"description"`
	Backend     string `json:"backend"` // adapter in the daemon
	Binary      string `json:"binary"`  // path of the program file in the package
	License     string `json:"license"`
	Algorithms  string `json:"algorithms"` // z. B. "SHA-256 (ASIC, FPGA)"
	// Packages per architecture (GOARCH): URL and SHA-256.
	Packages map[string]Package `json:"packages"`
}

type Package struct {
	URL    string `json:"url"`
	SHA256 string `json:"sha256"`
}

// DefaultCatalog returns the built-in catalogue. Checksums of the self-built
// packages are entered by the release pipeline (catalog.json in the release).
func DefaultCatalog() []Entry {
	return []Entry{
		{
			ID: "bfgminer", Kind: "miner", Name: "BFGMiner 5.5.0", Backend: "bfgminer", Binary: "bin/bfgminer",
			License: "GPL-3.0", Algorithms: "SHA-256 (ASIC, FPGA)",
			Description: "Modular miner for ASIC and FPGA devices over USB. Default.",
		},
		{
			ID: "xmrig", Kind: "miner", Name: "XMRig", Backend: "xmrig", Binary: "bin/xmrig",
			License: "GPL-3.0", Algorithms: "RandomX, CryptoNight and others (CPU), no Bitcoin",
			Description: "CPU miner with a built-in donation fee (default 1 %). Optional.",
		},
		{
			ID: "sv2-translator", Kind: "proxy", Name: "Stratum V2 Translator Proxy", Backend: "sv2proxy", Binary: "bin/translator_sv1",
			License: "MIT/Apache-2.0", Algorithms: "Stratum V1 (miner) to Stratum V2 (pool)",
			Description: "Stratum reference implementation. Lets V1 miners like BFGMiner work with V2 pools.",
		},
	}
}
