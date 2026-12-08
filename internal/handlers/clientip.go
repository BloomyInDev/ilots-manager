package handlers

import (
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// remoteIP is the client address without its port.
func remoteIP(r *http.Request) string {
	if host, _, err := net.SplitHostPort(r.RemoteAddr); err == nil {
		return host
	}
	return r.RemoteAddr
}

// clientIP replaces RemoteAddr with the address that reached the first trusted proxy. It reads
// X-Forwarded-For from the right and stops at the first untrusted hop, since anything left of it
// was written by the client.
func clientIP(trusted []netip.Prefix) func(http.Handler) http.Handler {
	isTrusted := func(ip netip.Addr) bool {
		return slices.ContainsFunc(trusted, func(p netip.Prefix) bool { return p.Contains(ip.Unmap()) })
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			peer, err := netip.ParseAddrPort(r.RemoteAddr)
			if err != nil || !isTrusted(peer.Addr()) {
				next.ServeHTTP(w, r)
				return
			}
			hops := strings.Split(strings.Join(r.Header.Values("X-Forwarded-For"), ","), ",")
			for i := len(hops) - 1; i >= 0; i-- {
				ip, err := netip.ParseAddr(strings.TrimSpace(hops[i]))
				if err != nil {
					break
				}
				if !isTrusted(ip) || i == 0 {
					r.RemoteAddr = net.JoinHostPort(ip.Unmap().String(), "0")
					break
				}
			}
			next.ServeHTTP(w, r)
		})
	}
}
