package web

import (
	"net"
	"net/http"
	"strings"
)

// RedirectHandler leitet jede Anfrage per 308 auf HTTPS um, mit dem Host der Anfrage und dem Port aus tlsAddr.
func RedirectHandler(tlsAddr string) http.Handler {
	_, port, err := net.SplitHostPort(tlsAddr)
	if err != nil || port == "443" {
		port = ""
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		host = strings.Trim(host, "[]")
		if host == "" {
			http.Error(w, "Host fehlt", http.StatusBadRequest)
			return
		}
		target := host
		if port != "" {
			target = net.JoinHostPort(host, port)
		} else if strings.Contains(host, ":") {
			target = "[" + host + "]"
		}
		http.Redirect(w, r, "https://"+target+r.URL.RequestURI(), http.StatusPermanentRedirect)
	})
}
