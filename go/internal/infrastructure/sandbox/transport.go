package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"chatlite/internal/infrastructure/sandboxtransport"
)

const clientConfigPath = "/etc/chat-lite/sandbox-client.json"

type clientConfig struct {
	URL string                    `json:"url"`
	TLS sandboxtransport.TLSFiles `json:"tls"`
}

type brokerClient struct {
	client *http.Client
	origin url.URL
}

var sandboxClient = sync.OnceValues(func() (*brokerClient, error) {
	return loadBrokerClient(clientConfigPath)
})

func loadBrokerClient(configPath string) (*brokerClient, error) {
	dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
	protocols := new(http.Protocols)
	protocols.SetHTTP1(true)
	transport := &http.Transport{
		// Do not use DefaultTransport: it honors proxy environment variables.
		Protocols:              protocols,
		DialContext:            dialer.DialContext,
		TLSHandshakeTimeout:    10 * time.Second,
		MaxIdleConns:           32,
		MaxIdleConnsPerHost:    32,
		IdleConnTimeout:        90 * time.Second,
		DisableCompression:     true,
		MaxResponseHeaderBytes: 1 << 20,
	}
	client := &http.Client{
		Transport: transport,
		Timeout:   340 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	if _, err := os.Lstat(configPath); errors.Is(err, os.ErrNotExist) {
		transport.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return dialer.DialContext(ctx, "unix", SocketPath)
		}
		return &brokerClient{client: client, origin: url.URL{Scheme: "http", Host: "localhost"}}, nil
	} else if err != nil {
		return nil, fmt.Errorf("读取沙箱客户端配置：%w", err)
	}

	config, err := readClientConfig(configPath)
	if err != nil {
		return nil, fmt.Errorf("读取沙箱客户端配置：%w", err)
	}
	origin, err := parseBrokerOrigin(config.URL)
	if err != nil {
		return nil, err
	}
	tlsConfig, err := config.TLS.ClientConfig()
	if err != nil {
		return nil, fmt.Errorf("加载沙箱客户端 TLS 配置：%w", err)
	}
	transport.TLSClientConfig = tlsConfig
	return &brokerClient{client: client, origin: origin}, nil
}

func readClientConfig(configPath string) (clientConfig, error) {
	var config clientConfig
	info, err := os.Stat(configPath)
	if err != nil {
		return config, err
	}
	const maxConfigSize = 64 << 10
	if !info.Mode().IsRegular() || info.Size() > maxConfigSize {
		return config, errors.New("配置必须是大小不超过 64 KiB 的普通文件")
	}
	f, err := os.Open(configPath)
	if err != nil {
		return config, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxConfigSize+1))
	if err != nil {
		return config, err
	}
	if len(data) > maxConfigSize {
		return config, errors.New("配置超过 64 KiB")
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(&config); err != nil {
		return config, err
	}
	if d.Decode(new(json.RawMessage)) != io.EOF {
		return config, errors.New("配置必须只包含一个 JSON 对象")
	}
	return config, nil
}

func parseBrokerOrigin(raw string) (url.URL, error) {
	u, err := url.Parse(raw)
	invalid := errors.New("沙箱客户端 URL 必须为 HTTPS origin（不可包含账户、路径、参数或片段）")
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Opaque != "" || u.User != nil ||
		(u.Path != "" && u.Path != "/") || u.RawPath != "" || u.ForceQuery || u.RawQuery != "" || strings.Contains(raw, "#") {
		return url.URL{}, invalid
	}
	if port := u.Port(); port != "" || strings.HasSuffix(u.Host, ":") {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return url.URL{}, invalid
		}
	}
	return url.URL{Scheme: u.Scheme, Host: u.Host}, nil
}

func (b *brokerClient) post(ctx context.Context, path string, query url.Values, body []byte, contentType string) (*http.Response, error) {
	u := b.origin
	u.Path = path
	u.RawQuery = query.Encode()
	var reader io.Reader
	if contentType != "" {
		if len(body) == 0 {
			// A non-NoBody reader also makes an empty write non-replayable.
			reader = io.NopCloser(bytes.NewReader(body))
		} else {
			reader = bytes.NewReader(body)
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.String(), reader)
	if err != nil {
		return nil, err
	}
	// Do not permit net/http to replay a mutation even on a stale connection.
	req.GetBody = nil
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return b.client.Do(req)
}

func readBoundedResponse(body io.Reader, limit int64) ([]byte, error) {
	raw, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("沙箱响应超过大小限制")
	}
	return raw, nil
}
