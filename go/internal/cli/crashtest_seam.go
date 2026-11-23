//go:build crashtest

package cli

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"time"

	"oxi2ohip/internal/license"
)

// CrashTestSetup prepares a crashtest child process (internal/crashtest): the licence gate is
// open and every OHIP call is dialled to the fake server at addr, trusting its certificate
// (PEM), whatever host the .env names. The .env names a UAT-shaped host that never resolves, so
// the harness needs no production switch and can never reach a real OPERA Cloud. The post clones this transport with its pool of
// workers + 4 kept connections (poolTransport, phase 32j), as it does Go's default one. Only
// in a build with the tag crashtest.
func CrashTestSetup(caPEM []byte, addr string) error {
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(caPEM) {
		return errors.New("crashtest: no certificate in the PEM")
	}
	LicenceGate = func(string) (license.Status, func(), error) { return license.Status{}, func() {}, nil }
	newHTTPClient = func() *http.Client {
		dialer := &net.Dialer{Timeout: 5 * time.Second}
		return &http.Client{Timeout: 60 * time.Second, Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
				return dialer.DialContext(ctx, network, addr)
			},
			// httptest's certificate is made for example.com and 127.0.0.1.
			TLSClientConfig: &tls.Config{RootCAs: pool, ServerName: "example.com"},
		}}
	}
	return nil
}
