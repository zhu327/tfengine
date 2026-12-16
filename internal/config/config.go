package config

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"time"

	"github.com/go-sql-driver/mysql"
	"gopkg.in/yaml.v3"
)

type Config struct {
	Database  DatabaseConfig  `yaml:"database"`
	Asynq     AsynqConfig     `yaml:"asynq"`
	Terraform TerraformConfig `yaml:"terraform"`
	Templates TemplatesConfig `yaml:"templates"`
	Logging   LoggingConfig   `yaml:"logging"`
	Server    ServerConfig    `yaml:"server"`
}

type DatabaseConfig struct {
	Host     string `yaml:"host"`
	Port     int    `yaml:"port"`
	Name     string `yaml:"name"`
	User     string `yaml:"user"`
	Password string `yaml:"password"`
}

type AsynqConfig struct {
	RedisAddr       string         `yaml:"redis_addr"`
	Concurrency     int            `yaml:"concurrency"`
	ShutdownTimeout time.Duration  `yaml:"shutdown_timeout"`
	Queues          map[string]int `yaml:"queues"`
}

type TerraformConfig struct {
	BinaryPath       string `yaml:"binary_path"`
	PluginDir        string `yaml:"plugin_dir"`
	WorkspaceRoot    string `yaml:"workspace_root"`
	AllowDirectApply bool   `yaml:"allow_direct_apply"`
}

type TemplatesConfig struct {
	StoragePath string `yaml:"storage_path"`
}

type LoggingConfig struct {
	Level     string `yaml:"level"`      // debug, info, warn, error
	AddSource bool   `yaml:"add_source"` // whether to add source file information
	Format    string `yaml:"format"`     // json or text
}

type ServerConfig struct {
	APIToken string `yaml:"api_token"` // optional Bearer token; can be overridden by TFENGINE_API_TOKEN
}

// LoadConfig loads configuration from a YAML file
func LoadConfig(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("failed to read config file: %w", err)
	}

	var config Config
	if err := yaml.Unmarshal(data, &config); err != nil {
		return nil, fmt.Errorf("failed to parse config file: %w", err)
	}

	applyDefaults(&config)
	if token := os.Getenv("TFENGINE_API_TOKEN"); token != "" {
		config.Server.APIToken = token
	}
	if err := config.Validate(); err != nil {
		return nil, err
	}

	return &config, nil
}

func applyDefaults(c *Config) {
	if c.Database.Port == 0 {
		c.Database.Port = 3306
	}
	if c.Asynq.Concurrency <= 0 {
		c.Asynq.Concurrency = 5
	}
	if c.Asynq.ShutdownTimeout <= 0 {
		c.Asynq.ShutdownTimeout = 10 * time.Minute
	}
	if len(c.Asynq.Queues) == 0 {
		c.Asynq.Queues = map[string]int{"critical": 6, "default": 3, "low": 1}
	}
	if c.Terraform.WorkspaceRoot == "" {
		c.Terraform.WorkspaceRoot = "/data/tasks"
	}
	if c.Templates.StoragePath == "" {
		c.Templates.StoragePath = "./templates"
	}
	if c.Logging.Level == "" {
		c.Logging.Level = "info"
	}
	if c.Logging.Format == "" {
		c.Logging.Format = "text"
	}
}

// Validate checks required configuration fields.
func (c *Config) Validate() error {
	if c.Database.Host == "" || c.Database.Name == "" || c.Database.User == "" {
		return fmt.Errorf("database host, name and user are required")
	}
	if c.Asynq.RedisAddr == "" {
		return fmt.Errorf("asynq.redis_addr is required")
	}
	if c.Terraform.BinaryPath == "" {
		return fmt.Errorf("terraform.binary_path is required")
	}
	if c.Terraform.WorkspaceRoot == "" {
		return fmt.Errorf("terraform.workspace_root is required")
	}
	if c.Templates.StoragePath == "" {
		return fmt.Errorf("templates.storage_path is required")
	}
	if c.Database.Port < 0 || c.Database.Port > 65535 {
		return fmt.Errorf("database port %d is out of range", c.Database.Port)
	}
	for name, weight := range c.Asynq.Queues {
		if name == "" {
			return fmt.Errorf("asynq queue name must not be empty")
		}
		if weight < 0 {
			return fmt.Errorf("asynq queue %q has negative weight %d", name, weight)
		}
	}
	return nil
}

// GetDSN returns the database connection string. It is built with the MySQL
// driver's own formatter (consistent parameter encoding and IPv6-safe
// host:port joining) instead of manual string interpolation. Note the
// driver DSN format itself has no escaping for credentials — its parser
// delimits user/password structurally — so passwords containing '/' remain
// unsupported, as before. InterpolateParams stays disabled so large BLOB
// artifacts are sent as bound parameters instead of being inlined into a
// single giant SQL statement.
func (c *DatabaseConfig) GetDSN() string {
	cfg := mysql.NewConfig()
	cfg.User = c.User
	cfg.Passwd = c.Password
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	cfg.DBName = c.Name
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	cfg.InterpolateParams = false
	// Preserve the previous DSN semantics: RowsAffected reports matched rows,
	// which the conditional-update claim fences rely on.
	cfg.ClientFoundRows = true
	cfg.Timeout = 5 * time.Second
	cfg.ReadTimeout = 30 * time.Second
	cfg.WriteTimeout = 30 * time.Second
	cfg.Params = map[string]string{
		"charset":   "utf8mb4",
		"time_zone": "'+00:00'",
	}
	return cfg.FormatDSN()
}
