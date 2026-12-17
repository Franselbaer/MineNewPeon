package web

// Settings page "Remote syslog": copy the logs to a syslog host in the network. These handlers sit behind the browser
// sign-in.

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/Franselbaer/MineNewPeon/internal/config"
	"github.com/Franselbaer/MineNewPeon/internal/logs"
	"github.com/Franselbaer/MineNewPeon/internal/system"
)

// SyslogControl is the connection to the sender of the remote syslog lines (nil: there is none, the setting is only saved).
type SyslogControl interface {
	Configure(logs.ForwardConfig)
	Status() logs.ForwardStatus
}

// SyslogForward turns the saved setting into the setting of the sender.
func SyslogForward(c config.Syslog) logs.ForwardConfig {
	return logs.ForwardConfig{Enabled: c.Enabled, Host: c.Host, Port: c.Port, Proto: c.Proto, Shares: c.Shares, Name: c.Name}
}

type syslogStatusOut struct {
	State     string    `json:"state"` // "off", "sending" (the last line went out), "waiting" (nothing sent yet) or "error"
	Target    string    `json:"target,omitempty"`
	Sent      uint64    `json:"sent"`
	Dropped   uint64    `json:"dropped"`
	LastSent  time.Time `json:"last_sent,omitzero"`
	LastError string    `json:"last_error,omitempty"`
}

type syslogOut struct {
	Enabled bool            `json:"enabled"`
	Host    string          `json:"host"`
	Port    int             `json:"port"`
	Proto   string          `json:"proto"`
	Shares  bool            `json:"shares"`
	Name    string          `json:"name"`
	Status  syslogStatusOut `json:"status"`
}

func syslogState(st logs.ForwardStatus) syslogStatusOut {
	out := syslogStatusOut{State: "off", Target: st.Target, Sent: st.Sent, Dropped: st.Dropped, LastSent: st.LastSent, LastError: st.LastError}
	switch {
	case !st.Enabled:
	case st.LastError != "":
		out.State = "error"
	case st.Connected:
		out.State = "sending"
	default:
		out.State = "waiting"
	}
	return out
}

func (s *Server) syslogStatus() syslogStatusOut {
	if s.Syslog == nil {
		return syslogStatusOut{State: "off"}
	}
	return syslogState(s.Syslog.Status())
}

func (s *Server) syslogConf(w http.ResponseWriter, r *http.Request) {
	c := s.Cfg.Get().Syslog
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, syslogOut{Enabled: c.Enabled, Host: c.Host, Port: c.Port, Proto: c.Proto, Shares: c.Shares, Name: c.Name, Status: s.syslogStatus()})
}

// validSyslogHost accepts a host name or an IP address (IPv6 without brackets).
func validSyslogHost(h string) bool {
	if h == "" || len(h) > 253 {
		return false
	}
	return strings.Trim(strings.ToLower(h), "abcdefghijklmnopqrstuvwxyz0123456789.-:") == ""
}

func (s *Server) setSyslogConf(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Enabled bool   `json:"enabled"`
		Host    string `json:"host"`
		Port    int    `json:"port"`
		Proto   string `json:"proto"`
		Shares  bool   `json:"shares"`
		Name    string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<12)).Decode(&in); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	in.Host, in.Name = strings.TrimSpace(in.Host), strings.TrimSpace(in.Name)
	switch {
	case in.Host != "" && !validSyslogHost(in.Host):
		http.Error(w, "host: a name or an IP address (letters, digits, dot, dash)", http.StatusBadRequest)
		return
	case in.Enabled && in.Host == "":
		http.Error(w, "host: enter the name or address of the syslog host", http.StatusBadRequest)
		return
	case len(in.Name) > 64 || strings.Trim(strings.ToLower(in.Name), "abcdefghijklmnopqrstuvwxyz0123456789._-") != "":
		http.Error(w, "name: up to 64 letters, digits, dot, dash or underscore (empty: the IP address of the device)", http.StatusBadRequest)
		return
	case in.Port < 1 || in.Port > 65535:
		http.Error(w, "port: 1 to 65535", http.StatusBadRequest)
		return
	case in.Proto != "udp" && in.Proto != "tcp":
		http.Error(w, "protocol: udp or tcp", http.StatusBadRequest)
		return
	}
	var saved config.Syslog
	err := s.Cfg.Update(func(c *config.Config) {
		c.Syslog = config.Syslog{Enabled: in.Enabled, Host: in.Host, Port: in.Port, Proto: in.Proto, Shares: in.Shares, Name: in.Name}
		saved = c.Syslog
	})
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if s.Syslog != nil {
		s.Syslog.Configure(SyslogForward(saved))
	}
	if saved.Enabled {
		logs.Notify("remote syslog set") // a line through the system logger: it reaches the host if all works
	}
	writeJSON(w, map[string]bool{"ok": true})
}

// syslogSection is the part of the diagnostics page about the remote syslog host.
func (s *Server) syslogSection() system.Section {
	st := s.syslogStatus()
	text := "off"
	if st.State != "off" {
		text = "sending to " + st.Target + ": " + st.State + ", " + strconv.FormatUint(st.Sent, 10) + " lines sent, " + strconv.FormatUint(st.Dropped, 10) + " dropped"
		if !st.LastSent.IsZero() {
			text += ", last at " + st.LastSent.Format(time.RFC3339)
		}
		if st.LastError != "" {
			text += "\nlast error: " + st.LastError
		}
	}
	return system.Section{Title: "Remote syslog", Text: text}
}
