// SPDX-License-Identifier: Elastic-2.0

package setup

import (
	"fmt"
	"strings"
)

// The contents of the login files of git and gh. A host setup writes them over
// SSH, the pod of a runner in Kubernetes writes them when it starts.

// GitUserName is the git config section that names the author.
func GitUserName(name string) string { return "[user]\n\tname = " + gitQuote(name) + "\n" }

// GitUserEmail is the git config section with the address of the author.
func GitUserEmail(email string) string { return "[user]\n\temail = " + gitQuote(email) + "\n" }

// GitSigning is the git config that signs every commit with an SSH key.
func GitSigning(keyPath, allowedSignersPath string) string {
	return fmt.Sprintf("[user]\n\tsigningkey = %s\n[gpg]\n\tformat = ssh\n[gpg \"ssh\"]\n\tallowedSignersFile = %s\n[commit]\n\tgpgsign = true\n", keyPath, allowedSignersPath)
}

// GitCredential is the git access to GitHub with the token of gh.
func GitCredential() string {
	var s strings.Builder
	// What `gh auth setup-git` writes, so a second run of it changes nothing.
	for _, h := range []string{"https://github.com", "https://gist.github.com"} {
		fmt.Fprintf(&s, "[credential %q]\n\thelper =\n\thelper = !/usr/local/bin/gh auth git-credential\n", h)
	}
	// The login is for HTTPS only, so an SSH address of GitHub is read over HTTPS too.
	s.WriteString("[url \"https://github.com/\"]\n\tinsteadOf = git@github.com:\n\tinsteadOf = ssh://git@github.com/\n")
	return s.String()
}

// GhHosts is the hosts.yml of gh with the login to github.com.
func GhHosts(token string) []byte {
	return fmt.Appendf(nil, "github.com:\n    oauth_token: %s\n    git_protocol: https\n", token)
}
