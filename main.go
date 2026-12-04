package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/luxass/git-credential-github-app/internal/config"
	"github.com/luxass/git-credential-github-app/internal/gitsetup"
	"github.com/luxass/git-credential-github-app/internal/installation"
	"github.com/luxass/git-credential-github-app/internal/tokenexec"
)

const helperName = "git-credential-github-app"
const requestTimeout = 60 * time.Second

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

const helperUsage = `Usage: git-credential-github-app [options] <action> [options]

Actions:
  setup     Print Git configuration for github.com; add --write --local to install it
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
    helper =
    helper = github-app --app-id 123456 --private-key ~/.config/github-app/key.pem
    useHttpPath = true
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	invocation, err := config.Parse(helperName, args)
	switch {
	case errors.Is(err, config.ErrHelpRequested):
		fmt.Fprint(stdout, helperUsage)
		return 0
	case err != nil:
		fmt.Fprintf(stderr, "%s: %v\nRun '%s help' for usage.\n", helperName, err, helperName)
		return 2
	}

	ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
	defer cancel()

	settings := invocation.Settings
	tokens := installation.New(settings, helperName+"/"+version)
	fetchExplicitToken := func() (string, error) {
		scope, err := settings.TokenScope()
		if err != nil {
			return "", err
		}
		token, err := tokens.Get(ctx, scope)
		return token.Value, err
	}

	switch invocation.Action {
	case "setup":
		err = setupGitCredential(ctx, settings, invocation.WriteSetup, stdout)
	case "get", "erase":
		err = handleGitCredential(ctx, invocation.Action, settings, tokens, stdin, stdout, stderr)
	case "store":
		// The helper does not cache credentials supplied by Git.
		_, err = io.Copy(io.Discard, stdin)
	case "token":
		var token string
		token, err = fetchExplicitToken()
		if err == nil {
			_, err = fmt.Fprintln(stdout, token)
		}
	case "exec":
		var exitCode int
		exitCode, err = tokenexec.Run(invocation.Command, fetchExplicitToken)
		if err == nil {
			return exitCode
		}
	case "version":
		fmt.Fprintln(stdout, version)
	default:
		fmt.Fprintf(stderr, "%s: unknown action %q\nRun '%s help' for usage.\n", helperName, invocation.Action, helperName)
		return 2
	}
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", helperName, err)
		return 1
	}
	return 0
}

func setupGitCredential(ctx context.Context, settings config.Settings, write bool, stdout io.Writer) error {
	if err := settings.ValidateAppCredentials(); err != nil {
		return err
	}
	block, err := gitsetup.CredentialConfig(settings.AppID, settings.PrivateKeyPath)
	if err != nil {
		return err
	}
	if write {
		if err := gitsetup.WriteLocal(ctx, block); err != nil {
			return err
		}
		_, err = fmt.Fprintln(stdout, "Configured the GitHub App helper for this repository.")
		return err
	}
	_, err = io.WriteString(stdout, block)
	return err
}
