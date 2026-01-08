package config

import (
	"fmt"
	"net/url"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

type Config struct {
	Database  DatabaseConfig  `yaml:"database"`
	Asynq     AsynqConfig     `yaml:"asynq"`
	Terraform TerraformConfig `yaml:"terraform"`
	Templates TemplatesConfig `yaml:"templates"`
	Logging   LoggingConfig   `yaml:"logging"`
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
	BinaryPath    string `yaml:"binary_path"`
	PluginDir     string `yaml:"plugin_dir"`
	WorkspaceRoot string `yaml:"workspace_root"`
}

type TemplatesConfig struct {
	StoragePath string `yaml:"storage_path"`
}

type LoggingConfig struct {
	Level     string `yaml:"level"`      // debug, info, warn, error
	AddSource bool   `yaml:"add_source"` // whether to add source file information
	Format    string `yaml:"format"`     // json or text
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

	return &config, nil
}

// GetDSN returns the database connection string
func (c *DatabaseConfig) GetDSN() string {
	return fmt.Sprintf("%s:%s@(%s:%d)/%s?charset=%s&parseTime=True&interpolateParams=true&loc=%s&time_zone=%s",
		c.User,
		c.Password,
		c.Host,
		c.Port,
		c.Name,
		"utf8mb4",
		"UTC",
		url.QueryEscape("'+00:00'"),
	)
}
