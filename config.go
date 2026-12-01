package main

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
)

// errHelpRequested ends argument parsing when the caller asked for usage.
var errHelpRequested = errors.New("help requested")

// helperConfig is everything one run needs, from flags first and the environment second.
type helperConfig struct {
	// appID is the GitHub App ID or client ID. Either works as the JWT issuer.
	appID          string
	privateKeyPath string
	host           string
	apiURL         string
	cacheDir       string
	// permissions narrows each token. Empty means the app's full permissions.
	permissions tokenPermissions
	// owner is the fallback scope for get, and the scope for token --owner.
	owner string
	// repository is "owner/name" for token --repo.
	repository string
}

// tokenPermissions maps a GitHub App permission name to read, write, or admin.
// It implements flag.Value, so --permission can repeat.
type tokenPermissions map[string]string

var (
	permissionNamePattern = regexp.MustCompile(`^[a-z][a-z_]*$`)
	accountNamePattern    = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]*[A-Za-z0-9])?$`)
	repositoryNamePattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
)

func (permissions tokenPermissions) String() string {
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

func (permissions tokenPermissions) Set(value string) error {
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

// parseHelperArgs reads options before and after the action, because Git puts the
// helper's configured options first and appends the action: "--app-id 1 get".
// It also returns the command after "--", which only the exec action accepts.
func parseHelperArgs(args []string) (helperConfig, string, []string, error) {
	config := helperConfig{permissions: tokenPermissions{}}
	flags := flag.NewFlagSet(helperName, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&config.appID, "app-id", "", "")
	flags.StringVar(&config.privateKeyPath, "private-key", "", "")
	flags.StringVar(&config.host, "host", "github.com", "")
	flags.StringVar(&config.apiURL, "api-url", "https://api.github.com", "")
	flags.StringVar(&config.cacheDir, "cache-dir", "", "")
	flags.StringVar(&config.owner, "owner", "", "")
	flags.StringVar(&config.repository, "repo", "", "")
	flags.Var(config.permissions, "permission", "")

	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return config, "", nil, errHelpRequested
		}
		return config, "", nil, err
	}
	rest := flags.Args()
	if len(rest) == 0 {
		return config, "", nil, errors.New("missing action")
	}
	action := rest[0]
	if action == "help" {
		return config, "", nil, errHelpRequested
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
			return config, "", nil, errHelpRequested
		}
		return config, "", nil, err
	}
	if extra := flags.Args(); len(extra) > 0 {
		return config, "", nil, fmt.Errorf("unexpected argument %q", extra[0])
	}
	if action != "exec" && command != nil {
		return config, "", nil, fmt.Errorf("only exec takes a command after --, not %s", action)
	}

	if config.appID == "" {
		config.appID = os.Getenv("GITHUB_APP_ID")
	}
	if config.privateKeyPath == "" {
		config.privateKeyPath = os.Getenv("GITHUB_APP_PRIVATE_KEY_PATH")
	}
	config.privateKeyPath = expandHomeDirectory(config.privateKeyPath)
	config.host = strings.ToLower(config.host)
	config.apiURL = strings.TrimRight(config.apiURL, "/")
	if config.cacheDir == "" {
		userCacheDir, err := os.UserCacheDir()
		if err != nil {
			return config, "", nil, fmt.Errorf("no user cache directory; pass --cache-dir: %w", err)
		}
		config.cacheDir = filepath.Join(userCacheDir, helperName)
	}
	config.cacheDir = expandHomeDirectory(config.cacheDir)
	if config.owner != "" && !accountNamePattern.MatchString(config.owner) {
		return config, "", nil, fmt.Errorf("--owner %q is not a GitHub account name", config.owner)
	}
	return config, action, command, nil
}

// requireAppCredentials checks the settings every mint needs, before any network call.
func (config helperConfig) requireAppCredentials() error {
	if config.appID == "" || strings.ContainsAny(config.appID, " \t\r\n") {
		return errors.New("missing GitHub App ID: pass --app-id or set GITHUB_APP_ID")
	}
	if config.privateKeyPath == "" {
		return errors.New("missing GitHub App private key: pass --private-key or set GITHUB_APP_PRIVATE_KEY_PATH")
	}
	return nil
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
