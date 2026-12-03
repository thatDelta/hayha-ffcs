package main

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"
)

// vtopregcc.vit.ac.in serves only its leaf certificate and omits the Sectigo
// intermediate. Browsers paper over this by fetching the intermediate from the
// certificate's AIA URL; Go (and curl) don't, so every request fails with
// "x509: certificate signed by unknown authority".
//
// We do what browsers do: on a chain that's missing its intermediate, download
// it from the leaf's AIA "CA Issuers" URL, cache it, and verify the full chain
// against the system roots. Verification is NOT skipped — a forged leaf still
// fails, because the intermediate we fetch must itself chain to a system root.

var (
	aiaMu    sync.Mutex
	aiaCache = map[string]*x509.Certificate{}
)

func fetchAIA(url string) (*x509.Certificate, error) {
	aiaMu.Lock()
	if c, ok := aiaCache[url]; ok {
		aiaMu.Unlock()
		return c, nil
	}
	aiaMu.Unlock()

	hc := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: fallbackDial}}
	resp, err := hc.Get(url)
	if err != nil {
		return nil, fmt.Errorf("fetch intermediate cert: %w", err)
	}
	defer resp.Body.Close()
	der, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return nil, fmt.Errorf("parse intermediate cert: %w", err)
	}
	aiaMu.Lock()
	aiaCache[url] = cert
	aiaMu.Unlock()
	return cert, nil
}

func verifyWithAIA(cs tls.ConnectionState) error {
	if len(cs.PeerCertificates) == 0 {
		return errors.New("tls: no peer certificates")
	}
	leaf := cs.PeerCertificates[0]
	inter := x509.NewCertPool()
	for _, c := range cs.PeerCertificates[1:] {
		inter.AddCert(c)
	}
	opts := x509.VerifyOptions{DNSName: cs.ServerName, Intermediates: inter}
	if _, err := leaf.Verify(opts); err == nil {
		return nil
	}
	for _, u := range leaf.IssuingCertificateURL {
		c, err := fetchAIA(u)
		if err != nil {
			continue
		}
		inter.AddCert(c)
	}
	_, err := leaf.Verify(opts)
	return err
}

// newTransport is tuned for low-latency polling of a single host: keep-alive
// connections are reused so each poll costs one round trip, not a handshake.
func newTransport() *http.Transport {
	return &http.Transport{
		Proxy:       http.ProxyFromEnvironment,
		DialContext: fallbackDial,
		TLSClientConfig: &tls.Config{
			// Chain verification is done manually (with AIA completion) in
			// VerifyConnection; hostname + chain are still fully checked.
			InsecureSkipVerify: true,
			VerifyConnection:   verifyWithAIA,
			MinVersion:         tls.VersionTLS12,
		},
		ForceAttemptHTTP2:     true,
		MaxIdleConns:          8,
		MaxIdleConnsPerHost:   8,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   8 * time.Second,
		ResponseHeaderTimeout: 20 * time.Second,
	}
}
