package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	maxSessionBody   = 2 << 20
	maxWorkspaceBody = 100 << 20
	probeTimeout     = 2 * time.Second
	requestTimeout   = 335 * time.Second
)

type gateway struct {
	transport http.RoundTripper
	workers   [2]worker
	owners    *ownership
	discovery chan struct{} // Known owners never take this gate.
	next      int           // Only accessed while holding the discovery gate.
}

type routeFailure struct {
	status  int
	message string
}

func (g *gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var workspace bool
	switch r.URL.Path {
	case "/session/ensure", "/session/bash", "/session/status", "/session/touch", "/session/read", "/session/delete", "/session/exec":
	case "/workspace/stat", "/workspace/list", "/workspace/read", "/workspace/write":
		workspace = true
	default:
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if r.URL.RawPath != "" || r.URL.IsAbs() || r.URL.Opaque != "" {
		writeError(w, http.StatusNotFound, "not found")
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), requestTimeout)
	defer cancel()

	var id, query, contentType string
	var body io.ReadCloser
	var length int64
	if workspace {
		values, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(values["id"]) != 1 || !validID.MatchString(values.Get("id")) {
			writeError(w, http.StatusBadRequest, "invalid workspace id query")
			return
		}
		if r.ContentLength > maxWorkspaceBody {
			writeError(w, http.StatusRequestEntityTooLarge, "workspace request too large")
			return
		}
		id, query = values.Get("id"), values.Encode()
		body = http.MaxBytesReader(w, r.Body, maxWorkspaceBody)
		if r.Body == http.NoBody {
			body = http.NoBody
		}
		length, contentType = r.ContentLength, r.Header.Get("Content-Type")
	} else {
		if r.URL.RawQuery != "" || r.URL.ForceQuery {
			writeError(w, http.StatusBadRequest, "unexpected session query")
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxSessionBody))
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "session request too large")
			return
		}
		if err == nil {
			id = sessionID(raw)
		}
		if id == "" {
			writeError(w, http.StatusBadRequest, "invalid session request")
			return
		}
		body, length, contentType = io.NopCloser(bytes.NewReader(raw)), int64(len(raw)), "application/json"
	}

	owner, failure := g.resolve(ctx, id, r.URL.Path == "/session/ensure")
	if r.Context().Err() != nil {
		return
	}
	if failure != nil {
		writeError(w, failure.status, failure.message)
		return
	}
	if owner == nil {
		switch r.URL.Path {
		case "/session/status":
			writeJSON(w, http.StatusOK, `{"alive":false}`)
		case "/session/delete":
			writeJSON(w, http.StatusOK, `{}`)
		default:
			writeError(w, http.StatusConflict, "sandbox session has no owner; ensure it first")
		}
		return
	}
	g.forward(ctx, w, r, owner, query, body, length, contentType)
}

// Scan the original JSON object and forward it unchanged. Any second spelling
// of id (including case-insensitive aliases accepted by encoding/json on the
// worker) is rejected before it can be interpreted differently downstream.
func sessionID(raw []byte) string {
	dec := json.NewDecoder(bytes.NewReader(raw))
	if token, err := dec.Token(); err != nil || token != json.Delim('{') {
		return ""
	}
	var id string
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return ""
		}
		if strings.EqualFold(key, "id") {
			if key != "id" || id != "" || dec.Decode(&id) != nil || !validID.MatchString(id) {
				return ""
			}
		} else if dec.Decode(new(json.RawMessage)) != nil {
			return ""
		}
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') || dec.Decode(new(json.RawMessage)) != io.EOF {
		return ""
	}
	return id
}

func (g *gateway) resolve(ctx context.Context, id string, ensure bool) (*worker, *routeFailure) {
	if owner, failure := g.findOwner(ctx, id); owner != nil || failure != nil {
		return owner, failure
	}
	select {
	case g.discovery <- struct{}{}:
		defer func() { <-g.discovery }()
	case <-ctx.Done():
		return nil, workerFailure(ctx.Err())
	}
	if owner, failure := g.findOwner(ctx, id); owner != nil || failure != nil {
		return owner, failure
	}
	probes, err := g.probeBoth(ctx, id)
	if err != nil {
		return nil, workerFailure(err)
	}
	var index int
	switch {
	case probes[0].exists && probes[1].exists:
		return nil, &routeFailure{http.StatusConflict, "sandbox session exists on more than one worker"}
	case probes[0].exists:
		index = 0
	case probes[1].exists:
		index = 1
	case !ensure:
		return nil, nil
	default:
		index = g.next
		if !probes[index].available {
			index = 1 - index
			if !probes[index].available {
				return nil, &routeFailure{http.StatusServiceUnavailable, "sandbox workers are full"}
			}
		}
		g.next = 1 - index
	}
	if err := ctx.Err(); err != nil {
		return nil, workerFailure(err)
	}
	stored, err := g.owners.bind(ctx, id, g.workers[index].id)
	if err != nil {
		return nil, storageFailure(err)
	}
	return g.configuredOwner(stored)
}

func (g *gateway) findOwner(ctx context.Context, id string) (*worker, *routeFailure) {
	stored, found, err := g.owners.lookup(ctx, id)
	if err != nil {
		return nil, storageFailure(err)
	}
	if !found {
		return nil, nil
	}
	return g.configuredOwner(stored)
}

func (g *gateway) configuredOwner(stored string) (*worker, *routeFailure) {
	for i := range g.workers {
		if g.workers[i].id == stored {
			return &g.workers[i], nil
		}
	}
	return nil, &routeFailure{http.StatusBadGateway, "sandbox session owner is not configured"}
}

type probe struct {
	exists    bool
	available bool
}

func (g *gateway) probeBoth(ctx context.Context, id string) ([2]probe, error) {
	ctx, cancel := context.WithTimeout(ctx, probeTimeout)
	defer cancel()
	type result struct {
		index int
		probe probe
		err   error
	}
	results := make(chan result, len(g.workers))
	query := url.Values{"id": {id}}.Encode()
	for i, worker := range g.workers {
		go func() {
			p, err := g.probeWorker(ctx, worker, query)
			results <- result{i, p, err}
		}()
	}
	var probes [2]probe
	for range g.workers {
		select {
		case r := <-results:
			if r.err != nil {
				return probes, r.err
			}
			probes[r.index] = r.probe
		case <-ctx.Done():
			return probes, ctx.Err()
		}
	}
	return probes, ctx.Err()
}

func (g *gateway) probeWorker(ctx context.Context, worker worker, query string) (probe, error) {
	target := worker.origin
	target.Path, target.RawQuery = "/cluster/probe", query
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return probe{}, err
	}
	res, err := g.transport.RoundTrip(req)
	if err != nil {
		return probe{}, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK || !hasDelimitedBody(res) {
		return probe{}, errors.New("invalid worker probe response")
	}
	const maxProbeBody = 1024
	raw, err := io.ReadAll(io.LimitReader(res.Body, maxProbeBody+1))
	if err != nil {
		return probe{}, err
	}
	var wire struct {
		Exists    *bool `json:"exists"`
		Available *bool `json:"available"`
	}
	if len(raw) > maxProbeBody || json.Unmarshal(raw, &wire) != nil || wire.Exists == nil || wire.Available == nil {
		return probe{}, errors.New("invalid worker probe response")
	}
	return probe{*wire.Exists, *wire.Available}, nil
}

func (g *gateway) forward(ctx context.Context, w http.ResponseWriter, inbound *http.Request, owner *worker, query string, body io.ReadCloser, length int64, contentType string) {
	target := owner.origin
	target.Path, target.RawQuery = inbound.URL.Path, query
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, target.String(), body)
	if err != nil {
		writeError(w, http.StatusBadGateway, "invalid worker request")
		return
	}
	req.ContentLength = length
	// Start from an empty header map; in particular no client-supplied
	// authorization, forwarding, or idempotency/retry headers are copied.
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	// RoundTrip neither redirects nor replays the POST (no GetBody, HTTP/1.1
	// only, fresh connections). The incoming cancellation reaches the worker.
	res, err := g.transport.RoundTrip(req)
	if err != nil {
		if inbound.Context().Err() != nil {
			return
		}
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "workspace request too large")
			return
		}
		failure := workerFailure(err)
		writeError(w, failure.status, failure.message)
		return
	}
	defer res.Body.Close()
	// Close-delimited bodies have no integrity check for truncation. Worker
	// HTTP/1.1 responses with a body must have a length or chunk framing.
	if !hasDelimitedBody(res) || res.StatusCode < 200 {
		writeError(w, http.StatusBadGateway, "invalid worker response framing")
		return
	}
	for _, key := range []string{"Content-Type", "Content-Encoding", "Content-Disposition", "Content-Length", "Location", "Retry-After", "Allow"} {
		for _, value := range res.Header.Values(key) {
			w.Header().Add(key, value)
		}
	}
	w.WriteHeader(res.StatusCode)
	n, err := io.Copy(w, res.Body)
	if err != nil || (res.ContentLength >= 0 && n != res.ContentLength && res.StatusCode != http.StatusNotModified) {
		// Headers may already be on the wire. Abort instead of sending a valid
		// chunk terminator or otherwise making a partial body appear successful.
		panic(http.ErrAbortHandler)
	}
}

func hasDelimitedBody(res *http.Response) bool {
	return res.ContentLength >= 0 || len(res.TransferEncoding) != 0 ||
		res.StatusCode == http.StatusNoContent || res.StatusCode == http.StatusNotModified
}

func workerFailure(err error) *routeFailure {
	var timeout net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &timeout) && timeout.Timeout()) {
		return &routeFailure{http.StatusGatewayTimeout, "sandbox worker request timed out"}
	}
	return &routeFailure{http.StatusBadGateway, "sandbox worker unavailable"}
}

func storageFailure(err error) *routeFailure {
	log.Printf("sandbox gateway ownership storage: %v", err)
	return &routeFailure{http.StatusBadGateway, "sandbox ownership storage unavailable"}
}

func writeError(w http.ResponseWriter, status int, message string) {
	raw, _ := json.Marshal(struct {
		Error string `json:"error"`
	}{message})
	writeJSON(w, status, string(raw))
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body+"\n")
}
