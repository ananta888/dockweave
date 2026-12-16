package rag

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// ValidateEndpointURL enforces HTTPS for remote endpoints; plain HTTP is only
// accepted for loopback endpoints or when explicitly allowed for local tests.
func ValidateEndpointURL(raw string, allowInsecureHTTP bool) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return errors.New("empty endpoint URL")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid endpoint URL: %w", err)
	}
	switch u.Scheme {
	case "https":
		if u.Host == "" {
			return errors.New("invalid endpoint URL: missing host")
		}
		return nil
	case "http":
		if u.Host == "" {
			return errors.New("invalid endpoint URL: missing host")
		}
		if allowInsecureHTTP || isLoopbackHost(u.Hostname()) {
			return nil
		}
		return fmt.Errorf("insecure endpoint URL %q: use https or set RAG_ALLOW_INSECURE_HTTP=true only for local tests", u.Host)
	case "unix":
		return nil
	default:
		return fmt.Errorf("unsupported endpoint URL scheme %q", u.Scheme)
	}
}

func isLoopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// NewHTTPClient builds an HTTP client with strict TLS verification (minimum
// TLS 1.2) and an optional custom CA file for private endpoints.
func NewHTTPClient(timeout time.Duration, caFile string, allowInsecureHTTP bool) (*http.Client, error) {
	if timeout <= 0 {
		timeout = 60 * time.Second
	}
	tlsCfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pem, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read TLS CA file: %w", err)
		}
		pool, err := x509.SystemCertPool()
		if err != nil || pool == nil {
			pool = x509.NewCertPool()
		}
		if !pool.AppendCertsFromPEM(pem) {
			return nil, errors.New("invalid TLS CA file: no certificates found")
		}
		tlsCfg.RootCAs = pool
	}
	tr := &http.Transport{
		TLSClientConfig:       tlsCfg,
		TLSHandshakeTimeout:   10 * time.Second,
		ResponseHeaderTimeout: timeout,
		IdleConnTimeout:       60 * time.Second,
	}
	if allowInsecureHTTP {
		// Still use normal TLS verification for https endpoints; this flag
		// only permits plain HTTP for explicitly configured test endpoints.
	}
	return &http.Client{Timeout: timeout, Transport: tr}, nil
}

// ReadSecretFile reads a secret file fail-closed: it must exist, be regular,
// and not be readable by group/other. Empty secrets are rejected.
func ReadSecretFile(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("secret file path is empty")
	}
	fi, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("secret file: %w", err)
	}
	if !fi.Mode().IsRegular() {
		return "", errors.New("secret file must be a regular file")
	}
	if fi.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("secret file %q has insecure permissions %o (want 0600)", path, fi.Mode().Perm())
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read secret file: %w", err)
	}
	v := strings.TrimSpace(string(b))
	if v == "" {
		return "", errors.New("secret file is empty")
	}
	return v, nil
}

// redactSecret removes a configured secret from error text.
func redactSecret(msg, secret string) string {
	if secret == "" {
		return msg
	}
	return strings.ReplaceAll(msg, secret, "[REDACTED]")
}
