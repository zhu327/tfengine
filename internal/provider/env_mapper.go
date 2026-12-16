package provider

import (
	"context"
	"fmt"
	"os"
	"strings"

	tfexec "github.com/hashicorp/terraform-exec/tfexec"
)

// allowedTerraformEnv keeps a minimal, explicit set of process variables for Terraform.
// It intentionally does not pass through other cloud providers' credentials.
var allowedTerraformEnv = map[string]struct{}{
	"PATH":          {},
	"USER":          {},
	"TMPDIR":        {},
	"TMP":           {},
	"TEMP":          {},
	"SSL_CERT_FILE": {},
	"SSL_CERT_DIR":  {},
	"HTTP_PROXY":    {},
	"HTTPS_PROXY":   {},
	"NO_PROXY":      {},
	"ALL_PROXY":     {},
	"http_proxy":    {},
	"https_proxy":   {},
	"no_proxy":      {},
	"all_proxy":     {},
	"LANG":          {},
	"LC_ALL":        {},
	"TZ":            {},
}

// ProviderEnvConfig holds environment variable names for a cloud provider
type ProviderEnvConfig struct {
	AccessKeyEnv string
	SecretKeyEnv string
	RegionEnv    string
	// RegionEnvAlt is an optional secondary region variable (AWS tooling
	// checks both AWS_DEFAULT_REGION and AWS_REGION depending on the SDK).
	RegionEnvAlt string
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
		RegionEnvAlt: "AWS_REGION",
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

// InjectCredentials injects credentials into the Terraform execution environment.
// Provider type comes from the selected cloud account rather than from a client-supplied path.
func (i *CredentialInjector) InjectCredentials(
	ctx context.Context,
	tf *tfexec.Terraform,
	accountID string,
	homeDir string,
	fallbackProviderType string,
) error {
	creds, err := i.provider.GetCredentials(ctx, accountID)
	if err != nil {
		return fmt.Errorf("failed to get credentials: %w", err)
	}

	envVars, err := buildTerraformEnv(creds, nil, homeDir, fallbackProviderType)
	if err != nil {
		return err
	}

	// terraform-exec replaces (not merges) the process environment when SetEnv is used.
	if err := tf.SetEnv(envVars); err != nil {
		return fmt.Errorf("failed to set environment variables: %w", err)
	}

	return nil
}

// buildTerraformEnv constructs the minimal environment for Terraform and adds the selected provider's credentials.
// HOME is always replaced by an empty task-specific directory to prevent providers from loading
// shared credentials such as ~/.aws/credentials belonging to another account.
func buildTerraformEnv(
	creds *Credentials,
	environ []string,
	homeDir, fallbackProviderType string,
) (map[string]string, error) {
	if creds == nil {
		return nil, fmt.Errorf("credentials are required")
	}
	if homeDir == "" {
		return nil, fmt.Errorf("isolated HOME directory is required")
	}
	providerType := strings.ToLower(strings.TrimSpace(creds.ProviderType))
	if providerType == "" {
		providerType = strings.ToLower(strings.TrimSpace(fallbackProviderType))
	}
	if providerType == "" {
		return nil, fmt.Errorf("provider type is required")
	}
	envConfig, ok := ProviderEnvMap[providerType]
	if !ok {
		return nil, fmt.Errorf("unsupported provider type: %s", providerType)
	}

	if environ == nil {
		environ = os.Environ()
	}
	envVars := make(map[string]string)
	for _, entry := range environ {
		key, value, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		if _, ok := allowedTerraformEnv[key]; ok {
			envVars[key] = value
		}
	}

	envVars["HOME"] = homeDir
	envVars[envConfig.AccessKeyEnv] = creds.AccessKey
	envVars[envConfig.SecretKeyEnv] = creds.SecretKey
	if creds.Region != "" {
		envVars[envConfig.RegionEnv] = creds.Region
		if envConfig.RegionEnvAlt != "" {
			envVars[envConfig.RegionEnvAlt] = creds.Region
		}
	}
	return envVars, nil
}
