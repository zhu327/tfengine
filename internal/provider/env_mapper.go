package provider

import (
	"context"
	"fmt"

	tfexec "github.com/hashicorp/terraform-exec/tfexec"
)

// ProviderEnvConfig holds environment variable names for a cloud provider
type ProviderEnvConfig struct {
	AccessKeyEnv string
	SecretKeyEnv string
	RegionEnv    string
}

// ProviderEnvMap maps cloud provider types to their environment variable names
var ProviderEnvMap = map[string]ProviderEnvConfig{
	"aliyun": {
		AccessKeyEnv: "ALIBABA_CLOUD_ACCESS_KEY_ID",
		SecretKeyEnv: "ALIBABA_CLOUD_ACCESS_KEY_SECRET",
		RegionEnv:    "ALIBABA_CLOUD_REGION",
	},
	"aws": {
		AccessKeyEnv: "AWS_ACCESS_KEY_ID",
		SecretKeyEnv: "AWS_SECRET_ACCESS_KEY",
		RegionEnv:    "AWS_DEFAULT_REGION",
	},
	"tencent": {
		AccessKeyEnv: "TENCENTCLOUD_SECRET_ID",
		SecretKeyEnv: "TENCENTCLOUD_SECRET_KEY",
		RegionEnv:    "TENCENTCLOUD_REGION",
	},
	"huawei": {
		AccessKeyEnv: "HW_ACCESS_KEY",
		SecretKeyEnv: "HW_SECRET_KEY",
		RegionEnv:    "HW_REGION_NAME",
	},
	"kingsoft": {
		AccessKeyEnv: "KSYUN_ACCESS_KEY",
		SecretKeyEnv: "KSYUN_SECRET_KEY",
		RegionEnv:    "KSYUN_REGION",
	},
	"volcano": {
		AccessKeyEnv: "VOLCENGINE_ACCESS_KEY",
		SecretKeyEnv: "VOLCENGINE_SECRET_KEY",
		RegionEnv:    "VOLCENGINE_REGION",
	},
}

// CredentialInjector handles credential injection into terraform execution
type CredentialInjector struct {
	provider CredentialProvider
}

// NewCredentialInjector creates a new credential injector
func NewCredentialInjector(provider CredentialProvider) *CredentialInjector {
	return &CredentialInjector{
		provider: provider,
	}
}

// InjectCredentials injects credentials into terraform execution environment
func (i *CredentialInjector) InjectCredentials(
	ctx context.Context,
	tf *tfexec.Terraform,
	accountID string,
	providerType string,
) error {
	// // FOR TEST
	// // Get environment variable config for provider type
	// envConfig, ok := ProviderEnvMap[providerType]
	// if !ok {
	// 	return fmt.Errorf("unsupported provider type: %s", providerType)
	// }

	// // Build environment variables map
	// envVars := map[string]string{
	// 	envConfig.AccessKeyEnv: "test",
	// 	envConfig.SecretKeyEnv: "test",
	// 	envConfig.RegionEnv:    "us-east-1",
	// }

	// // Set environment variables in terraform execution
	// if err := tf.SetEnv(envVars); err != nil {
	// 	return fmt.Errorf("failed to set environment variables: %w", err)
	// }

	// return nil

	// Get credentials from provider
	creds, err := i.provider.GetCredentials(ctx, accountID)
	if err != nil {
		return fmt.Errorf("failed to get credentials: %w", err)
	}

	// Get environment variable config for provider type
	envConfig, ok := ProviderEnvMap[providerType]
	if !ok {
		return fmt.Errorf("unsupported provider type: %s", providerType)
	}

	// Build environment variables map
	envVars := map[string]string{
		envConfig.AccessKeyEnv: creds.AccessKey,
		envConfig.SecretKeyEnv: creds.SecretKey,
	}

	// Add region if provided
	if creds.Region != "" {
		envVars[envConfig.RegionEnv] = creds.Region
	}

	// Set environment variables in terraform execution
	if err := tf.SetEnv(envVars); err != nil {
		return fmt.Errorf("failed to set environment variables: %w", err)
	}

	return nil
}
