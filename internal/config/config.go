// Package config reads command options and environment settings.
package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/luxass/git-credential-github-app/internal/githubapp"
)

// ErrHelpRequested signals that the caller asked for usage.
var ErrHelpRequested = errors.New("help requested")

// Settings holds the flags and environment values for one invocation.
type Settings struct {
	// AppID can be a GitHub App ID or client ID. Either works as the JWT issuer.
	AppID          string
	PrivateKeyPath string
	Host           string
	APIURL         string
	CacheDir       string
	// Permissions narrows the token. Empty means the app's full permissions.
	Permissions Permissions
	// Owner is the fallback for get, or the owner scope for token and exec.
	Owner string
	// Repository is an owner/name pair for token and exec.
	Repository string
}

// Invocation describes the selected action, including its action-specific arguments.
type Invocation struct {
	Settings   Settings
	Action     string
	Command    []string
	WriteSetup bool // setup explicitly opted into a repository-local write.
}

// Permissions maps GitHub App permission names to read, write, or admin.
// It implements flag.Value, so --permission can repeat.
type Permissions map[string]string

var permissionNamePattern = regexp.MustCompile(`^[a-z][a-z_]*$`)

// String returns sorted name=level pairs for the token cache key.
func (permissions Permissions) String() string {
	names := make([]string, 0, len(permissions))
	for name := range permissions {
		names = append(names, name)
	}
	sort.Strings(names)
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, name+"="+permissions[name])
	}
	return strings.Join(pairs, ",")
}

// Set adds or replaces a permission from one --permission flag.
func (permissions Permissions) Set(value string) error {
	name, level, ok := strings.Cut(value, "=")
	if !ok || !permissionNamePattern.MatchString(name) {
		return fmt.Errorf("permission must look like contents=write, got %q", value)
	}
	if level != "read" && level != "write" && level != "admin" {
		return fmt.Errorf("permission level must be read, write, or admin, got %q", level)
	}
	permissions[name] = level
	return nil
}

// Parse reads options before and after the action, because Git puts the
// helper's configured options first and appends the action: "--app-id 1 get".
// It also returns the command after "--", which only the exec action accepts.
func Parse(commandName string, args []string) (Invocation, error) {
	settings := Settings{Permissions: Permissions{}}
	flags := flag.NewFlagSet(commandName, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&settings.AppID, "app-id", "", "")
	flags.StringVar(&settings.PrivateKeyPath, "private-key", "", "")
	flags.StringVar(&settings.Host, "host", "github.com", "")
	flags.StringVar(&settings.APIURL, "api-url", "https://api.github.com", "")
	flags.StringVar(&settings.CacheDir, "cache-dir", "", "")
	flags.StringVar(&settings.Owner, "owner", "", "")
	flags.StringVar(&settings.Repository, "repo", "", "")
	flags.Var(settings.Permissions, "permission", "")
	var setupWrite, setupLocal bool
	flags.BoolVar(&setupWrite, "write", false, "")
	flags.BoolVar(&setupLocal, "local", false, "")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Invocation{}, ErrHelpRequested
		}
		return Invocation{}, err
	}
	rest := flags.Args()
	if len(rest) == 0 {
		return Invocation{}, errors.New("missing action")
	}
	action := rest[0]
	if action == "help" {
		return Invocation{}, ErrHelpRequested
	}
	actionArgs := rest[1:]
	var command []string
	for index, arg := range actionArgs {
		if arg == "--" {
			command = actionArgs[index+1:]
			actionArgs = actionArgs[:index]
			break
		}
	}
	if err := flags.Parse(actionArgs); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return Invocation{}, ErrHelpRequested
		}
		return Invocation{}, err
	}
	if extra := flags.Args(); len(extra) > 0 {
		return Invocation{}, fmt.Errorf("unexpected argument %q", extra[0])
	}
	if action != "exec" && command != nil {
		return Invocation{}, fmt.Errorf("only exec takes a command after --, not %s", action)
	}

	if settings.AppID == "" {
		settings.AppID = os.Getenv("GITHUB_APP_ID")
	}
	if settings.PrivateKeyPath == "" {
		settings.PrivateKeyPath = os.Getenv("GITHUB_APP_PRIVATE_KEY_PATH")
	}
	settings.PrivateKeyPath = expandHomeDirectory(settings.PrivateKeyPath)
	if action == "setup" {
		var unsupportedFlag string
		flags.Visit(func(option *flag.Flag) {
			switch option.Name {
			case "app-id", "private-key", "write", "local":
			default:
				if unsupportedFlag == "" {
					unsupportedFlag = option.Name
				}
			}
		})
		if unsupportedFlag != "" {
			return Invocation{}, fmt.Errorf("setup does not accept --%s", unsupportedFlag)
		}
		if setupWrite != setupLocal {
			return Invocation{}, errors.New("setup requires --write and --local together")
		}
		return Invocation{Settings: settings, Action: action, WriteSetup: setupWrite}, nil
	}
	var hasSetupFlags bool
	flags.Visit(func(option *flag.Flag) {
		hasSetupFlags = hasSetupFlags || option.Name == "write" || option.Name == "local"
	})
	if hasSetupFlags {
		return Invocation{}, errors.New("--write and --local are only for setup")
	}
	settings.Host = strings.ToLower(settings.Host)
	settings.APIURL = strings.TrimRight(settings.APIURL, "/")
	if settings.CacheDir == "" {
		userCacheDir, err := os.UserCacheDir()
		if err != nil {
			return Invocation{}, fmt.Errorf("no user cache directory; pass --cache-dir: %w", err)
		}
		settings.CacheDir = filepath.Join(userCacheDir, commandName)
	}
	settings.CacheDir = expandHomeDirectory(settings.CacheDir)
	if settings.Owner != "" && !githubapp.IsAccountName(settings.Owner) {
		return Invocation{}, fmt.Errorf("--owner %q is not a GitHub account name", settings.Owner)
	}
	return Invocation{Settings: settings, Action: action, Command: command}, nil
}

// ValidateAppCredentials checks the settings every mint needs, before any network call.
func (settings Settings) ValidateAppCredentials() error {
	if settings.AppID == "" || strings.ContainsAny(settings.AppID, " \t\r\n") {
		return errors.New("missing GitHub App ID: pass --app-id or set GITHUB_APP_ID")
	}
	if settings.PrivateKeyPath == "" {
		return errors.New("missing GitHub App private key: pass --private-key or set GITHUB_APP_PRIVATE_KEY_PATH")
	}
	return nil
}

// TokenScope resolves the explicit scope for token or exec.
func (settings Settings) TokenScope() (githubapp.Scope, error) {
	switch {
	case settings.Repository != "" && settings.Owner != "":
		return githubapp.Scope{}, errors.New("token takes --repo or --owner, not both")
	case settings.Repository != "":
		scope, ok := githubapp.ParseRepositoryScope(settings.Repository)
		if !ok {
			return githubapp.Scope{}, fmt.Errorf("--repo must look like owner/name, got %q", settings.Repository)
		}
		return scope, nil
	case settings.Owner != "":
		return githubapp.Scope{Owner: settings.Owner}, nil
	default:
		return githubapp.Scope{}, errors.New("token needs --repo owner/name or --owner name")
	}
}

// expandHomeDirectory turns a leading ~/ into the user's home, since Git may pass helper options unexpanded.
func expandHomeDirectory(path string) string {
	if !strings.HasPrefix(path, "~/") {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[2:])
}
