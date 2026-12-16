package config

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/go-sql-driver/mysql"
)

func TestLoadConfigDefaultsAndEnvToken(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	content := `
database:
  host: localhost
  name: tfengine
  user: tfengine
asynq:
  redis_addr: localhost:6379
terraform:
  binary_path: /usr/bin/terraform
templates:
  storage_path: ./templates
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TFENGINE_API_TOKEN", "env-token")
	cfg, err := LoadConfig(path)
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if cfg.Database.Port != 3306 {
		t.Errorf("default database port = %d, want 3306", cfg.Database.Port)
	}
	if cfg.Asynq.Concurrency != 5 {
		t.Errorf("default concurrency = %d, want 5", cfg.Asynq.Concurrency)
	}
	if cfg.Terraform.WorkspaceRoot == "" {
		t.Error("workspace root default should be set")
	}
	if cfg.Server.APIToken != "env-token" {
		t.Errorf("API token = %q, want env-token", cfg.Server.APIToken)
	}
}

func TestGetDSNRoundTripsThroughDriverParser(t *testing.T) {
	c := &DatabaseConfig{
		Host:     "db.internal",
		Port:     3307,
		Name:     "tfengine",
		User:     "tfengine",
		Password: "p@ss:w0rd", // '@' and ':' are delimited structurally by the driver parser
	}
	dsn := c.GetDSN()
	parsed, err := mysql.ParseDSN(dsn)
	if err != nil {
		t.Fatalf("ParseDSN(%q) error = %v", dsn, err)
	}
	if parsed.User != c.User || parsed.Passwd != c.Password || parsed.DBName != c.Name ||
		parsed.Addr != "db.internal:3307" {
		t.Errorf("round-trip mismatch: %+v", parsed)
	}
	if parsed.InterpolateParams {
		t.Error("InterpolateParams must stay disabled so BLOBs are bound, not inlined")
	}
	if !parsed.ClientFoundRows {
		t.Error("ClientFoundRows semantics must be preserved for conditional updates")
	}
	if parsed.Params["charset"] != "utf8mb4" {
		t.Errorf("charset param = %q, want utf8mb4 (dsn=%q)", parsed.Params["charset"], dsn)
	}
}

func TestLoadConfigValidation(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("database: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadConfig(path); err == nil {
		t.Fatal("LoadConfig() should fail for missing required fields")
	}
}
