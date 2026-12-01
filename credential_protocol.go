package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"strings"
)

// credentialRequest holds the attributes this helper uses from Git's request.
// Git sends one key=value per line and ends with a blank line or end of input.
type credentialRequest struct {
	protocol string
	host     string
	// path is the repository path, such as "luxass/infra.git". Git sends it only
	// when credential.useHttpPath is true.
	path string
}

// maxCredentialRequestBytes bounds what the helper reads from Git.
const maxCredentialRequestBytes = 64 * 1024

// readCredentialRequest parses Git's credential request. Attributes it does not use are ignored.
func readCredentialRequest(input io.Reader) (credentialRequest, error) {
	var request credentialRequest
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
			request.path = value
		}
	}
	if err := scanner.Err(); err != nil {
		return request, fmt.Errorf("credential request could not be read: %w", err)
	}
	return request, nil
}

// matchesHost reports whether the request is HTTPS to the host this helper answers for.
func (request credentialRequest) matchesHost(host string) bool {
	return request.protocol == "https" && request.host == host
}

// writeCredentialResponse answers Git with the token as the password for x-access-token.
// password_expiry_utc lets Git 2.41 and later skip a token that has expired.
func writeCredentialResponse(output io.Writer, token installationToken) error {
	if token.Value == "" || strings.ContainsAny(token.Value, "\r\n") {
		return errors.New("installation token is empty or contains a line break")
	}
	_, err := fmt.Fprintf(output, "username=x-access-token\npassword=%s\npassword_expiry_utc=%d\n",
		token.Value, token.ExpiresAt.Unix())
	return err
}
