package system

import (
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// fsStat is the usage of one mounted file system (bytes and inodes).
type fsStat struct {
	Size       uint64
	Used       uint64
	Free       uint64
	Inodes     uint64
	InodesUsed uint64
}

// virtualFS lists file system types that carry no data and only add noise to the storage overview.
var virtualFS = map[string]bool{
	"proc": true, "sysfs": true, "devpts": true, "devtmpfs": true, "cgroup": true, "cgroup2": true,
	"mqueue": true, "securityfs": true, "debugfs": true, "tracefs": true, "configfs": true, "fusectl": true,
	"bpf": true, "pstore": true, "autofs": true, "binfmt_misc": true, "squashfs": true, "hugetlbfs": true,
}

// humanBytes writes a byte count with a binary unit, e.g. 1536 as "1.5 KiB".
func humanBytes(n uint64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	f, i := float64(n), -1
	const units = "KMGT"
	for f >= 1024 && i < len(units)-1 {
		f /= 1024
		i++
	}
	return fmt.Sprintf("%.1f %ciB", f, units[i])
}

// storageReport builds the table of mounted data file systems from the content of /proc/mounts.
// stat looks up the usage of a mount point. On the diskless Alpine image the root file system is a tmpfs
// (RAM): everything written outside the data partition is lost at the next reboot, so the report says so.
func storageReport(mounts string, stat func(string) (fsStat, error)) string {
	var b strings.Builder
	tw := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "Mount point\tType\tSize\tUsed\tFree\tUse\tInodes\tMode")
	seen := map[string]bool{}
	rootType := ""
	for _, l := range strings.Split(mounts, "\n") {
		f := strings.Fields(l)
		if len(f) < 4 || virtualFS[f[2]] || seen[f[1]] {
			continue
		}
		seen[f[1]] = true
		if f[1] == "/" {
			rootType = f[2]
		}
		mode := "rw"
		for _, o := range strings.Split(f[3], ",") {
			if o == "ro" {
				mode = "ro"
			}
		}
		st, err := stat(f[1])
		if err != nil {
			fmt.Fprintf(tw, "%s\t%s\t-\t-\t-\t-\t-\t%s (%v)\n", f[1], f[2], mode, err)
			continue
		}
		use, inodes := "-", "-"
		if st.Size > 0 {
			use = fmt.Sprintf("%d%%", st.Used*100/st.Size)
		}
		if st.Inodes > 0 { // vfat reports no inodes
			inodes = fmt.Sprintf("%d%%", st.InodesUsed*100/st.Inodes)
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", f[1], f[2], humanBytes(st.Size), humanBytes(st.Used), humanBytes(st.Free), use, inodes, mode)
	}
	tw.Flush()
	if rootType == "tmpfs" || rootType == "ramfs" {
		b.WriteString("\nThe root file system lives in RAM (diskless system). Files outside the data partition are lost at reboot,\nand everything written there uses memory.\n")
	}
	return strings.TrimRight(b.String(), "\n")
}

func storage() string { return storageReport(readFile("/proc/mounts"), statFS) }

// memInfo shows the memory values that matter on a small device, including RAM held by tmpfs (Shmem) and swap.
func memInfo() string {
	want := []string{"MemTotal", "MemFree", "MemAvailable", "Buffers", "Cached", "Shmem", "SwapTotal", "SwapFree"}
	vals := map[string]uint64{}
	for _, l := range strings.Split(readFile("/proc/meminfo"), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		if n, err := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64); err == nil {
			vals[k] = n * 1024
		}
	}
	var out []string
	for _, k := range want {
		if v, ok := vals[k]; ok {
			out = append(out, fmt.Sprintf("%-13s %s", k+":", humanBytes(v)))
		}
	}
	return strings.Join(out, "\n")
}

// topProcesses lists the n processes with the largest resident memory (from /proc/<pid>/status).
func topProcesses(n int) string {
	type proc struct {
		name string
		pid  string
		rss  uint64
	}
	var ps []proc
	ents, _ := os.ReadDir("/proc")
	for _, e := range ents {
		if _, err := strconv.Atoi(e.Name()); err != nil {
			continue
		}
		p := proc{pid: e.Name()}
		for _, l := range strings.Split(readFile("/proc/"+e.Name()+"/status"), "\n") {
			k, v, _ := strings.Cut(l, ":")
			switch k {
			case "Name":
				p.name = strings.TrimSpace(v)
			case "VmRSS":
				if x, err := strconv.ParseUint(strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(v), "kB")), 10, 64); err == nil {
					p.rss = x * 1024
				}
			}
		}
		if p.rss > 0 {
			ps = append(ps, p)
		}
	}
	sort.Slice(ps, func(i, j int) bool { return ps[i].rss > ps[j].rss })
	if len(ps) > n {
		ps = ps[:n]
	}
	var out []string
	for _, p := range ps {
		out = append(out, fmt.Sprintf("%-10s pid %-6s %s", p.name, p.pid, humanBytes(p.rss)))
	}
	return strings.Join(out, "\n")
}

// systemLoad shows uptime, load average and, where the kernel offers it, the CPU temperature.
func systemLoad() string {
	var out []string
	if f := strings.Fields(readFile("/proc/uptime")); len(f) > 0 {
		if s, err := strconv.ParseFloat(f[0], 64); err == nil {
			d := time.Duration(s) * time.Second
			out = append(out, fmt.Sprintf("Uptime: %dd %dh %dmin", int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60))
		}
	}
	if f := strings.Fields(readFile("/proc/loadavg")); len(f) >= 3 {
		out = append(out, "Load average (1/5/15 min): "+strings.Join(f[:3], " "))
	}
	if t, err := strconv.Atoi(strings.TrimSpace(readFile("/sys/class/thermal/thermal_zone0/temp"))); err == nil {
		out = append(out, fmt.Sprintf("CPU temperature: %.1f °C", float64(t)/1000))
	}
	return strings.Join(out, "\n")
}
