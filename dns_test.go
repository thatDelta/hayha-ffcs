package main

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

// Live network check (HAYHA_NET=1): with the system resolver broken, the
// portal's login page must still load through the public-DNS fallback, and
// TLS must still verify the portal's certificate.
func TestDNSFallbackLive(t *testing.T) {
	if os.Getenv("HAYHA_NET") == "" {
		t.Skip("set HAYHA_NET=1 to run against the live portal")
	}
	saved := baseDialer.Resolver
	baseDialer.Resolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("simulated: no DNS")
	}}
	defer func() { baseDialer.Resolver = saved }()
	var used string
	dnsLog = func(f string, a ...any) { used = f }
	defer func() { dnsLog = func(string, ...any) {} }()

	hc := &http.Client{Transport: newTransport(), Timeout: 20 * time.Second}
	resp, err := hc.Get("https://vtopregcc.vit.ac.in/AddDrop/")
	if err != nil {
		t.Fatalf("login page through fallback: %v", err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if used == "" || !strings.Contains(string(b), "captcha") {
		t.Fatalf("fallback used=%q, page has captcha=%v (status %d)", used, strings.Contains(string(b), "captcha"), resp.StatusCode)
	}
	t.Logf("ok: %d bytes via %v", len(b), dnsCache)
}
