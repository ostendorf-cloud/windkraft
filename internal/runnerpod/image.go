// SPDX-License-Identifier: Elastic-2.0

package runnerpod

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// claudePackage is the apt package and the apt repository of Claude Code. The
// image has the repository and not the package: the pod downloads it.
const claudePackage = "claude-code"

// The release of the base image, for the names of the libraries of Chromium.
const imageID, imageRelease = "debian", "13"

// The packages of the image beside the ones of a host. tini is process 1 of the
// pod. ssh-keygen of openssh-client signs commits with an SSH key.
var imageOnly = []string{"tini", "openssh-client"}

// maxKeyBytes is far more than a repository key.
const maxKeyBytes = 1 << 20

// ImageOptions are the inputs of Image.
type ImageOptions struct {
	Versions setup.Versions
	// Arch is amd64 or arm64.
	Arch string
	// Root is the root of the file system to write to. Empty is "/".
	Root   string
	Client *http.Client
	Run    Exec
	Log    *slog.Logger
}

func sourcesPath(root, name string) string {
	return filepath.Join(root, "/etc/apt/sources.list.d", "windkraft-"+name+".sources")
}

// Image writes the apt repositories of third parties with their checked keys,
// installs the packages of the image and puts uv, mise and gh into
// /usr/local/bin. It runs as root in the build.
//
// It installs ca-certificates first, from the repositories of the base image: apt
// cannot check an https repository without it, and the base image lacks it.
func Image(ctx context.Context, o ImageOptions) error {
	root := o.Root
	if root == "" {
		root = "/"
	}
	// Before any work: a missing pin fails the build at once.
	programs := []struct {
		name string
		setup.Agent
	}{{"uv", o.Versions.UV}, {"mise", o.Versions.Mise}, {"gh", o.Versions.Gh}}
	for _, p := range programs {
		if _, ok := p.Archives[o.Arch]; !ok {
			return fmt.Errorf("there is no pinned download of %s for the architecture %q", p.name, o.Arch)
		}
	}

	if err := aptUpdate(ctx, o.Run); err != nil {
		return err
	}
	if err := aptInstall(ctx, o.Run, "ca-certificates"); err != nil {
		return err
	}
	for _, r := range o.Versions.Repositories {
		key, err := fetchKey(ctx, o.Client, r.KeyURL)
		if err != nil {
			return fmt.Errorf("download the key of the repository %s: %w", r.Name, err)
		}
		if sum := sha256.Sum256(key); hex.EncodeToString(sum[:]) != r.KeySHA256 {
			return fmt.Errorf("the key of the repository %s does not match the pinned SHA-256 %s", r.Name, r.KeySHA256)
		}
		source := fmt.Appendf(nil, "Types: deb\nURIs: %s\nSuites: %s\nComponents: %s\nSigned-By: %s\n", r.URI, r.Suite, r.Component, r.KeyPath)
		for path, content := range map[string][]byte{filepath.Join(root, r.KeyPath): key, sourcesPath(root, r.Name): source} {
			// apt reads both as its own user, so they are readable by all.
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil { //nolint:gosec // a system directory of apt
				return fmt.Errorf("make the directory of %s: %w", path, err)
			}
			if err := writeFile(path, 0o644, content); err != nil {
				return err
			}
		}
	}

	var packages []string
	for _, p := range o.Versions.Packages {
		if p.Name != claudePackage {
			packages = append(packages, p.Name+"="+p.Version)
		}
	}
	packages = append(packages, o.Versions.Distribution...)
	packages = append(packages, o.Versions.ChromiumPackages(imageID, imageRelease)...)
	packages = append(packages, imageOnly...)

	logger(o.Log).Info("installing packages", "count", len(packages))
	if err := aptUpdate(ctx, o.Run); err != nil {
		return err
	}
	if err := aptInstall(ctx, o.Run, packages...); err != nil {
		return err
	}
	if err := run(ctx, o.Run, "", "apt-get", "clean"); err != nil {
		return err
	}
	bin := filepath.Join(root, "usr", "local", "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil { //nolint:gosec // a system directory
		return fmt.Errorf("make %s: %w", bin, err)
	}
	for _, p := range programs {
		if err := fetchArchive(ctx, o.Client, p.Agent, p.Archives[o.Arch], bin); err != nil {
			return fmt.Errorf("install %s %s: %w", p.name, p.Version, err)
		}
	}
	return nil
}

// aptUpdate loads the lists of every repository. Without the error mode a
// repository apt cannot read is only a warning, and the install then reports
// that its packages do not exist.
func aptUpdate(ctx context.Context, ex Exec) error {
	return run(ctx, ex, "", "apt-get", "-o", "APT::Update::Error-Mode=any", "update")
}

func aptInstall(ctx context.Context, ex Exec, packages ...string) error {
	return run(ctx, ex, "", "apt-get", append([]string{"install", "-y", "--no-install-recommends"}, packages...)...)
}

func fetchKey(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	body, err := get(ctx, client, url)
	if err != nil {
		return nil, err
	}
	defer func() { _ = body.Close() }()
	return io.ReadAll(io.LimitReader(body, maxKeyBytes))
}

// get opens the answer of a download.
func get(ctx context.Context, client *http.Client, url string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusOK {
		_ = res.Body.Close()
		return nil, fmt.Errorf("%s answered %s", url, res.Status)
	}
	return res.Body, nil
}
