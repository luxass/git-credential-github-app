package main

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

// installationToken is a GitHub App installation token and when GitHub expires it.
type installationToken struct {
	Value     string    `json:"token"`
	ExpiresAt time.Time `json:"expires_at"`
}

// githubAppClient calls the GitHub API as the app, authenticated with a short-lived JWT.
type githubAppClient struct {
	apiURL string
	jwt    string
	http   *http.Client
}

// githubAPIError is a GitHub API response outside 2xx. It never includes request bodies or tokens.
type githubAPIError struct {
	method  string
	path    string
	status  int
	message string
}

func (err githubAPIError) Error() string {
	text := fmt.Sprintf("GitHub API %s %s: HTTP %d", err.method, err.path, err.status)
	if err.message != "" {
		text += ": " + err.message
	}
	return text
}

// maxGitHubResponseBytes bounds what the client reads from one API response.
const maxGitHubResponseBytes = 1 << 20

// newGitHubAppClient loads the app's private key and signs the JWT for this run.
func newGitHubAppClient(config helperConfig, now time.Time) (githubAppClient, error) {
	key, err := loadAppPrivateKey(config.privateKeyPath)
	if err != nil {
		return githubAppClient{}, err
	}
	jwt, err := signAppJWT(config.appID, key, now)
	if err != nil {
		return githubAppClient{}, err
	}
	return githubAppClient{
		apiURL: config.apiURL,
		jwt:    jwt,
		http:   &http.Client{Timeout: 30 * time.Second},
	}, nil
}

// loadAppPrivateKey reads the app's RSA private key in PKCS #1 or PKCS #8 PEM form.
func loadAppPrivateKey(path string) (*rsa.PrivateKey, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("GitHub App private key could not be read: %w", err)
	}
	block, _ := pem.Decode(data)
	if block == nil {
		return nil, fmt.Errorf("GitHub App private key is not PEM: %s", path)
	}
	if key, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return key, nil
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, fmt.Errorf("GitHub App private key is not an RSA key: %s", path)
	}
	key, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, fmt.Errorf("GitHub App private key is not an RSA key: %s", path)
	}
	return key, nil
}

// signAppJWT signs the RS256 JWT GitHub accepts from an app. It is valid for nine minutes,
// and starts a minute in the past to allow for clock drift.
func signAppJWT(appID string, key *rsa.PrivateKey, now time.Time) (string, error) {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"RS256","typ":"JWT"}`))
	claims, err := json.Marshal(map[string]any{
		"iat": now.Add(-time.Minute).Unix(),
		"exp": now.Add(9 * time.Minute).Unix(),
		"iss": appID,
	})
	if err != nil {
		return "", err
	}
	unsigned := header + "." + base64.RawURLEncoding.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("GitHub App JWT could not be signed: %w", err)
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

// findInstallationID returns the app's installation that covers the scope.
// An owner scope tries the user endpoint, then the organization endpoint.
func (client githubAppClient) findInstallationID(ctx context.Context, scope tokenScope) (int64, error) {
	var installation struct {
		ID int64 `json:"id"`
	}
	var err error
	if scope.repository != "" {
		path := "/repos/" + url.PathEscape(scope.owner) + "/" + url.PathEscape(scope.repository) + "/installation"
		err = client.callGitHubAPI(ctx, http.MethodGet, path, nil, &installation)
	} else {
		err = client.callGitHubAPI(ctx, http.MethodGet, "/users/"+url.PathEscape(scope.owner)+"/installation", nil, &installation)
		var apiErr githubAPIError
		if errors.As(err, &apiErr) && apiErr.status == http.StatusNotFound {
			err = client.callGitHubAPI(ctx, http.MethodGet, "/orgs/"+url.PathEscape(scope.owner)+"/installation", nil, &installation)
		}
	}
	var apiErr githubAPIError
	if errors.As(err, &apiErr) && apiErr.status == http.StatusNotFound {
		return 0, fmt.Errorf("GitHub App is not installed for %s", scope)
	}
	if err != nil {
		return 0, err
	}
	if installation.ID == 0 {
		return 0, fmt.Errorf("GitHub API returned no installation for %s", scope)
	}
	return installation.ID, nil
}

// createInstallationToken mints a token for the installation, limited to the scope's
// repository and to the requested permissions when there are any.
func (client githubAppClient) createInstallationToken(ctx context.Context, installationID int64, scope tokenScope, permissions tokenPermissions) (installationToken, error) {
	body := map[string]any{}
	if scope.repository != "" {
		body["repositories"] = []string{scope.repository}
	}
	if len(permissions) > 0 {
		body["permissions"] = permissions
	}
	var token installationToken
	path := fmt.Sprintf("/app/installations/%d/access_tokens", installationID)
	if err := client.callGitHubAPI(ctx, http.MethodPost, path, body, &token); err != nil {
		return installationToken{}, err
	}
	if token.Value == "" || token.ExpiresAt.IsZero() {
		return installationToken{}, errors.New("GitHub API returned an installation token without a value or expiry")
	}
	return token, nil
}

// callGitHubAPI sends one request as the app and decodes a 2xx JSON response into out.
func (client githubAppClient) callGitHubAPI(ctx context.Context, method, path string, body any, out any) error {
	var requestBody io.Reader
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return err
		}
		requestBody = bytes.NewReader(encoded)
	}
	request, err := http.NewRequestWithContext(ctx, method, client.apiURL+path, requestBody)
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+client.jwt)
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	request.Header.Set("User-Agent", helperName+"/"+version)
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := client.http.Do(request)
	if err != nil {
		return fmt.Errorf("GitHub API %s %s: request failed: %w", method, path, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxGitHubResponseBytes))
	if err != nil {
		return fmt.Errorf("GitHub API %s %s: response could not be read: %w", method, path, err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		var failure struct {
			Message string `json:"message"`
		}
		_ = json.Unmarshal(data, &failure)
		return githubAPIError{method: method, path: path, status: response.StatusCode, message: failure.Message}
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("GitHub API %s %s: response is not the expected JSON: %w", method, path, err)
	}
	return nil
}
