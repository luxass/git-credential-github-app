// Package gitcredential reads and writes the Git credential helper protocol.
package gitcredential

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Request holds the attributes read from Git's key=value input.
type Request struct {
	protocol string
	host     string
	// Path is the repository path. Git sends it only when credential.useHttpPath is true.
	Path string
	// HasPath reports whether Git supplied a path field, even if it was empty.
	HasPath bool
}

// maxCredentialRequestBytes bounds what the helper reads from Git.
const maxCredentialRequestBytes = 64 * 1024

// ReadRequest reads a Git credential request until a blank line or end of input.
func ReadRequest(input io.Reader) (Request, error) {
	var request Request
	scanner := bufio.NewScanner(io.LimitReader(input, maxCredentialRequestBytes))
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			break
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return request, fmt.Errorf("credential request line has no '=': %q", key)
		}
		switch key {
		case "protocol":
			request.protocol = value
		case "host":
			request.host = strings.ToLower(value)
		case "path":
			request.Path = value
			request.HasPath = true
		}
	}
	if err := scanner.Err(); err != nil {
		return request, fmt.Errorf("credential request could not be read: %w", err)
	}
	return request, nil
}

// MatchesHost reports whether the request is for HTTPS on the configured host.
func (request Request) MatchesHost(host string) bool {
	return request.protocol == "https" && request.host == host
}

// WriteResponse gives Git the token and its expiry so Git can skip expired tokens.
func WriteResponse(output io.Writer, token string, expiresAt time.Time) error {
	if token == "" || strings.ContainsAny(token, "\r\n") {
		return errors.New("installation token is empty or contains a line break")
	}
	_, err := fmt.Fprintf(output, "username=x-access-token\npassword=%s\npassword_expiry_utc=%d\n",
		token, expiresAt.Unix())
	return err
}
