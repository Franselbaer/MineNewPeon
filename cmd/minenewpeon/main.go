// minenewpeon: daemon with a web interface that supervises a miner.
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
	_ "time/tzdata" // embed the time zone data: Alpine ships none

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/found"
	"github.com/Franselbaer/MineNewPeon/internal/installer"
	"github.com/Franselbaer/MineNewPeon/internal/logs"
	"github.com/Franselbaer/MineNewPeon/internal/miner"
	"github.com/Franselbaer/MineNewPeon/internal/slot"
	"github.com/Franselbaer/MineNewPeon/internal/stats"
	"github.com/Franselbaer/MineNewPeon/internal/sv2"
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
	// proxy is the Stratum V2 translator proxy, started only while a Stratum V2 pool is active.
	proxy     miner.Supervisor
	proxyInfo web.ProxyInfo // the static part, set by applyProxy; Running and UptimeSecs are added live
	dir       string
	logs      *logs.Set // the log files below /var/log; nil without (the programs then keep their output in memory only)
}

func (r *runtime) Backend() miner.Backend     { r.mu.Lock(); defer r.mu.Unlock(); return r.b }
func (r *runtime) Restart()                   { r.sup.Restart() }
func (r *runtime) MinerUptime() time.Duration { return r.sup.Uptime() }
func (r *runtime) MinerOutput(n int) string   { return r.output("miner", &r.sup, n) }
func (r *runtime) ProxyOutput(n int) string   { return r.output("proxy", &r.proxy, n) }

// output returns the last n lines of a program: from its log file (it reaches back over restarts and rotations), or from
// memory if there is no log file.
func (r *runtime) output(name string, s *miner.Supervisor, n int) string {
	if r.logs != nil {
		if out := r.logs.Last(name, n); out != "" {
			return out
		}
	}
	return s.Output(n)
}

// startLogs opens the log of the daemon and makes the standard logger write to it instead of the standard error output.
// fw sends the lines to the remote syslog host (switched off until the setting is applied).
// It returns the set for the logs of the programs the daemon supervises, or nil if the log directory cannot be used:
// then the daemon keeps logging to the standard error output and the programs keep their output in memory only.
func startLogs(dir string, fw *logs.Forwarder) *logs.Set {
	set := logs.NewSet(dir)
	set.Forward = fw.Send // every line that goes into a log also goes to the remote syslog host, if one is set
	own, err := set.Open("minenewpeon")
	if err != nil {
		log.Printf("logs: %v, no log files", err)
		return nil
	}
	log.SetOutput(own)
	return set
}

// startSystemLogs fills the logs system.log (what syslogd forwards to us, see /etc/conf.d/syslog of the image) and
// kernel.log (the kernel message buffer). If one of them cannot be started, the others still work.
func startSystemLogs(ctx context.Context, set *logs.Set) {
	if set == nil {
		return
	}
	if l, err := set.Open("system"); err != nil {
		log.Printf("logs: system: %v", err)
	} else if _, err := logs.ServeSyslog(ctx, logs.SyslogAddr, l); err != nil {
		log.Printf("logs: system: %v", err)
	}
	if l, err := set.Open("kernel"); err != nil {
		log.Printf("logs: kernel: %v", err)
	} else if err := logs.ReadKmsg(ctx, logs.KmsgPath, l, set.Last("kernel", 1) != ""); err != nil {
		log.Printf("logs: kernel: %v", err)
	}
}

// attachLogs lets the miner and the proxy write their output (and a marker line for every start and exit) to their logs.
func (r *runtime) attachLogs() {
	for name, sup := range map[string]*miner.Supervisor{"miner": &r.sup, "proxy": &r.proxy} {
		sup.Name = name
		if r.logs == nil {
			continue
		}
		l, err := r.logs.Open(name)
		if err != nil {
			log.Printf("logs: %s: %v", name, err)
			continue
		}
		sup.Sink = l
	}
}

// Proxy describes the Stratum V2 proxy: what applyProxy planned plus whether the process runs now.
func (r *runtime) Proxy() web.ProxyInfo {
	r.mu.Lock()
	pi := r.proxyInfo
	r.mu.Unlock()
	if up := r.proxy.Uptime(); up > 0 {
		pi.Running, pi.UptimeSecs = true, int64(up.Seconds())
	}
	return pi
}

func (r *runtime) Apply() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	c := r.cfg.Get()
	// Order: shipped version (image), otherwise configuration/PATH.
	c.Miner.Binary = installer.ResolveBinary(bundledMinersDir, c.Miner.Binary)
	// Stratum V2 pools go through the translator proxy: the miner gets one local V1 pool in their place.
	if err := r.applyProxy(&c); err != nil {
		return err
	}
	b, err := miner.New(c, r.dir)
	if err != nil {
		return err
	}
	argv, err := b.Prepare(c)
	if err != nil {
		return err
	}
	r.b = b
	// BFGMiner exits at once without a pool (status 1). So it is not started without an active pool,
	// otherwise a useless restart loop runs (noticeable load on small devices).
	if !hasEnabledPool(c) {
		r.sup.Stop()
		log.Printf("miner: no active pool configured, miner is not started")
		return nil
	}
	// The proxy opens its local port only after it has connected to the pool. A miner that starts before finds the port
	// closed, drops to the next pool and comes back only after its retry pause and stability period (several minutes
	// without Stratum V2). So the miner waits for the port; if it does not open in time, it starts anyway.
	if usesProxy(c) {
		if !sv2.WaitListening(sv2.LocalHost, sv2.LocalPort, proxyWait) {
			log.Printf("proxy: not listening on %s:%d after %v, starting the miner anyway", sv2.LocalHost, sv2.LocalPort, proxyWait)
		}
	}
	r.sup.Start(argv, installer.LibEnv(argv[0])...)
	return nil
}

// proxyWait is how long the miner start waits for the port of the proxy (a variable for the tests).
var proxyWait = 15 * time.Second

// usesProxy reports whether the pool list of the miner has the local entry of the proxy.
func usesProxy(c config.Config) bool {
	for _, p := range c.Pools {
		if p.Enabled && sv2.IsLocalURL(p.URL) {
			return true
		}
	}
	return false
}

// applyProxy starts or stops the Stratum V2 proxy and replaces the V2 pools in c by the local entry for the miner.
// A V2 pool the system cannot serve (no proxy in this image) is left out and reported in the note of Proxy().
// The caller holds r.mu.
func (r *runtime) applyProxy(c *config.Config) error {
	var in []sv2.Pool
	for _, p := range c.Pools {
		if p.Enabled && p.URL != "" {
			in = append(in, sv2.Pool{URL: p.URL, User: p.User, Pass: p.Pass})
		}
	}
	plan := sv2.Build(in)
	note := strings.Join(plan.Problems, "; ")
	bin := ""
	ups := plan.Upstreams
	if len(ups) > 0 {
		if bin = installer.ResolveProxy(bundledProxyDir); bin == "" {
			note = "Stratum V2 pools are active, but this system has no Stratum V2 proxy: they are not used"
			plan = sv2.Plan{Pools: dropLocal(plan.Pools)}
		}
	}
	pi := web.ProxyInfo{Configured: len(ups) > 0, Available: bin != "", Note: note, Upstreams: []web.ProxyUpstream{}}
	for i, u := range ups {
		pi.Upstreams = append(pi.Upstreams, web.ProxyUpstream{Host: u.Host, Port: u.Port, Priority: i + 1})
	}
	if pi.Available {
		st := plan.Settings(c.ExpectedMHs)
		pi.Settings = &st
	}
	r.proxyInfo = pi
	pools := make([]config.Pool, 0, len(plan.Pools))
	for _, p := range plan.Pools {
		pools = append(pools, config.Pool{URL: p.URL, User: p.User, Pass: p.Pass, Enabled: true})
	}
	c.Pools = pools
	if len(plan.Upstreams) == 0 {
		r.proxy.Stop()
		return nil
	}
	if err := os.MkdirAll(r.dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(r.dir, "translator.toml")
	if err := os.WriteFile(path, []byte(plan.Config(c.ExpectedMHs)), 0o600); err != nil {
		return err
	}
	log.Printf("proxy: Stratum V2, %d pool(s) through the translator on %s:%d", len(plan.Upstreams), sv2.LocalHost, sv2.LocalPort)
	r.proxy.Start([]string{bin, "-c", path})
	return nil
}

// dropLocal removes the entry for the proxy from the pool list of the miner.
func dropLocal(pools []sv2.Pool) []sv2.Pool {
	var out []sv2.Pool
	for _, p := range pools {
		if !sv2.IsLocalURL(p.URL) {
			out = append(out, p)
		}
	}
	return out
}

func hasEnabledPool(c config.Config) bool {
	for _, p := range c.Pools {
		if p.Enabled {
			return true
		}
	}
	return false
}

// bundledMinersDir contains the BFGMiner version shipped with the image (read-only).
// bootDir is the boot partition of the Alpine image (mounted read-only, contains the apkovl file).
const bootDir = "/media/mmcblk0p1"

const bundledMinersDir = "/opt/minenewpeon/miners/bfgminer"

// bundledProxyDir contains the Stratum V2 translator proxy shipped with the image (a variable for the tests).
var bundledProxyDir = "/opt/minenewpeon/sv2"

func main() {
	confPath := flag.String("config", "/etc/minenewpeon/config.json", "configuration file")
	showVersion := flag.Bool("version", false, "print the version")
	flag.Parse()
	if *showVersion {
		println(version)
		return
	}
	syslogFw := logs.NewForwarder()
	defer syslogFw.Close()
	logSet := startLogs(logs.Dir, syslogFw)
	store, err := config.Load(*confPath)
	if err != nil {
		log.Fatalf("configuration: %v", err)
	}
	cfg := store.Get()
	syslogFw.Configure(web.SyslogForward(cfg.Syslog))
	if err := os.MkdirAll(cfg.StateDir, 0o750); err != nil {
		log.Fatal(err)
	}
	// A backup file on the boot partition (settings of a former system) is restored before anything else. It brings its
	// own password hash, so the normal first-start password below is skipped.
	if cfg.PasswordHash == "" && importStartBackup(store, cfg.BackupFile) {
		cfg = store.Get()
		log.Printf("first start: settings restored from %s", cfg.BackupFile)
	}
	if cfg.PasswordHash == "" {
		// A password placed on the boot partition before the first start takes precedence over a random one.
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
			log.Printf("first start: password taken from %s", cfg.PasswordFile)
		case useDefault:
			log.Printf("first start: default password set, the interface demands a change")
		default:
			// Password into a file only, not into the log. The user changes it under Settings.
			pwFile := filepath.Join(cfg.StateDir, "initial-password")
			if err := os.WriteFile(pwFile, []byte(pw+"\n"), 0o600); err != nil {
				log.Fatal(err)
			}
			log.Printf("first start: initial password is in %s", pwFile)
		}
	}
	rt := &runtime{cfg: store, dir: filepath.Join(cfg.StateDir, "run"), logs: logSet}
	rt.attachLogs()
	if err := rt.Apply(); err != nil {
		log.Fatalf("Miner: %v", err)
	}
	st := stats.New()
	statsFile := filepath.Join(cfg.StateDir, "stats.json")
	_ = st.Load(statsFile)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startSystemLogs(ctx, logSet)
	logs.Notify("minenewpeon " + version + " started") // proves the way syslogd -> daemon -> system.log -> remote syslog
	blocks := found.Load(filepath.Join(cfg.StateDir, "blocks.json"))
	go sample(ctx, rt, st, statsFile, blocks)

	keys, _ := verify.EmbeddedKeys()
	// With A/B boot the system may run from the second slot: its mount point replaces the fixed first one.
	slots := slot.New(filepath.Join(cfg.StateDir, "ab-state.json"))
	boot := slots.BootDir(bootDir)
	upd := &update.Manager{
		APIBase: "https://api.github.com", Repo: "Franselbaer/MineNewPeon", Current: version,
		Arch: strings.TrimPrefix(installer.PackageArch(goruntime.GOARCH), "alpine-"),
		Keys: keys, RequireSig: verify.Enforced(), CacheTTL: 10 * time.Minute,
		BootDir: boot, WorkDir: filepath.Join(cfg.StateDir, "update"),
		// The boot set is about 80 MB: allow more time than for the small requests.
		Client:  &http.Client{Timeout: 20 * time.Minute},
		Remount: func(rw bool) error { return system.RemountBoot(boot, rw) },
		Restart: func() error { return system.Power("reboot") },
	}
	upd.Beta = func() bool { return store.Get().UpdateBeta }
	if !strings.HasPrefix(installer.PackageArch(goruntime.GOARCH), "alpine-") {
		upd.Arch = "" // only the Alpine image knows this update path
	} else {
		upd.Slots = slots
		// A slot mounted writable by the initramfs (second slot) goes back to read-only; this is a no-op elsewhere.
		_ = system.RemountBoot(boot, false)
	}
	ws := &web.Server{Cfg: store, RT: rt, Stats: st, Blocks: blocks, Version: version, Update: upd, Syslog: syslogFw}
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
		log.Printf("TLS certificate, fingerprint (SHA-256): %s", fp)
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
		log.Printf("minenewpeon %s listening on %s (HTTP) and %s (HTTPS)", version, cfg.Listen, cfg.ListenTLS)
	} else {
		serve(&http.Server{Addr: cfg.Listen, Handler: ws.Handler(), ReadHeaderTimeout: 10 * time.Second}, false)
		log.Printf("minenewpeon %s listening on %s (HTTP only)", version, cfg.Listen)
	}
	if upd.Arch != "" {
		// After a trial boot of a new slot: commit it once the system is healthy (the miner answers, or no pool is set).
		slots.Resume(func() bool {
			if !hasEnabledPool(store.Get()) {
				return true
			}
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			_, err := rt.Backend().Version(c)
			return err == nil
		}, func() error { return system.Power("reboot") }, 60*time.Second, 5*time.Minute, log.Printf)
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

func sample(ctx context.Context, rt *runtime, st *stats.Store, file string, blocks *found.Tracker) {
	tick := time.NewTicker(time.Minute)
	defer tick.Stop()
	saved := time.Now()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			c, cancel := context.WithTimeout(ctx, 5*time.Second)
			if sum, err := rt.Backend().Summary(c); err == nil {
				st.Add(now, sum.MHS)
				blocks.Observe(sum.FoundBlocks)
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
