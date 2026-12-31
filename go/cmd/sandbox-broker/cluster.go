package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"chatlite/internal/infrastructure/sandboxtransport"
)

type clusterListener struct {
	addr string
	tls  *tls.Config
}

func loadClusterListener(filename string) (*clusterListener, error) {
	if filename == "" {
		return nil, nil
	}
	f, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var cfg struct {
		Listen string                    `json:"listen"`
		TLS    sandboxtransport.TLSFiles `json:"tls"`
	}
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err := d.Decode(&cfg); err != nil {
		return nil, err
	}
	if d.Decode(new(any)) != io.EOF || cfg.Listen == "" {
		return nil, errors.New("invalid cluster listener configuration")
	}
	tlsConfig, err := cfg.TLS.ServerConfig()
	if err != nil {
		return nil, err
	}
	return &clusterListener{addr: cfg.Listen, tls: tlsConfig}, nil
}

func (c *clusterListener) serve(b *broker) error {
	ln, err := net.Listen("tcp", c.addr)
	if err != nil {
		return err
	}
	server := &http.Server{
		Handler:           b,
		TLSConfig:         c.tls,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       time.Minute,
	}
	log.Printf("sandbox broker listening with mTLS on %s", ln.Addr())
	go func() {
		if err := server.ServeTLS(ln, "", ""); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("sandbox cluster listener: %v", err)
		}
	}()
	return nil
}

type clusterProbe struct {
	Exists    bool `json:"exists"`
	Available bool `json:"available"`
}

func serveClusterProbe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, errJSON{Error: "method not allowed"})
		return
	}
	q, err := workerQuery(r, "id")
	id := q.Get("id")
	if err != nil || !jobIDPattern.MatchString(id) {
		writeJSON(w, http.StatusBadRequest, errJSON{Error: "invalid session request"})
		return
	}
	exists, err := probeSessionDir(id)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, errJSON{Error: "workspace storage unavailable"})
		return
	}
	sessions.mu.Lock()
	available := sessions.live < runningCap
	sessions.mu.Unlock()
	writeJSON(w, http.StatusOK, clusterProbe{Exists: exists, Available: available})
}

func probeSessionDir(id string) (bool, error) {
	info, err := os.Lstat(sessionRoot)
	if errors.Is(err, os.ErrNotExist) {
		// Sessions are provisioned lazily. The storage directory itself must
		// still be accessible; other filesystem errors are not placement misses.
		info, err = os.Stat(filepath.Dir(sessionRoot))
		if err == nil && info.IsDir() {
			return false, nil
		}
		return false, errJobsRoot
	}
	if err != nil || !info.IsDir() {
		return false, errJobsRoot
	}
	info, err = os.Lstat(filepath.Join(sessionRoot, id))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.IsDir() {
		return false, errJobsRoot
	}
	return true, nil
}

func workerQuery(r *http.Request, keys ...string) (url.Values, error) {
	if len(r.URL.RawQuery) > 16<<10 {
		return nil, errInvalid
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		return nil, errInvalid
	}
	for key, values := range q {
		if len(values) != 1 {
			return nil, errInvalid
		}
		allowed := false
		for _, k := range keys {
			if k == key {
				allowed = true
				break
			}
		}
		if !allowed {
			return nil, errInvalid
		}
	}
	return q, nil
}
