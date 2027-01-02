package config

import (
	"bytes"
	"os"
	"strings"

	"gopkg.in/yaml.v3"
)

type File struct {
	Server    Server    `yaml:"server"`
	Postgres  Postgres  `yaml:"postgres"`
	Redis     Redis     `yaml:"redis"`
	LLM       LLM       `yaml:"llm"`
	Embedding Embedding `yaml:"embedding"`
	Tavily    Tavily    `yaml:"tavily"`
	SMTP      SMTP      `yaml:"smtp"`
	TextImage Vendor    `yaml:"text_image"`
	ImageEdit Vendor    `yaml:"image_edit"`
	OCR       Vendor    `yaml:"ocr"`
	Agent     Agent     `yaml:"agent"`
	RAG       RAG       `yaml:"rag"`
	MinIO     MinIO     `yaml:"minio"`
	Skills    Skills    `yaml:"skills"`
	Monitor   Monitor   `yaml:"monitor"`
}

type Skills struct {
	GitHubToken string `yaml:"github_token"`
	GitHubQuery string `yaml:"github_query"`
}

type MonitorNode struct {
	ID   string `yaml:"id"`
	Name string `yaml:"name"`
	URL  string `yaml:"url"`
}

type Monitor struct {
	Token string        `yaml:"token"`
	Nodes []MonitorNode `yaml:"nodes"`
}

type Server struct {
	Port              string `yaml:"port"`
	Origin            string `yaml:"origin"`
	NodeEnv           string `yaml:"node_env"`
	Production        bool   `yaml:"-"`
	SchemaPath        string `yaml:"schema_path"`
	DataDir           string `yaml:"data_dir"`
	UploadDir         string `yaml:"upload_dir"`
	SessionCookieName string `yaml:"session_cookie_name"`
	SessionTTLDays    int    `yaml:"session_ttl_days"`
	MaxUploadMB       int    `yaml:"max_upload_mb"`
	InviteCode        string `yaml:"invite_code"`
}

type Postgres struct {
	URL string `yaml:"url"`
}

type Redis struct {
	Addr     string `yaml:"addr"`
	Password string `yaml:"password"`
	DB       int    `yaml:"db"`
}

type LLM struct {
	APIURL      string  `yaml:"api_url"`
	APIKey      string  `yaml:"api_key"`
	Model       string  `yaml:"model"`
	Temperature float64 `yaml:"temperature"`
	MaxAttempts int     `yaml:"max_attempts"`
}

type Embedding struct {
	APIURL     string `yaml:"api_url"`
	APIKey     string `yaml:"api_key"`
	Model      string `yaml:"model"`
	Dimensions int    `yaml:"dimensions"`
}

type Tavily struct {
	APIKey string `yaml:"api_key"`
}

type SMTP struct {
	Host          string `yaml:"host"`
	Port          int    `yaml:"port"`
	User          string `yaml:"user"`
	Password      string `yaml:"password"`
	From          string `yaml:"from"`
	TLSServerName string `yaml:"tls_server_name"`
}

type Vendor struct {
	APIURL string `yaml:"api_url"`
	APIKey string `yaml:"api_key"`
	Model  string `yaml:"model"`
}

type Agent struct {
	RecursionLimit       int `yaml:"recursion_limit"`
	MaxInteractionRounds int `yaml:"max_interaction_rounds"`
	SoftLandingSteps     int `yaml:"soft_landing_steps"`
}

type MinIO struct {
	Endpoint  string `yaml:"endpoint"`
	AccessKey string `yaml:"access_key"`
	SecretKey string `yaml:"secret_key"`
	Bucket    string `yaml:"bucket"`
	UseSSL    string `yaml:"use_ssl"`
}

type RAG struct {
	WriteEnabled    bool    `yaml:"write_enabled"`
	ReadEnabled     bool    `yaml:"read_enabled"`
	ShadowEnabled   bool    `yaml:"shadow_enabled"`
	ContentMaxChars int     `yaml:"content_max_chars"`
	TopK            int     `yaml:"top_k"`
	MaxDistance     float64 `yaml:"max_distance"`
}

var current File

func Current() File { return current }

func Load() (File, error) {
	loadEnvFile("../.env")
	loadEnvFile(".env")
	setDefaultEnv(map[string]string{
		"AGENT_RECURSION_LIMIT":        "50",
		"AGENT_MAX_INTERACTION_ROUNDS": "6",
		"AGENT_SOFT_LANDING_STEPS":     "2",
	})
	body, err := os.ReadFile("config/config.yaml")
	if err != nil {
		return File{}, err
	}
	expanded := os.ExpandEnv(string(body))
	dec := yaml.NewDecoder(bytes.NewReader([]byte(expanded)))
	dec.KnownFields(true)
	var loaded File
	if err := dec.Decode(&loaded); err != nil {
		return File{}, err
	}
	loaded.Server.Production = loaded.Server.NodeEnv == "production"
	if loaded.Server.Port == "" {
		loaded.Server.Port = "3000"
	}
	if loaded.Server.SchemaPath == "" {
		loaded.Server.SchemaPath = "schema.sql"
	}
	if loaded.LLM.MaxAttempts < 1 {
		loaded.LLM.MaxAttempts = 1
	}
	if loaded.LLM.MaxAttempts > 3 {
		loaded.LLM.MaxAttempts = 3
	}
	if loaded.Agent.RecursionLimit < 1 {
		loaded.Agent.RecursionLimit = 50
	}
	if loaded.Agent.MaxInteractionRounds < 1 {
		loaded.Agent.MaxInteractionRounds = 6
	}
	if loaded.Agent.SoftLandingSteps < 1 {
		loaded.Agent.SoftLandingSteps = 2
	}
	current = loaded
	return loaded, nil
}

func setDefaultEnv(defaults map[string]string) {
	for key, value := range defaults {
		if os.Getenv(key) == "" {
			_ = os.Setenv(key, value)
		}
	}
}

func loadEnvFile(path string) {
	body, err := os.ReadFile(path)
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(body), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		value = strings.Trim(value, `"'`)
		if _, exists := os.LookupEnv(key); exists {
			continue
		}
		_ = os.Setenv(key, value)
	}
}
