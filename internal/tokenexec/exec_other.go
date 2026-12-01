//go:build !unix

package tokenexec

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
)

// replaceProcessWithCommand runs the command as a child where the platform cannot replace
// a process, and returns its exit code.
func replaceProcessWithCommand(command []string, environment []string) (int, error) {
	child := exec.Command(command[0], command[1:]...)
	child.Env = environment
	child.Stdin, child.Stdout, child.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := child.Run()
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode(), nil
	}
	if err != nil {
		return 0, fmt.Errorf("exec could not start %q: %w", command[0], err)
	}
	return 0, nil
}
