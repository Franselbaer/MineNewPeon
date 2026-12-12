// minenewpeon: Daemon mit Weboberfläche, der einen Miner überwacht.
package main

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	goruntime "runtime"
	"strings"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata" // Zeitzonen-Daten einbetten: Alpine bringt keine mit

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/installer"
	"github.com/Franselbaer/MineNewPeon/internal/miner"
	"github.com/Franselbaer/MineNewPeon/internal/stats"
	"github.com/Franselbaer/MineNewPeon/internal/system"
	"github.com/Franselbaer/MineNewPeon/internal/tlsca"
	"github.com/Franselbaer/MineNewPeon/internal/update"
	"github.com/Franselbaer/MineNewPeon/internal/verify"
	"github.com/Franselbaer/MineNewPeon/internal/web"
)

var version = "dev"

type runtime struct {
	mu  sync.Mutex
	cfg *config.Store
	b   miner.Backend
	sup miner.Supervisor
	dir string
}

func (r *runtime) Backend() miner.Backend     { r.mu.Lock(); defer r.mu.Unlock(); return r.b }
func (r *runtime) Restart()                   { r.sup.Restart() }
func (r *runtime) MinerUptime() time.Duration { return r.sup.Uptime() }

func (r *runtime) Apply() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.cfg.Get()
	// Reihenfolge: nachgeladene Version (Datenpartition), mitgelieferte Version (Image), sonst Konfiguration/PATH.
	c.Miner.Binary = installer.ResolveBinary(minersDir(c), bundledMinersDir, c.Miner.Binary)
	b, err := miner.New(c, r.dir)
	if err != nil {
		return err
	}
	argv, err := b.Prepare(c)
	if err != nil {
		return err
	}
	r.b = b
	// BFGMiner beendet sich ohne Pool sofort (Status 1). Ohne aktiven Pool wird er daher nicht gestartet,
	// sonst läuft eine nutzlose Neustartschleife (auf kleinen Geräten spürbare Last).
	if !hasEnabledPool(c) {
		r.sup.Stop()
		log.Printf("miner: kein aktiver Pool eingetragen, Miner wird nicht gestartet")
		return nil
	}
	r.sup.Start(argv, installer.LibEnv(argv[0])...)
	return nil
}

func hasEnabledPool(c config.Config) bool {
	for _, p := range c.Pools {
		if p.Enabled {
			return true
		}
	}
	return false
}

// bundledMinersDir enthält die mit dem Image gelieferte BFGMiner-Version (schreibgeschützt).
// bootDir ist die Boot-Partition des Alpine-Images (schreibgeschützt eingehängt, enthält die apkovl-Datei).
const bootDir = "/media/mmcblk0p1"

const bundledMinersDir = "/opt/minenewpeon/miners/bfgminer"

func minersDir(c config.Config) string { return filepath.Join(c.StateDir, "miners", "bfgminer") }

func main() {
	confPath := flag.String("config", "/etc/minenewpeon/config.json", "Konfigurationsdatei")
	showVersion := flag.Bool("version", false, "Version ausgeben")
	flag.Parse()
	if *showVersion {
		println(version)
		return
	}
	store, err := config.Load(*confPath)
	if err != nil {
		log.Fatalf("Konfiguration: %v", err)
	}
	cfg := store.Get()
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		log.Fatal(err)
	}
	if cfg.PasswordHash == "" {
		// Ein vor dem ersten Start auf die Boot-Partition gelegtes Passwort hat Vorrang vor einem zufälligen.
		pw, fromFile := readStartPassword(cfg.PasswordFile)
		useDefault := !fromFile && cfg.DefaultPassword
		switch {
		case useDefault:
			pw = defaultPassword
		case !fromFile:
			pw = randomPassword()
		}
		h, err := web.HashPassword(pw)
		if err != nil {
			log.Fatal(err)
		}
		if err := store.Update(func(c *config.Config) { c.PasswordHash, c.PasswordDefault = h, useDefault }); err != nil {
			log.Fatal(err)
		}
		switch {
		case fromFile:
			removeStartPassword(cfg.PasswordFile)
			log.Printf("Erststart: Passwort aus %s übernommen", cfg.PasswordFile)
		case useDefault:
			log.Printf("Erststart: Standardpasswort gesetzt, die Oberfläche verlangt die Änderung")
		default:
			// Passwort nur in eine Datei, nicht ins Log. Der Benutzer ändert es unter Settings.
			pwFile := filepath.Join(cfg.StateDir, "initial-password")
			if err := os.WriteFile(pwFile, []byte(pw+"\n"), 0o600); err != nil {
				log.Fatal(err)
			}
			log.Printf("Erststart: Anfangspasswort steht in %s", pwFile)
		}
	}
	rt := &runtime{cfg: store, dir: filepath.Join(cfg.StateDir, "run")}
	if err := rt.Apply(); err != nil {
		log.Fatalf("Miner: %v", err)
	}
	st := stats.New()
	statsFile := filepath.Join(cfg.StateDir, "stats.json")
	_ = st.Load(statsFile)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go sample(ctx, rt, st, statsFile)

	keys, _ := verify.EmbeddedKeys()
	miners := &installer.Manager{
		APIBase: "https://api.github.com", Repo: cfg.ReleasesRepo, Dir: minersDir(cfg),
		Arch: installer.PackageArch(goruntime.GOARCH), Keys: keys, RequireSig: verify.Enforced(),
		Apply: rt.Apply,
		Healthy: func(ctx context.Context) error {
			_, err := rt.Backend().Version(ctx)
			return err
		},
	}
	upd := &update.Manager{
		APIBase: "https://api.github.com", Repo: "Franselbaer/MineNewPeon", Current: version,
		Arch: strings.TrimPrefix(installer.PackageArch(goruntime.GOARCH), "alpine-"),
		Keys: keys, RequireSig: verify.Enforced(),
		BootDir: bootDir, WorkDir: filepath.Join(cfg.StateDir, "update"),
		Remount: func(rw bool) error { return system.RemountBoot(bootDir, rw) },
		Restart: func() error { return system.Power("reboot") },
	}
	if !strings.HasPrefix(installer.PackageArch(goruntime.GOARCH), "alpine-") {
		upd.Arch = "" // nur das Alpine-Image kennt diesen Updateweg
	}
	ws := &web.Server{Cfg: store, RT: rt, Stats: st, Version: version, Miners: miners, Update: upd}
	var servers []*http.Server
	errc := make(chan error, 2)
	serve := func(srv *http.Server, useTLS bool) {
		servers = append(servers, srv)
		go func() {
			if useTLS {
				errc <- srv.ListenAndServeTLS("", "")
			} else {
				errc <- srv.ListenAndServe()
			}
		}()
	}
	if cfg.TLSEnabled {
		mgr := tlsca.New(filepath.Join(cfg.StateDir, "tls"))
		if err := mgr.Init(); err != nil {
			log.Fatalf("TLS: %v", err)
		}
		ws.TLS = mgr
		fp, _, _ := mgr.Info()
		log.Printf("TLS-Zertifikat, Fingerabdruck (SHA-256): %s", fp)
		tick := time.NewTicker(24 * time.Hour)
		defer tick.Stop()
		go mgr.Run(ctx, tick.C)
		httpHandler := ws.Handler()
		if cfg.HTTPRedirect {
			httpHandler = web.RedirectHandler(cfg.ListenTLS)
		}
		serve(&http.Server{Addr: cfg.Listen, Handler: httpHandler, ReadHeaderTimeout: 10 * time.Second}, false)
		serve(&http.Server{
			Addr:              cfg.ListenTLS,
			Handler:           ws.Handler(),
			ReadHeaderTimeout: 10 * time.Second,
			TLSConfig:         &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: mgr.GetCertificate},
		}, true)
		log.Printf("minenewpeon %s lauscht auf %s (HTTP) und %s (HTTPS)", version, cfg.Listen, cfg.ListenTLS)
	} else {
		serve(&http.Server{Addr: cfg.Listen, Handler: ws.Handler(), ReadHeaderTimeout: 10 * time.Second}, false)
		log.Printf("minenewpeon %s lauscht auf %s (nur HTTP)", version, cfg.Listen)
	}
	select {
	case <-ctx.Done():
	case err := <-errc:
		log.Fatal(err)
	}
	sc, c := context.WithTimeout(context.Background(), 5*time.Second)
	for _, srv := range servers {
		_ = srv.Shutdown(sc)
	}
	c()
	_ = st.Save(statsFile)
	rt.sup.Stop()
}

// clockFloor is a date before which the clock cannot be right (the date of this code). A Pi without a battery clock
// starts on an old date until NTP has synced; samples taken then would land in the wrong place in the graphs.
var clockFloor = time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

func sample(ctx context.Context, rt *runtime, st *stats.Store, file string) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	saved := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if now.Before(clockFloor) {
				continue // the clock has not been set yet (no battery clock, NTP still pending): do not record
			}
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			if sum, err := rt.Backend().Summary(c); err == nil {
				st.Add(now, sum.MHS)
			}
			cancel()
			if now.Sub(saved) > 10*time.Minute {
				_ = st.Save(file)
				saved = now
			}
		}
	}
}

func randomPassword() string {
	b := make([]byte, 9)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
