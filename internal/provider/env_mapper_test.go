package provider

import (
	"testing"
)

func TestProviderEnvMap(t *testing.T) {
	providers := []string{"aliyun", "aws", "tencent", "huawei", "kingsoft", "volcano"}

	for _, provider := range providers {
		config, ok := ProviderEnvMap[provider]
		if !ok {
			t.Errorf("Provider %s not found in ProviderEnvMap", provider)
			continue
		}

		if config.AccessKeyEnv == "" {
			t.Errorf("AccessKeyEnv not set for provider %s", provider)
		}
		if config.SecretKeyEnv == "" {
			t.Errorf("SecretKeyEnv not set for provider %s", provider)
		}
		if config.RegionEnv == "" {
			t.Errorf("RegionEnv not set for provider %s", provider)
		}
	}
}

func TestCredentialsStruct(t *testing.T) {
	creds := Credentials{
		AccessKey:    "ak-test",
		SecretKey:    "sk-test",
		Region:       "test-region",
		ProviderType: "aws",
	}

	if creds.AccessKey != "ak-test" {
		t.Error("AccessKey not set correctly")
	}
	if creds.SecretKey != "sk-test" {
		t.Error("SecretKey not set correctly")
	}
	if creds.Region != "test-region" {
		t.Error("Region not set correctly")
	}
	if creds.ProviderType != "aws" {
		t.Error("ProviderType not set correctly")
	}
}

func TestBuildTerraformEnv(t *testing.T) {
	environ := []string{
		"PATH=/usr/bin:/bin",
		"HOME=/home/tester",
		"HTTPS_PROXY=http://proxy:8080",
		"AWS_SECRET_ACCESS_KEY=should-not-leak",
		"TF_VAR_should_not_pass=value",
		"UNRELATED=value",
	}
	creds := &Credentials{
		AccessKey:    "ali-ak",
		SecretKey:    "ali-sk",
		Region:       "cn-hangzhou",
		ProviderType: "aliyun",
	}

	isolatedHome := t.TempDir()
	env, err := buildTerraformEnv(creds, environ, isolatedHome, "")
	if err != nil {
		t.Fatalf("buildTerraformEnv() error = %v", err)
	}
	if env["PATH"] != "/usr/bin:/bin" {
		t.Errorf("PATH = %q, want preserved value", env["PATH"])
	}
	if env["HOME"] != isolatedHome {
		t.Errorf("HOME = %q, want isolated value %q", env["HOME"], isolatedHome)
	}
	if env["HTTPS_PROXY"] != "http://proxy:8080" {
		t.Errorf("HTTPS_PROXY = %q, want preserved value", env["HTTPS_PROXY"])
	}
	if env["ALIBABA_CLOUD_ACCESS_KEY_ID"] != "ali-ak" || env["ALIBABA_CLOUD_ACCESS_KEY_SECRET"] != "ali-sk" {
		t.Errorf("aliyun credentials not injected correctly: %#v", env)
	}
	if env["ALIBABA_CLOUD_REGION"] != "cn-hangzhou" {
		t.Errorf("aliyun region = %q, want cn-hangzhou", env["ALIBABA_CLOUD_REGION"])
	}
	for _, forbidden := range []string{"AWS_SECRET_ACCESS_KEY", "TF_VAR_should_not_pass", "UNRELATED"} {
		if _, ok := env[forbidden]; ok {
			t.Errorf("environment variable %s should not be passed through", forbidden)
		}
	}
}

func TestBuildTerraformEnvRejectsUnknownProvider(t *testing.T) {
	_, err := buildTerraformEnv(&Credentials{ProviderType: "unknown"}, nil, t.TempDir(), "")
	if err == nil {
		t.Fatal("expected error for unknown provider")
	}
}

func TestBuildTerraformEnvFallsBackForLegacyAccount(t *testing.T) {
	env, err := buildTerraformEnv(
		&Credentials{AccessKey: "ak", SecretKey: "sk", Region: "eu-west-1"},
		nil,
		t.TempDir(),
		"aws",
	)
	if err != nil {
		t.Fatalf("buildTerraformEnv() error = %v", err)
	}
	if env["AWS_ACCESS_KEY_ID"] != "ak" || env["AWS_SECRET_ACCESS_KEY"] != "sk" {
		t.Errorf("fallback provider credentials not injected: %#v", env)
	}
	if env["AWS_DEFAULT_REGION"] != "eu-west-1" || env["AWS_REGION"] != "eu-west-1" {
		t.Errorf("both AWS region variables should be set: %#v", env)
	}
}

func TestBuildTerraformEnvRequiresIsolatedHome(t *testing.T) {
	_, err := buildTerraformEnv(&Credentials{ProviderType: "aws"}, nil, "", "")
	if err == nil {
		t.Fatal("expected error when isolated HOME is missing")
	}
}
