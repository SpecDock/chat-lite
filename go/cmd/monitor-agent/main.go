package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"net"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

type CPUStats struct {
	UsagePercent float64 `json:"usagePercent"`
	Cores        int     `json:"cores"`
	Load1        float64 `json:"load1"`
}

type MemoryStats struct {
	Total        uint64  `json:"total"`
	Used         uint64  `json:"used"`
	Available    uint64  `json:"available"`
	UsagePercent float64 `json:"usagePercent"`
	SwapTotal    uint64  `json:"swapTotal"`
	SwapUsed     uint64  `json:"swapUsed"`
}

type DiskStats struct {
	Total        uint64  `json:"total"`
	Used         uint64  `json:"used"`
	Available    uint64  `json:"available"`
	UsagePercent float64 `json:"usagePercent"`
}

type NetworkStats struct {
	Interface     string  `json:"interface"`
	RxBytesPerSec float64 `json:"rxBytesPerSec"`
	TxBytesPerSec float64 `json:"txBytesPerSec"`
	RxTotal       uint64  `json:"rxTotal"`
	TxTotal       uint64  `json:"txTotal"`
}

type SandboxStats struct {
	Running          int     `json:"running"`
	Stopped          int     `json:"stopped"`
	Abnormal         int     `json:"abnormal"`
	Total            int     `json:"total"`
	ConcurrencyLimit int     `json:"concurrencyLimit"`
	CPUPercent       float64 `json:"cpuPercent"`
	MemoryBytes      uint64  `json:"memoryBytes"`
}

type Snapshot struct {
	Name        string       `json:"name"`
	Hostname    string       `json:"hostname"`
	CollectedAt string       `json:"collectedAt"`
	CPU         CPUStats     `json:"cpu"`
	Memory      MemoryStats  `json:"memory"`
	Disk        DiskStats    `json:"disk"`
	Network     NetworkStats `json:"network"`
	Sandbox     SandboxStats `json:"sandbox"`
}

type cpuTimes struct {
	total uint64
	idle  uint64
}

type netCounter struct {
	rx uint64
	tx uint64
}

type sampler struct {
	nodeName string
	hostname string

	mu             sync.RWMutex
	snapshot       Snapshot
	prevCPU        cpuTimes
	prevNet        map[string]netCounter
	prevNetAt      time.Time
	docker         *dockerClient
	lastDocker     time.Time
	lastDockerSnap SandboxStats
}

func envOr(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

var sandboxConcurrencyLimit = 2

func round1(value float64) float64 {
	return math.Round(value*10) / 10
}

func main() {
	token := strings.TrimSpace(os.Getenv("MONITOR_TOKEN"))
	if token == "" {
		log.Fatal("MONITOR_TOKEN 未配置")
	}
	if raw := strings.TrimSpace(os.Getenv("SANDBOX_RUNNING_CAP")); raw != "" {
		if value, err := strconv.Atoi(raw); err == nil && value > 0 {
			sandboxConcurrencyLimit = value
		}
	}
	hostname, _ := os.Hostname()
	nodeName := envOr("MONITOR_NAME", hostname)
	listen := envOr("MONITOR_LISTEN", "127.0.0.1:9105")

	s := &sampler{
		nodeName: nodeName,
		hostname: hostname,
		prevNet:  map[string]netCounter{},
		docker:   newDockerClient(),
	}
	s.initialize()

	go s.loop()

	mux := http.NewServeMux()
	mux.HandleFunc("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		got := r.Header.Get("X-Monitor-Token")
		if len(got) != len(token) || subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(s.current())
	})
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"ok":true}`)
	})

	server := &http.Server{
		Addr:              listen,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
	}
	log.Printf("monitor agent %s listening on %s", nodeName, listen)
	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

func (s *sampler) initialize() {
	s.prevCPU = readCPUTimes()
	s.prevNetAt = time.Now()
	s.refreshNetworks()
	s.lastDockerSnap = s.collectSandbox()
	s.lastDocker = time.Now()
	// Short interval so the first snapshot already has meaningful rates.
	time.Sleep(250 * time.Millisecond)
	s.collectOnce()
}

func (s *sampler) loop() {
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		if time.Since(s.lastDocker) >= 5*time.Second {
			s.lastDockerSnap = s.collectSandbox()
			s.lastDocker = time.Now()
		}
		s.collectOnce()
	}
}

func (s *sampler) collectOnce() {
	cpu := s.collectCPU()
	mem := collectMemory()
	disk := collectDisk()
	netStats := s.collectNetwork()
	s.mu.Lock()
	snap := s.snapshot
	snap.Name = s.nodeName
	snap.Hostname = s.hostname
	snap.CollectedAt = time.Now().UTC().Format(time.RFC3339)
	snap.CPU = cpu
	snap.Memory = mem
	snap.Disk = disk
	snap.Network = netStats
	snap.Sandbox = s.lastDockerSnap
	s.snapshot = snap
	s.mu.Unlock()
}

func (s *sampler) current() Snapshot {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.snapshot
}

func readCPUTimes() cpuTimes {
	body, err := os.ReadFile("/proc/stat")
	if err != nil {
		return cpuTimes{}
	}
	line, _, _ := strings.Cut(string(body), "\n")
	fields := strings.Fields(line)
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuTimes{}
	}
	var total uint64
	values := make([]uint64, 0, len(fields)-1)
	for _, field := range fields[1:] {
		v, _ := strconv.ParseUint(field, 10, 64)
		values = append(values, v)
		total += v
	}
	idle := values[3]
	if len(values) > 4 {
		idle += values[4]
	}
	return cpuTimes{total: total, idle: idle}
}

func (s *sampler) collectCPU() CPUStats {
	prev := s.prevCPU
	cur := readCPUTimes()
	s.prevCPU = cur
	usage := 0.0
	if cur.total > prev.total {
		totalDelta := float64(cur.total - prev.total)
		idleDelta := float64(cur.idle - prev.idle)
		if totalDelta > 0 {
			usage = (1 - idleDelta/totalDelta) * 100
		}
	}
	if usage < 0 {
		usage = 0
	}
	if usage > 100 {
		usage = 100
	}
	load1 := 0.0
	if body, err := os.ReadFile("/proc/loadavg"); err == nil {
		if fields := strings.Fields(string(body)); len(fields) > 0 {
			load1, _ = strconv.ParseFloat(fields[0], 64)
		}
	}
	return CPUStats{UsagePercent: round1(usage), Cores: runtime.NumCPU(), Load1: round1(load1)}
}

func collectMemory() MemoryStats {
	values := map[string]uint64{}
	if body, err := os.ReadFile("/proc/meminfo"); err == nil {
		for _, line := range strings.Split(string(body), "\n") {
			key, rest, ok := strings.Cut(line, ":")
			if !ok {
				continue
			}
			fields := strings.Fields(rest)
			if len(fields) == 0 {
				continue
			}
			v, err := strconv.ParseUint(fields[0], 10, 64)
			if err == nil {
				values[key] = v * 1024
			}
		}
	}
	total := values["MemTotal"]
	available := values["MemAvailable"]
	if available > total {
		available = total
	}
	used := total - available
	pct := 0.0
	if total > 0 {
		pct = float64(used) / float64(total) * 100
	}
	swapTotal := values["SwapTotal"]
	swapFree := values["SwapFree"]
	swapUsed := uint64(0)
	if swapTotal > swapFree {
		swapUsed = swapTotal - swapFree
	}
	return MemoryStats{
		Total: total, Used: used, Available: available, UsagePercent: round1(pct),
		SwapTotal: swapTotal, SwapUsed: swapUsed,
	}
}

func parseProcNetDev() map[string]netCounter {
	out := map[string]netCounter{}
	body, err := os.ReadFile("/proc/net/dev")
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(body), "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" || name == "lo" {
			continue
		}
		fields := strings.Fields(rest)
		if len(fields) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(fields[0], 10, 64)
		tx, _ := strconv.ParseUint(fields[8], 10, 64)
		out[name] = netCounter{rx: rx, tx: tx}
	}
	return out
}

func defaultInterface() string {
	body, err := os.ReadFile("/proc/net/route")
	if err == nil {
		for i, line := range strings.Split(string(body), "\n") {
			if i == 0 {
				continue
			}
			fields := strings.Fields(line)
			if len(fields) >= 2 && fields[1] == "00000000" {
				return fields[0]
			}
		}
	}
	ifaces := parseProcNetDev()
	for _, candidate := range []string{"eth0", "ens33", "enp0s3"} {
		if _, ok := ifaces[candidate]; ok {
			return candidate
		}
	}
	for name := range ifaces {
		return name
	}
	return ""
}

func (s *sampler) refreshNetworks() {
	s.prevNet = parseProcNetDev()
	s.prevNetAt = time.Now()
}

func (s *sampler) collectNetwork() NetworkStats {
	now := time.Now()
	cur := parseProcNetDev()
	prev := s.prevNet
	elapsed := now.Sub(s.prevNetAt).Seconds()
	iface := defaultInterface()
	if iface == "" {
		iface = "eth0"
	}
	result := NetworkStats{Interface: iface}
	if c, ok := cur[iface]; ok {
		result.RxTotal = c.rx
		result.TxTotal = c.tx
		if p, ok := prev[iface]; ok && elapsed > 0.2 {
			if c.rx >= p.rx {
				result.RxBytesPerSec = round1(float64(c.rx-p.rx) / elapsed)
			}
			if c.tx >= p.tx {
				result.TxBytesPerSec = round1(float64(c.tx-p.tx) / elapsed)
			}
		}
	}
	s.prevNet = cur
	s.prevNetAt = now
	return result
}

// ---- Docker sandbox metrics ----

type dockerClient struct {
	http *http.Client
}

func newDockerClient() *dockerClient {
	transport := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, "unix", "/var/run/docker.sock")
		},
		MaxIdleConns:    4,
		IdleConnTimeout: 30 * time.Second,
	}
	return &dockerClient{http: &http.Client{Transport: transport, Timeout: 4 * time.Second}}
}

type dockerContainer struct {
	ID    string   `json:"Id"`
	Names []string `json:"Names"`
	State string   `json:"State"`
}

type dockerStats struct {
	CPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_usage"`
		OnlineCPUs  uint32 `json:"online_cpus"`
	} `json:"cpu_stats"`
	PreCPUStats struct {
		CPUUsage struct {
			TotalUsage uint64 `json:"total_usage"`
		} `json:"cpu_usage"`
		SystemUsage uint64 `json:"system_usage"`
	} `json:"precpu_stats"`
	MemoryStats struct {
		Usage uint64            `json:"usage"`
		Stats map[string]uint64 `json:"stats"`
	} `json:"memory_stats"`
}

func isSandboxContainer(names []string) bool {
	for _, raw := range names {
		name := strings.TrimPrefix(raw, "/")
		if strings.HasPrefix(name, "chatlite-sess-") || strings.HasPrefix(name, "chatlite-sandbox-") {
			return true
		}
	}
	return false
}

func (d *dockerClient) get(ctx context.Context, path string, out any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://docker/v1.41"+path, nil)
	if err != nil {
		return err
	}
	res, err := d.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode < 200 || res.StatusCode >= 300 {
		return fmt.Errorf("docker api %s: %s", path, res.Status)
	}
	return json.NewDecoder(io.LimitReader(res.Body, 4<<20)).Decode(out)
}

func (s *sampler) collectSandbox() SandboxStats {
	result := SandboxStats{ConcurrencyLimit: sandboxConcurrencyLimit}
	ctx, cancel := context.WithTimeout(context.Background(), 3500*time.Millisecond)
	defer cancel()
	var list []dockerContainer
	if err := s.docker.get(ctx, "/containers/json?all=1", &list); err != nil {
		return result
	}
	type runningRef struct{ id string }
	running := make([]runningRef, 0, 4)
	for _, item := range list {
		if !isSandboxContainer(item.Names) {
			continue
		}
		result.Total++
		switch item.State {
		case "running":
			result.Running++
			running = append(running, runningRef{id: item.ID})
		case "restarting", "dead", "removing", "paused":
			result.Abnormal++
		default:
			result.Stopped++
		}
	}
	if len(running) == 0 {
		return result
	}
	var mu sync.Mutex
	var totalCPU float64
	var totalMem uint64
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for _, ref := range running {
		wg.Add(1)
		go func(id string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			statsCtx, statsCancel := context.WithTimeout(ctx, 2*time.Second)
			defer statsCancel()
			var stats dockerStats
			if err := s.docker.get(statsCtx, "/containers/"+id+"/stats?stream=false", &stats); err != nil {
				return
			}
			online := stats.CPUStats.OnlineCPUs
			if online == 0 {
				online = uint32(runtime.NumCPU())
			}
			cpuDelta := float64(stats.CPUStats.CPUUsage.TotalUsage) - float64(stats.PreCPUStats.CPUUsage.TotalUsage)
			sysDelta := float64(stats.CPUStats.SystemUsage) - float64(stats.PreCPUStats.SystemUsage)
			cpuPct := 0.0
			if cpuDelta > 0 && sysDelta > 0 {
				cpuPct = cpuDelta / sysDelta * float64(online) * 100
			}
			mem := stats.MemoryStats.Usage
			inactive := stats.MemoryStats.Stats["total_inactive_file"]
			if inactive == 0 {
				inactive = stats.MemoryStats.Stats["inactive_file"]
			}
			if inactive == 0 {
				inactive = stats.MemoryStats.Stats["cache"]
			}
			if inactive < mem {
				mem -= inactive
			} else {
				mem = 0
			}
			mu.Lock()
			totalCPU += cpuPct
			totalMem += mem
			mu.Unlock()
		}(ref.id)
	}
	wg.Wait()
	result.CPUPercent = round1(totalCPU)
	result.MemoryBytes = totalMem
	return result
}
