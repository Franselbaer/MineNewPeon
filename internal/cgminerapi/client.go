// Package cgminerapi spricht die JSON-API von cgminer, bfgminer und sgminer (Port 4028).
package cgminerapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"time"
)

type Client struct {
	Addr    string
	Timeout time.Duration
}

// Call sendet ein Kommando und liefert die Antwort als generische Struktur.
// Die Antwort endet mit einem NUL-Byte, der Server schließt danach die Verbindung.
func (c Client) Call(ctx context.Context, command string) (map[string]json.RawMessage, error) {
	to := c.Timeout
	if to == 0 {
		to = 5 * time.Second
	}
	d := net.Dialer{Timeout: to}
	conn, err := d.DialContext(ctx, "tcp", c.Addr)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(to))
	req, _ := json.Marshal(map[string]string{"command": command})
	if _, err := conn.Write(req); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	tmp := make([]byte, 4096)
	for {
		n, err := conn.Read(tmp)
		buf.Write(tmp[:n])
		if err != nil {
			break
		}
	}
	raw := bytes.TrimRight(buf.Bytes(), "\x00\n ")
	if len(raw) == 0 {
		return nil, fmt.Errorf("leere Antwort auf %q", command)
	}
	var out map[string]json.RawMessage
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("Antwort auf %q: %w", command, err)
	}
	return out, nil
}

// Rows liest eine Tabelle (z. B. "POOLS") als Liste von Objekten.
func Rows(resp map[string]json.RawMessage, key string) ([]map[string]any, error) {
	raw, ok := resp[key]
	if !ok {
		return nil, nil
	}
	var rows []map[string]any
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	return rows, nil
}

func Float(m map[string]any, keys ...string) float64 {
	for _, k := range keys {
		if v, ok := m[k].(float64); ok {
			return v
		}
	}
	return 0
}

func Str(m map[string]any, keys ...string) string {
	for _, k := range keys {
		if v, ok := m[k].(string); ok {
			return v
		}
	}
	return ""
}
