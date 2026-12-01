// Command git-credential-github-app is a Git credential helper that answers with
// short-lived GitHub App installation tokens, scoped to the repository Git asks about.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"
)

// helperName prefixes every message this helper prints, so a line copied from a log leads here.
const helperName = "git-credential-github-app"

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

// requestTimeout bounds every run, so Git never hangs on a slow GitHub API.
const requestTimeout = 60 * time.Second

const helperUsage = `Usage: git-credential-github-app [options] <action> [options]

Actions:
  get       Answer Git with an installation token (Git runs this)
  store     Accept a credential from Git; does nothing
  erase     Forget the cached token for a rejected credential (Git runs this)
  token     Print a token, for tools such as gh: requires --repo or --owner
  exec      Run a command with a token in GH_TOKEN: requires --repo or --owner,
            then -- and the command, such as: exec --owner luxass -- /usr/bin/gh pr list
  version   Print the version

Options:
  --app-id ID           GitHub App ID or client ID (env GITHUB_APP_ID)
  --private-key PATH    The app's PEM private key (env GITHUB_APP_PRIVATE_KEY_PATH)
  --permission N=LEVEL  Narrow the token, such as contents=write (repeatable)
  --host HOST           Git host to answer for (default github.com)
  --api-url URL         GitHub API base URL (default https://api.github.com)
  --cache-dir DIR       Token cache directory (default: the user cache directory)
  --repo OWNER/NAME     token, exec: mint for one repository
  --owner OWNER         token, exec: mint for every repository the installation reaches;
                        get: fallback when Git sends no repository path

Git setup:
  [credential "https://github.com"]
    helper = github-app --app-id 123456 --private-key ~/.config/github-app/key.pem
    useHttpPath = true
`

func main() {
	os.Exit(runCredentialHelper(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// runCredentialHelper runs one action and returns the process exit code.
// Errors go to stderr with the helper's name; stdout carries only the Git protocol or a token.
func runCredentialHelper(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	config, action, command, err := parseHelperArgs(args)
	if errors.Is(err, errHelpRequested) {
		fmt.Fprint(stdout, helperUsage)
		return 0
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\nRun '%s help' for usage.\n", helperName, err, helperName)
		return 2
	}

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	switch action {
	case "get":
		err = answerCredentialGet(ctx, config, stdin, stdout, stderr)
	case "store":
		// Git hands back the credential it just used. The token is already cached.
		_, err = io.Copy(io.Discard, stdin)
	case "erase":
		err = answerCredentialErase(config, stdin)
	case "token":
		err = printInstallationToken(ctx, config, stdout)
	case "exec":
		var exitCode int
		exitCode, err = runCommandWithInstallationToken(ctx, config, command)
		if err == nil {
			return exitCode
		}
	case "version":
		fmt.Fprintln(stdout, version)
	default:
		fmt.Fprintf(stderr, "%s: unknown action %q\nRun '%s help' for usage.\n", helperName, action, helperName)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", helperName, err)
		return 1
	}
	return 0
}

// answerCredentialGet reads Git's request and, for the configured host, writes a token for its repository.
// Requests for other hosts get no answer, so Git falls through to its other helpers.
func answerCredentialGet(ctx context.Context, config helperConfig, stdin io.Reader, stdout, stderr io.Writer) error {
	request, err := readCredentialRequest(stdin)
	if err != nil {
		return err
	}
	if !request.matchesHost(config.host) {
		return nil
	}
	scope, ok := tokenScopeForCredentialRequest(request, config)
	if !ok {
		fmt.Fprintf(stderr, "%s: Git sent no repository path; set credential.useHttpPath=true or pass --owner\n", helperName)
		return nil
	}
	token, err := installationTokenForScope(ctx, config, scope)
	if err != nil {
		return err
	}
	return writeCredentialResponse(stdout, token)
}

// answerCredentialErase drops the cached token Git rejected, so the next get mints a fresh one.
func answerCredentialErase(config helperConfig, stdin io.Reader) error {
	request, err := readCredentialRequest(stdin)
	if err != nil {
		return err
	}
	if !request.matchesHost(config.host) {
		return nil
	}
	scope, ok := tokenScopeForCredentialRequest(request, config)
	if !ok {
		return nil
	}
	return newInstallationTokenCache(config.cacheDir).remove(installationTokenCacheKey(config, scope))
}

// printInstallationToken prints a bare token for --repo or --owner, for tools that read GH_TOKEN.
func printInstallationToken(ctx context.Context, config helperConfig, stdout io.Writer) error {
	scope, err := tokenScopeForTokenAction(config)
	if err != nil {
		return err
	}
	token, err := installationTokenForScope(ctx, config, scope)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(stdout, token.Value)
	return err
}

// installationTokenForScope returns a cached token that is still fresh, or mints and caches a new one.
func installationTokenForScope(ctx context.Context, config helperConfig, scope tokenScope) (installationToken, error) {
	if err := config.requireAppCredentials(); err != nil {
		return installationToken{}, err
	}
	cache := newInstallationTokenCache(config.cacheDir)
	cacheKey := installationTokenCacheKey(config, scope)
	if token, ok := cache.load(cacheKey, time.Now()); ok {
		return token, nil
	}

	client, err := newGitHubAppClient(config, time.Now())
	if err != nil {
		return installationToken{}, err
	}
	installationID, err := client.findInstallationID(ctx, scope)
	if err != nil {
		return installationToken{}, err
	}
	token, err := client.createInstallationToken(ctx, installationID, scope, config.permissions)
	if err != nil {
		return installationToken{}, err
	}
	if err := cache.save(cacheKey, token); err != nil {
		return installationToken{}, err
	}
	return token, nil
}
