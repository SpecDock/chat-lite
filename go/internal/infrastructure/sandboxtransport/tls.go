package sandboxtransport

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"os"
	"strings"
)

// TLSFiles identifies the trusted CA bundle and this peer's certificate/key pair.
type TLSFiles struct {
	CA   string `json:"ca"`
	Cert string `json:"cert"`
	Key  string `json:"key"`
}

// ServerConfig requires a client certificate signed by the configured CA.
func (f TLSFiles) ServerConfig() (*tls.Config, error) {
	cert, ca, err := f.load()
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		ClientAuth:   tls.RequireAndVerifyClientCert,
		ClientCAs:    ca,
	}, nil
}

// ClientConfig trusts only the configured CA. The caller must supply the peer's
// hostname, either via the HTTPS URL with net/http or via tls.Config.ServerName.
func (f TLSFiles) ClientConfig() (*tls.Config, error) {
	cert, ca, err := f.load()
	if err != nil {
		return nil, err
	}
	return &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		RootCAs:      ca,
	}, nil
}

func (f TLSFiles) load() (tls.Certificate, *x509.CertPool, error) {
	if strings.TrimSpace(f.CA) == "" || strings.TrimSpace(f.Cert) == "" || strings.TrimSpace(f.Key) == "" {
		return tls.Certificate{}, nil, errors.New("TLS requires ca, cert and key paths")
	}
	cert, err := tls.LoadX509KeyPair(f.Cert, f.Key)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("load TLS certificate/key: %w", err)
	}
	pem, err := os.ReadFile(f.CA)
	if err != nil {
		return tls.Certificate{}, nil, fmt.Errorf("load TLS CA: %w", err)
	}
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(pem) {
		return tls.Certificate{}, nil, errors.New("TLS CA bundle contains no valid certificates")
	}
	return cert, ca, nil
}
