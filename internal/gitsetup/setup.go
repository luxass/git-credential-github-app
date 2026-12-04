// Package gitsetup prints or installs the GitHub App helper configuration.
package gitsetup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
)

const credentialsInclude = "github-app-credentials.inc"

// CredentialConfig returns a Git configuration block without opening the private key.
func CredentialConfig(appID, privateKeyPath string) (string, error) {
	absoluteKeyPath, err := filepath.Abs(privateKeyPath)
	if err != nil {
		return "", fmt.Errorf("resolve private key path: %w", err)
	}
	if strings.ContainsFunc(appID+absoluteKeyPath, unicode.IsControl) {
		return "", errors.New("app ID and private key path must not contain control characters")
	}

	helper := "github-app --app-id " + shellArgument(appID) + " --private-key " + shellArgument(absoluteKeyPath)
	// Git parses the configuration value before a shell parses the helper command.
	helper = strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(helper)
	return fmt.Sprintf("[credential \"https://github.com\"]\n\thelper =\n\thelper = \"%s\"\n\tuseHttpPath = true\n", helper), nil
}

// WriteLocal installs the block through a repository-local Git configuration include.
// It leaves existing helper settings alone and does not change global configuration.
func WriteLocal(ctx context.Context, block string) error {
	directory, err := exec.CommandContext(ctx, "git", "rev-parse", "--git-common-dir").Output()
	if err != nil {
		return fmt.Errorf("find repository Git directory (run setup inside a Git repository): %w", err)
	}
	for _, scope := range []string{"--local", "--worktree"} {
		if err := checkCredentialSettings(ctx, scope); err != nil {
			return err
		}
	}

	// Register one include rather than editing the helper list in separate writes.
	path := filepath.Join(strings.TrimSuffix(string(directory), "\n"), credentialsInclude)
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("create repository credential include: %w", err)
	}
	keepInclude := false
	defer func() {
		if !keepInclude {
			_ = os.Remove(path)
		}
	}()
	_, writeErr := file.WriteString(block)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("write repository credential include: %w", err)
	}

	cmd := exec.CommandContext(ctx, "git", "config", "--local", "--add", "include.path", credentialsInclude)
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("register repository credential include: %w", err)
	}
	keepInclude = true
	return nil
}

func checkCredentialSettings(ctx context.Context, scope string) error {
	cmd := exec.CommandContext(ctx, "git", "config", scope, "--includes", "--name-only", "--get-regexp",
		`^credential(\..+)?\.(helper|usehttppath)$`)
	err := cmd.Run()
	if err == nil {
		return errors.New("repository already configures credential helpers or useHttpPath; run setup without --write and review the block")
	}
	var exitError *exec.ExitError
	if errors.As(err, &exitError) && exitError.ExitCode() == 1 {
		return nil // No matching configuration entries.
	}
	return fmt.Errorf("inspect %s Git credential configuration: %w", scope, err)
}

func shellArgument(value string) string {
	return "'" + strings.ReplaceAll(value, "'", `'\''`) + "'"
}
