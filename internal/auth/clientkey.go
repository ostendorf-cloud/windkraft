// SPDX-License-Identifier: Elastic-2.0

package auth

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
)

// ClientKey names the client of a request. An IPv6 address counts by its /64
// network, because one host owns a whole network of them. The header of a
// trusted proxy wins when it is configured and holds an address: the last
// line and its last entry count, which is the one the proxy added. The header
// is only safe when the server is reachable through that proxy alone.
func ClientKey(r *http.Request, header string) string {
	if values := r.Header.Values(header); header != "" && len(values) > 0 {
		v := values[len(values)-1]
		if i := strings.LastIndex(v, ","); i >= 0 {
			v = v[i+1:]
		}
		if addr, err := netip.ParseAddr(strings.TrimSpace(v)); err == nil {
			return networkOf(addr)
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if addr, err := netip.ParseAddr(host); err == nil {
		return networkOf(addr)
	}
	return host
}

func networkOf(addr netip.Addr) string {
	addr = addr.Unmap()
	if addr.Is6() {
		if p, err := addr.Prefix(64); err == nil {
			return p.String()
		}
	}
	return addr.String()
}
