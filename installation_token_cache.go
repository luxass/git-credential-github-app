package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// installationTokenRefreshMargin is how long before expiry a cached token counts as stale,
// so a long push never starts with a token that runs out midway.
const installationTokenRefreshMargin = 5 * time.Minute

// installationTokenCache keeps one private file per token scope, so parallel Git commands
// reuse a token instead of each minting their own.
type installationTokenCache struct {
	dir string
}

func newInstallationTokenCache(dir string) installationTokenCache {
	return installationTokenCache{dir: dir}
}

// installationTokenCacheKey identifies a token by everything that changes what it grants.
func installationTokenCacheKey(config helperConfig, scope tokenScope) string {
	return strings.Join([]string{config.apiURL, config.appID, scope.String(), config.permissions.String()}, "\n")
}

func (cache installationTokenCache) pathFor(key string) string {
	digest := sha256.Sum256([]byte(key))
	return filepath.Join(cache.dir, hex.EncodeToString(digest[:])+".json")
}

// load returns the cached token for the key when it is still fresh at now.
// A missing, unreadable, or stale entry is a cache miss, never an error.
func (cache installationTokenCache) load(key string, now time.Time) (installationToken, bool) {
	data, err := os.ReadFile(cache.pathFor(key))
	if err != nil {
		return installationToken{}, false
	}
	var token installationToken
	if err := json.Unmarshal(data, &token); err != nil || token.Value == "" {
		return installationToken{}, false
	}
	if !token.ExpiresAt.After(now.Add(installationTokenRefreshMargin)) {
		return installationToken{}, false
	}
	return token, true
}

// save writes the token to a mode 0600 file in a mode 0700 directory. The file is replaced
// in one rename, so a parallel reader never sees half a token.
func (cache installationTokenCache) save(key string, token installationToken) error {
	if err := os.MkdirAll(cache.dir, 0o700); err != nil {
		return fmt.Errorf("token cache directory could not be created: %w", err)
	}
	if err := os.Chmod(cache.dir, 0o700); err != nil {
		return fmt.Errorf("token cache directory could not be made private: %w", err)
	}
	data, err := json.Marshal(token)
	if err != nil {
		return err
	}
	temporary, err := os.CreateTemp(cache.dir, ".token-*")
	if err != nil {
		return fmt.Errorf("token cache file could not be created: %w", err)
	}
	defer os.Remove(temporary.Name())
	if _, err := temporary.Write(data); err != nil {
		temporary.Close()
		return fmt.Errorf("token cache file could not be written: %w", err)
	}
	if err := temporary.Close(); err != nil {
		return fmt.Errorf("token cache file could not be written: %w", err)
	}
	if err := os.Rename(temporary.Name(), cache.pathFor(key)); err != nil {
		return fmt.Errorf("token cache file could not be replaced: %w", err)
	}
	return nil
}

// remove forgets the token for the key. A missing entry is not an error.
func (cache installationTokenCache) remove(key string) error {
	err := os.Remove(cache.pathFor(key))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("token cache entry could not be removed: %w", err)
	}
	return nil
}
