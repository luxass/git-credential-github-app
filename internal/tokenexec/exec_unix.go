//go:build unix

package tokenexec

import (
	"fmt"
	"os/exec"
	"syscall"
)

// replaceProcessWithCommand runs the command in place of this process, so it keeps the
// terminal, receives signals directly, and its exit code reaches the caller unchanged.
func replaceProcessWithCommand(command []string, environment []string) (int, error) {
	path, err := exec.LookPath(command[0])
	if err != nil {
		return 0, fmt.Errorf("exec could not find %q: %w", command[0], err)
	}
	if err := syscall.Exec(path, command, environment); err != nil {
		return 0, fmt.Errorf("exec could not start %q: %w", path, err)
	}
	return 0, nil
}
