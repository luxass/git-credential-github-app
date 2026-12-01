package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// execDepthEnv counts nested exec runs. A wrapper that calls itself would otherwise loop forever.
const execDepthEnv = "GIT_CREDENTIAL_GITHUB_APP_EXEC_DEPTH"

const maxExecDepth = 8

// tokenEnvironmentNames are the variables tools read a GitHub token from. exec clears them all,
// then sets GH_TOKEN, so no older or broader token leaks into the command.
var tokenEnvironmentNames = []string{"GH_TOKEN", "GITHUB_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN"}

// runCommandWithInstallationToken mints a token for --repo or --owner and runs the command
// with it in GH_TOKEN. It returns the command's exit code where the process is not replaced.
func runCommandWithInstallationToken(ctx context.Context, config helperConfig, command []string) (int, error) {
	if len(command) == 0 {
		return 0, errors.New("exec needs a command after --, such as: exec --owner luxass -- /usr/bin/gh pr list")
	}
	depth, _ := strconv.Atoi(os.Getenv(execDepthEnv))
	if depth >= maxExecDepth {
		return 0, fmt.Errorf("exec is nested %d deep; the command probably calls this wrapper again. Pass an absolute path such as /usr/bin/gh", depth)
	}
	scope, err := tokenScopeForTokenAction(config)
	if err != nil {
		return 0, err
	}
	token, err := installationTokenForScope(ctx, config, scope)
	if err != nil {
		return 0, err
	}
	return replaceProcessWithCommand(command, commandEnvironmentWithToken(os.Environ(), token, depth+1))
}

// commandEnvironmentWithToken copies the environment without any token variables, then adds
// GH_TOKEN and the exec depth.
func commandEnvironmentWithToken(environment []string, token installationToken, depth int) []string {
	result := make([]string, 0, len(environment)+2)
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if name == execDepthEnv || containsString(tokenEnvironmentNames, name) {
			continue
		}
		result = append(result, entry)
	}
	return append(result, "GH_TOKEN="+token.Value, execDepthEnv+"="+strconv.Itoa(depth))
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
