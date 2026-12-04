package vtop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Some networks (and some Windows DNS setups) can't resolve
// vtopregcc.vit.ac.in even though the portal is reachable: "lookup ...: no
// such host". When the system lookup fails, the tool asks public DNS itself
// (DNS-over-HTTPS to 1.1.1.1 / 8.8.8.8 by IP, then plain DNS to the same
// servers) and connects to that address. TLS still checks the portal's
// certificate for vtopregcc.vit.ac.in, so a wrong address can't pass.
// --ip (or VTOP_IP) skips the lookup entirely.

var (
	hostIPOverride string // from --ip / VTOP_IP

	dnsCacheMu sync.Mutex
	dnsCache   = map[string][]string{}

	dnsLog = func(string, ...any) {}
)

var baseDialer = &net.Dialer{Timeout: 8 * time.Second, KeepAlive: 30 * time.Second}

// fallbackDial dials normally; on a DNS failure it resolves through public
// DNS and dials the returned addresses.
func fallbackDial(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return baseDialer.DialContext(ctx, network, addr)
	}
	if hostIPOverride != "" && strings.EqualFold(host, "vtopregcc.vit.ac.in") {
		return baseDialer.DialContext(ctx, network, net.JoinHostPort(hostIPOverride, port))
	}
	conn, err := baseDialer.DialContext(ctx, network, addr)
	var dnsErr *net.DNSError
	if err == nil || !errors.As(err, &dnsErr) || net.ParseIP(host) != nil {
		return conn, err
	}
	ips := publicLookup(ctx, host)
	if len(ips) == 0 {
		return nil, fmt.Errorf("%w (public DNS couldn't find it either; try --ip)", err)
	}
	dnsLog("system DNS can't resolve %s; using %s from public DNS", host, ips[0])
	var last error
	for _, ip := range ips {
		c, e := baseDialer.DialContext(ctx, network, net.JoinHostPort(ip, port))
		if e == nil {
			return c, nil
		}
		last = e
	}
	return nil, last
}

func publicLookup(ctx context.Context, host string) []string {
	dnsCacheMu.Lock()
	if ips, ok := dnsCache[host]; ok {
		dnsCacheMu.Unlock()
		return ips
	}
	dnsCacheMu.Unlock()
	ips := dohLookup(ctx, host)
	if len(ips) == 0 {
		ips = udpLookup(ctx, host)
	}
	if len(ips) > 0 {
		dnsCacheMu.Lock()
		dnsCache[host] = ips
		dnsCacheMu.Unlock()
	}
	return ips
}

// dohLookup: JSON DNS-over-HTTPS, addressed by IP so it needs no DNS itself
// (both certificates cover their IP addresses).
func dohLookup(ctx context.Context, host string) []string {
	hc := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment}}
	for _, u := range []string{
		"https://1.1.1.1/dns-query?type=A&name=" + host,
		"https://8.8.8.8/resolve?type=A&name=" + host,
	} {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		req.Header.Set("Accept", "application/dns-json")
		resp, err := hc.Do(req)
		if err != nil {
			continue
		}
		var out struct {
			Answer []struct {
				Type int    `json:"type"`
				Data string `json:"data"`
			}
		}
		err = json.NewDecoder(resp.Body).Decode(&out)
		resp.Body.Close()
		if err != nil {
			continue
		}
		var ips []string
		for _, a := range out.Answer {
			if a.Type == 1 && net.ParseIP(a.Data) != nil {
				ips = append(ips, a.Data)
			}
		}
		if len(ips) > 0 {
			return ips
		}
	}
	return nil
}

// udpLookup asks 1.1.1.1 / 8.8.8.8 directly over port 53.
func udpLookup(ctx context.Context, host string) []string {
	for _, server := range []string{"1.1.1.1:53", "8.8.8.8:53"} {
		r := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, network, server)
		}}
		c, cancel := context.WithTimeout(ctx, 4*time.Second)
		ips, err := r.LookupHost(c, host)
		cancel()
		if err == nil && len(ips) > 0 {
			return ips
		}
	}
	return nil
}
