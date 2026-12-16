package provider

import (
	"context"
	"fmt"

	"github.com/zhu327/tfengine/internal/db"
)

// Credentials represents cloud provider credentials
type Credentials struct {
	AccessKey    string
	SecretKey    string
	Region       string
	ProviderType string
}

// CredentialProvider is an interface for retrieving cloud credentials
type CredentialProvider interface {
	GetCredentials(ctx context.Context, accountID string) (*Credentials, error)
}

// DBCredentialProvider implements CredentialProvider using database
type DBCredentialProvider struct {
	repo *db.Repository
}

// NewDBCredentialProvider creates a new database-backed credential provider
func NewDBCredentialProvider(repo *db.Repository) *DBCredentialProvider {
	return &DBCredentialProvider{
		repo: repo,
	}
}

// GetCredentials retrieves credentials from database by account ID
func (p *DBCredentialProvider) GetCredentials(ctx context.Context, accountID string) (*Credentials, error) {
	account, err := p.repo.GetCloudAccount(ctx, accountID)
	if err != nil {
		return nil, fmt.Errorf("failed to get cloud account: %w", err)
	}

	// TODO: decrypt SecretKey through a key-management layer before production use.
	return &Credentials{
		AccessKey:    account.AccessKey,
		SecretKey:    account.SecretKey,
		Region:       account.Region,
		ProviderType: account.ProviderType,
	}, nil
}

// GetProviderType returns the provider type for an account
func (p *DBCredentialProvider) GetProviderType(ctx context.Context, accountID string) (string, error) {
	account, err := p.repo.GetCloudAccount(ctx, accountID)
	if err != nil {
		return "", fmt.Errorf("failed to get cloud account: %w", err)
	}
	return account.ProviderType, nil
}
