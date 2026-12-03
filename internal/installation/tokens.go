// Package installation obtains and caches GitHub App installation tokens.
package installation

import (
	"context"
	"strings"
	"time"

	"github.com/luxass/git-credential-github-app/internal/config"
	"github.com/luxass/git-credential-github-app/internal/githubapp"
	"github.com/luxass/git-credential-github-app/internal/tokencache"
)

// Tokens obtains tokens for one app with the permissions in settings.
type Tokens struct {
	settings  config.Settings
	userAgent string
	cache     tokencache.Cache
}

// New configures token acquisition without reading the private key or making network requests.
func New(settings config.Settings, userAgent string) Tokens {
	return Tokens{
		settings:  settings,
		userAgent: userAgent,
		cache:     tokencache.New(settings.CacheDir),
	}
}

// Get reuses a fresh token for scope or asks GitHub for a replacement.
func (tokens Tokens) Get(ctx context.Context, scope githubapp.Scope) (githubapp.InstallationToken, error) {
	settings := tokens.settings
	if err := settings.ValidateAppCredentials(); err != nil {
		return githubapp.InstallationToken{}, err
	}
	cacheKey := tokens.cacheKey(scope)
	if token, ok := tokens.cache.Load(cacheKey, time.Now()); ok {
		return token, nil
	}

	client, err := githubapp.NewClient(settings.APIURL, settings.AppID, settings.PrivateKeyPath, tokens.userAgent, time.Now())
	if err != nil {
		return githubapp.InstallationToken{}, err
	}
	installationID, err := client.FindInstallationID(ctx, scope)
	if err != nil {
		return githubapp.InstallationToken{}, err
	}
	token, err := client.CreateInstallationToken(ctx, installationID, scope, settings.Permissions)
	if err != nil {
		return githubapp.InstallationToken{}, err
	}
	// A cache failure must not discard a token that GitHub has already issued.
	_ = tokens.cache.Save(cacheKey, token)
	return token, nil
}

// Forget removes the cached token for scope without contacting GitHub.
func (tokens Tokens) Forget(scope githubapp.Scope) error {
	return tokens.cache.Remove(tokens.cacheKey(scope))
}

func (tokens Tokens) cacheKey(scope githubapp.Scope) string {
	settings := tokens.settings
	return strings.Join([]string{settings.APIURL, settings.AppID, scope.String(), settings.Permissions.String()}, "\n")
}
