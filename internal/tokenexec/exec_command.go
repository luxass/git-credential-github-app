// Package tokenexec runs commands with a freshly supplied GitHub token.
package tokenexec

import (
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

// Run checks for recursive invocations before calling fetchToken. It runs command
// with the token in GH_TOKEN and returns the exit code on platforms without process replacement.
func Run(command []string, fetchToken func() (string, error)) (int, error) {
	if len(command) == 0 {
		return 0, errors.New("exec needs a command after --, such as: exec --owner luxass -- /usr/bin/gh pr list")
	}
	depth, _ := strconv.Atoi(os.Getenv(execDepthEnv))
	if depth >= maxExecDepth {
		return 0, fmt.Errorf("exec is nested %d deep; the command probably calls this wrapper again. Pass an absolute path such as /usr/bin/gh", depth)
	}
	token, err := fetchToken()
	if err != nil {
		return 0, err
	}
	return replaceProcessWithCommand(command, commandEnvironmentWithToken(os.Environ(), token, depth+1))
}

// commandEnvironmentWithToken copies the environment without any token variables, then adds
// GH_TOKEN and the exec depth.
func commandEnvironmentWithToken(environment []string, token string, depth int) []string {
	result := make([]string, 0, len(environment)+2)
	for _, entry := range environment {
		name, _, _ := strings.Cut(entry, "=")
		if name == execDepthEnv || containsString(tokenEnvironmentNames, name) {
			continue
		}
		result = append(result, entry)
	}
	return append(result, "GH_TOKEN="+token, execDepthEnv+"="+strconv.Itoa(depth))
}

func containsString(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}
