package web

// GET /metrics: the status snapshot of the monitoring interface in the Prometheus text format (version 0.0.4).
// Same token, cache and rate limit as /api/v1. Base units (seconds, bytes, hashes per second). Values the miner does
// not report (a temperature of 0) are left out instead of reported as 0.

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// metricLabel escapes a label value (backslash, double quote and line feed).
func metricLabel(v string) string {
	return strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`).Replace(v)
}

func metricNum(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}

func metricsText(st Status, at time.Time) []byte {
	var b strings.Builder
	head := func(name, typ, help string) {
		fmt.Fprintf(&b, "# HELP %s %s\n# TYPE %s %s\n", name, help, name, typ)
	}
	one := func(name, typ, help string, v float64) {
		head(name, typ, help)
		fmt.Fprintf(&b, "%s %s\n", name, metricNum(v))
	}
	head("minenewpeon_info", "gauge", "Versions of the daemon and the miner (value is always 1).")
	fmt.Fprintf(&b, "minenewpeon_info{version=\"%s\",miner_version=\"%s\"} 1\n", metricLabel(st.Version), metricLabel(st.MinerVersion))
	one("minenewpeon_snapshot_timestamp_seconds", "gauge", "Time the status snapshot was taken (Unix time).", float64(at.Unix()))
	up := 0.0
	if minerState(st) == "running" {
		up = 1
	}
	one("minenewpeon_miner_up", "gauge", "1 if the miner runs and answers.", up)
	one("minenewpeon_miner_uptime_seconds", "gauge", "Seconds since the miner was started.", float64(st.MinerUptime))
	one("minenewpeon_hashrate_hashes_per_second", "gauge", "Average hashrate of all devices.", st.Summary.MHS*1e6)
	one("minenewpeon_accepted_shares_total", "counter", "Accepted shares since the miner started.", float64(st.Summary.Accepted))
	one("minenewpeon_rejected_shares_total", "counter", "Rejected shares since the miner started.", float64(st.Summary.Rejected))
	one("minenewpeon_hardware_errors_total", "counter", "Hardware errors since the miner started.", float64(st.Summary.HWErrors))
	one("minenewpeon_blocks_found_total", "counter", "Blocks found by the miner (kept across restarts).", float64(st.BlocksFound))
	one("minenewpeon_best_share", "gauge", "Best share difficulty since the miner started.", st.Summary.BestShare)
	one("minenewpeon_devices", "gauge", "Number of mining devices.", float64(len(st.Devices)))
	one("minenewpeon_alerts", "gauge", "Number of active alerts.", float64(len(st.Alerts)))
	if p := st.Proxy; p != nil && p.Configured {
		run := 0.0
		if p.Running {
			run = 1
		}
		one("minenewpeon_sv2_proxy_up", "gauge", "1 if the Stratum V2 translator proxy runs.", run)
		one("minenewpeon_sv2_proxy_uptime_seconds", "gauge", "Seconds since the Stratum V2 proxy was started.", float64(p.UptimeSecs))
		one("minenewpeon_sv2_proxy_upstreams", "gauge", "Number of active Stratum V2 pools.", float64(len(p.Upstreams)))
		if p.Settings != nil {
			one("minenewpeon_sv2_proxy_shares_per_minute", "gauge", "Share rate the proxy aims for.", p.Settings.SharesPerMinute)
			one("minenewpeon_sv2_proxy_min_miner_hashrate_hashes_per_second", "gauge", "Hashrate that sets the starting difficulty of the proxy.", p.Settings.MinMinerHashrate)
		}
	}

	lbl := func(name string, id int) string {
		return fmt.Sprintf("{device=\"%s%d\"}", metricLabel(name), id)
	}
	head("minenewpeon_device_hashrate_hashes_per_second", "gauge", "Average hashrate of one device.")
	for _, d := range st.Devices {
		fmt.Fprintf(&b, "minenewpeon_device_hashrate_hashes_per_second%s %s\n", lbl(d.Name, d.ID), metricNum(d.MHS*1e6))
	}
	head("minenewpeon_device_hardware_errors_total", "counter", "Hardware errors of one device.")
	for _, d := range st.Devices {
		fmt.Fprintf(&b, "minenewpeon_device_hardware_errors_total%s %d\n", lbl(d.Name, d.ID), d.Errors)
	}
	head("minenewpeon_device_temperature_celsius", "gauge", "Temperature of one device (only devices that report one).")
	for _, d := range st.Devices {
		if d.Temp > 0 {
			fmt.Fprintf(&b, "minenewpeon_device_temperature_celsius%s %s\n", lbl(d.Name, d.ID), metricNum(d.Temp))
		}
	}
	head("minenewpeon_pool_up", "gauge", "1 if the pool is alive.")
	for _, p := range st.Pools {
		v := 0
		if p.Status == "Alive" {
			v = 1
		}
		fmt.Fprintf(&b, "minenewpeon_pool_up{url=\"%s\"} %d\n", metricLabel(p.URL), v)
	}
	head("minenewpeon_pool_accepted_shares_total", "counter", "Accepted shares per pool.")
	for _, p := range st.Pools {
		fmt.Fprintf(&b, "minenewpeon_pool_accepted_shares_total{url=\"%s\"} %d\n", metricLabel(p.URL), p.Accepted)
	}
	head("minenewpeon_pool_rejected_shares_total", "counter", "Rejected shares per pool.")
	for _, p := range st.Pools {
		fmt.Fprintf(&b, "minenewpeon_pool_rejected_shares_total{url=\"%s\"} %d\n", metricLabel(p.URL), p.Rejected)
	}

	s := st.System
	if s.TempC > 0 {
		one("minenewpeon_cpu_temperature_celsius", "gauge", "CPU temperature of the device.", s.TempC)
	}
	head("minenewpeon_load", "gauge", "Load average of the device.")
	fmt.Fprintf(&b, "minenewpeon_load{period=\"1m\"} %s\nminenewpeon_load{period=\"5m\"} %s\nminenewpeon_load{period=\"15m\"} %s\n", metricNum(s.Load1), metricNum(s.Load5), metricNum(s.Load15))
	one("minenewpeon_uptime_seconds", "gauge", "Seconds since the device started.", float64(s.UptimeSecs))
	if s.MemTotal > 0 {
		one("minenewpeon_memory_total_bytes", "gauge", "Memory of the device.", float64(s.MemTotal))
		one("minenewpeon_memory_available_bytes", "gauge", "Memory that programs can still use.", float64(s.MemAvailable))
	}
	return []byte(b.String())
}
