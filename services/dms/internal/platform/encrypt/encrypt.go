// Package encrypt makes and uses the certificates for the connections between our programs
// (ADR-043). Browsers never see them.
package encrypt

import (
	"crypto/tls"
	"fmt"
	"net"
	"strings"
)

// Local tells whether a host is this computer. Only there a connection needs no encryption.
func Local(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || strings.HasSuffix(host, ".localhost") || ip != nil && ip.IsLoopback()
}

// Server reads a certificate with its key, both in one file.
func Server(path string) (*tls.Config, error) {
	c, err := tls.LoadX509KeyPair(path, path)
	if err != nil {
		return nil, fmt.Errorf("certificate: %w", err)
	}
	return &tls.Config{Certificates: []tls.Certificate{c}, MinVersion: tls.VersionTLS13}, nil
}
