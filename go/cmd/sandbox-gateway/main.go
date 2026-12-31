package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"chatlite/internal/infrastructure/sandboxtransport"
)

var validID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

type config struct {
	Listen      string                    `json:"listen"`
	TLS         sandboxtransport.TLSFiles `json:"tls"`
	WorkerTLS   sandboxtransport.TLSFiles `json:"workerTLS"`
	DatabaseURL string                    `json:"databaseURL"`
	Workers     []workerConfig            `json:"workers"`
}

type workerConfig struct {
	ID  string `json:"id"`
	URL string `json:"url"`
}

type worker struct {
	id     string
	origin url.URL
}

func main() {
	path := flag.String("config", "", "required JSON config file")
	healthcheck := flag.Bool("healthcheck", false, "check the local listener without starting a server")
	flag.Parse()
	if strings.TrimSpace(*path) == "" || flag.NArg() != 0 {
		log.Fatal("usage: sandbox-gateway -config <file>")
	}
	if *healthcheck {
		cfg, _, err := loadConfig(*path)
		if err != nil {
			log.Fatal(err)
		}
		conn, err := net.DialTimeout("tcp", cfg.Listen, time.Second)
		if err != nil {
			log.Fatal("sandbox gateway listener unavailable")
		}
		_ = conn.Close()
		return
	}
	if err := run(*path); err != nil {
		log.Fatal(err)
	}
}

func run(path string) error {
	cfg, workers, err := loadConfig(path)
	if err != nil {
		return err
	}
	serverTLS, err := cfg.TLS.ServerConfig()
	if err != nil {
		return fmt.Errorf("tls: %w", err)
	}
	workerTLS, err := cfg.WorkerTLS.ClientConfig()
	if err != nil {
		return fmt.Errorf("workerTLS: %w", err)
	}
	owners, err := openOwners(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer owners.pool.Close()
	transport := &http.Transport{
		DialContext:            (&net.Dialer{Timeout: 2 * time.Second}).DialContext,
		TLSClientConfig:        workerTLS,
		TLSHandshakeTimeout:    4 * time.Second,
		ResponseHeaderTimeout:  330 * time.Second,
		MaxResponseHeaderBytes: 64 << 10,
		// Explicit HTTP/1.1 and a fresh connection for each request avoid all
		// transport-level replay, including HTTP/2 refused-stream retries.
		Protocols:          http1Only(),
		DisableKeepAlives:  true,
		DisableCompression: true,
	}
	server := &http.Server{
		Addr:              cfg.Listen,
		TLSConfig:         serverTLS,
		Protocols:         http1Only(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       90 * time.Second,
		WriteTimeout:      350 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    64 << 10,
		Handler: &gateway{
			transport: transport,
			workers:   workers,
			owners:    owners,
			discovery: make(chan struct{}, 1),
		},
	}
	return server.ListenAndServeTLS("", "")
}

func http1Only() *http.Protocols {
	p := new(http.Protocols)
	p.SetHTTP1(true)
	return p
}

func loadConfig(path string) (config, [2]worker, error) {
	var cfg config
	var workers [2]worker
	f, err := os.Open(path)
	if err != nil {
		return cfg, workers, fmt.Errorf("open config: %w", err)
	}
	defer f.Close()
	dec := json.NewDecoder(f)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, workers, errors.New("decode config: invalid JSON or config fields")
	}
	if dec.Decode(new(json.RawMessage)) != io.EOF {
		return cfg, workers, errors.New("invalid config suffix")
	}
	if strings.TrimSpace(cfg.Listen) == "" || strings.TrimSpace(cfg.DatabaseURL) == "" || len(cfg.Workers) != len(workers) {
		return cfg, workers, errors.New("config requires listen, databaseURL, and exactly two workers")
	}
	for i, entry := range cfg.Workers {
		if !validID.MatchString(entry.ID) || (i > 0 && entry.ID == workers[0].id) {
			return cfg, workers, errors.New("worker IDs must be unique and match [A-Za-z0-9_-]{1,80}")
		}
		origin, err := workerOrigin(entry.URL)
		if err != nil {
			return cfg, workers, fmt.Errorf("worker %q: %w", entry.ID, err)
		}
		if i > 0 && strings.EqualFold(origin.Host, workers[0].origin.Host) {
			return cfg, workers, errors.New("workers must have distinct origins")
		}
		workers[i] = worker{id: entry.ID, origin: origin}
	}
	return cfg, workers, nil
}

func workerOrigin(raw string) (url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || strings.ContainsAny(raw, "?#") || u.Scheme != "https" || u.Hostname() == "" ||
		u.User != nil || u.Path != "" || u.Opaque != "" || strings.Contains(u.Hostname(), "%") {
		return url.URL{}, errors.New("URL must be an HTTPS origin with no credentials, path, query or fragment")
	}
	port := u.Port()
	if port == "" {
		if strings.HasSuffix(u.Host, ":") {
			return url.URL{}, errors.New("invalid HTTPS port")
		}
		port = "443"
	}
	n, err := strconv.ParseUint(port, 10, 16)
	if err != nil || n == 0 {
		return url.URL{}, errors.New("invalid HTTPS port")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if strings.HasPrefix(u.Host, "[") != strings.Contains(host, ":") {
		return url.URL{}, errors.New("invalid HTTPS hostname")
	}
	if ip := net.ParseIP(host); ip != nil {
		host = ip.String()
	} else if !validDNSName(host) {
		return url.URL{}, errors.New("invalid HTTPS hostname")
	}
	return url.URL{Scheme: "https", Host: net.JoinHostPort(host, strconv.FormatUint(n, 10))}, nil
}

func validDNSName(name string) bool {
	if name == "" || len(name) > 253 {
		return false
	}
	for _, label := range strings.Split(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}
