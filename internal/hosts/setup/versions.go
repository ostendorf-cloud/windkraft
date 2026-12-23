// SPDX-License-Identifier: Elastic-2.0

// Package setup holds the steps that turn a host into a runner. The sources it
// installs from are pinned in versions.yaml.
package setup

import (
	_ "embed"
	"fmt"

	"go.yaml.in/yaml/v3"
)

//go:embed versions.yaml
var versionsYAML []byte

// Repository is an apt repository of a third party.
type Repository struct {
	Name           string `yaml:"name"`
	URI            string `yaml:"uri"`
	Suite          string `yaml:"suite"`
	Component      string `yaml:"component"`
	KeyURL         string `yaml:"key_url"`
	KeySHA256      string `yaml:"key_sha256"`
	KeyFingerprint string `yaml:"key_fingerprint"`
	KeyPath        string `yaml:"key_path"`
}

// Package is a package at an exact version.
type Package struct {
	Name    string `yaml:"name"`
	Version string `yaml:"version"`
}

// Archive is one download of a program for one architecture.
type Archive struct {
	URL string `yaml:"url"`
	Sum string `yaml:"sum"`
	// Dir is the folder of the archive that the paths of Files start in, when its
	// name differs between the architectures. Empty is the top of the archive.
	Dir string `yaml:"dir"`
}

// Agent is a program from its vendor: an agent program, uv, mise or gh.
type Agent struct {
	Version string `yaml:"version"`
	// Binary is the name of the link in /usr/local/bin. It is a key of Files.
	Binary string `yaml:"binary"`
	// Files maps the name of each installed file to its path in the archive,
	// below Archive.Dir, which is the same for every architecture.
	Files map[string]string `yaml:"files"`
	// Hash is sha256 or sha512.
	Hash string `yaml:"hash"`
	// Archives maps amd64 or arm64 to the download.
	Archives map[string]Archive `yaml:"archives"`
}

// Versions is the content of versions.yaml.
type Versions struct {
	Repositories []Repository `yaml:"repositories"`
	Packages     []Package    `yaml:"packages"`
	Distribution []string     `yaml:"distribution"`
	Chromium     struct {
		Common []string `yaml:"common"`
		Plain  []string `yaml:"plain"`
		T64    []string `yaml:"t64"`
	} `yaml:"chromium"`
	UV   Agent `yaml:"uv"`
	Mise Agent `yaml:"mise"`
	Gh   Agent `yaml:"gh"`
	// Cosign is one program, not an archive.
	Cosign Agent            `yaml:"cosign"`
	Agents map[string]Agent `yaml:"agents"`
}

// LoadVersions parses the embedded versions.yaml.
func LoadVersions() (Versions, error) {
	var v Versions
	if err := yaml.Unmarshal(versionsYAML, &v); err != nil {
		return Versions{}, fmt.Errorf("read versions.yaml: %w", err)
	}
	return v, nil
}

// Package returns the pinned package of a name.
func (v Versions) Package(name string) (Package, bool) {
	for _, p := range v.Packages {
		if p.Name == name {
			return p, true
		}
	}
	return Package{}, false
}

// ChromiumPackages returns the libraries of Chromium for a release. Debian 13
// and Ubuntu 24.04 and 26.04 use the names with the suffix t64.
func (v Versions) ChromiumPackages(id, versionID string) []string {
	out := append([]string(nil), v.Chromium.Common...)
	if (id == "debian" && versionID == "13") || (id == "ubuntu" && (versionID == "24.04" || versionID == "26.04")) {
		return append(out, v.Chromium.T64...)
	}
	return append(out, v.Chromium.Plain...)
}
