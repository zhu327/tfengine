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
		AccessKey: "ak-test",
		SecretKey: "sk-test",
		Region:    "test-region",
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
}
