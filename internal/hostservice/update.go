// SPDX-License-Identifier: Elastic-2.0

package hostservice

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/ops"
)

const (
	maxArchive  = 200 << 20
	maxBundle   = 1 << 20
	binaryName  = "windkraft-runner"
	cosignName  = "cosign"
	currentName = "current"
)

var semver = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)

// higher reports whether version a comes after version b. A release comes after its pre-releases,
// and pre-releases go by their parts.
func higher(a, b string) (bool, error) {
	x, y := semver.FindStringSubmatch(a), semver.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false, fmt.Errorf("%q and %q are not two release versions", a, b)
	}
	for i := 1; i <= 3; i++ {
		if c := compareParts(x[i], y[i]); c != 0 {
			return c > 0, nil
		}
	}
	switch {
	case x[4] == y[4]:
		return false, nil
	case x[4] == "":
		return true, nil
	case y[4] == "":
		return false, nil
	}
	p, q := strings.Split(x[4], "."), strings.Split(y[4], ".")
	for i := range min(len(p), len(q)) {
		if c := compareParts(p[i], q[i]); c != 0 {
			return c > 0, nil
		}
	}
	return len(p) > len(q), nil
}

func compareParts(a, b string) int {
	x, errX := strconv.Atoi(a)
	y, errY := strconv.Atoi(b)
	if errX == nil && errY == nil {
		return x - y
	}
	return strings.Compare(a, b)
}

// Updater installs a release of the runner program, after the check of its signature.
type Updater struct {
	// Dir holds the versions, the link current and cosign: /opt/windkraft-host.
	Dir string
	// Base is where releases are downloaded from, with a slash at its end.
	Base     string
	Identity string
	Issuer   string
	// Cosign is the pinned download.
	Cosign ops.Cosign
	Client *http.Client
}

// Update installs the version want, which must be higher than current, and makes the link
// current point to it. It changes nothing when a check fails.
func (u *Updater) Update(ctx context.Context, current, want string) error {
	// want comes from the server and goes into paths and an address: only a release version may.
	if !semver.MatchString(want) || strings.Contains(want, "..") {
		return fmt.Errorf("%q is not a release version", want)
	}
	up, err := higher(want, current)
	if err != nil {
		return err
	}
	if !up {
		return fmt.Errorf("the version %s is not higher than %s: the service only goes up", want, current)
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Minute)
	defer cancel()
	cosign, err := u.ensureCosign(ctx)
	if err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(u.Dir, ".download.")
	if err != nil {
		return fmt.Errorf("make a folder for the download: %w", err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	name := fmt.Sprintf("windkraft-runner_%s_linux_%s.tar.gz", want, runtime.GOARCH)
	archive, bundle := filepath.Join(tmp, name), filepath.Join(tmp, name+".sigstore.json")
	if err := u.download(ctx, u.Base+"v"+want+"/"+name, archive, maxArchive); err != nil {
		return err
	}
	if err := u.download(ctx, u.Base+"v"+want+"/"+name+".sigstore.json", bundle, maxBundle); err != nil {
		return err
	}
	verify := exec.CommandContext(ctx, cosign, "verify-blob", "--bundle", bundle, //nolint:gosec // Constants and files of this function.
		"--certificate-identity", u.Identity, "--certificate-oidc-issuer", u.Issuer, archive)
	verify.Env = append(os.Environ(), "TUF_ROOT="+filepath.Join(u.Dir, "sigstore"))
	if out, err := verify.CombinedOutput(); err != nil {
		// Only a cosign that ran to its end and said no speaks against the release.
		if exit := (*exec.ExitError)(nil); !errors.As(err, &exit) || !exit.Exited() {
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			return fmt.Errorf("the signature of %s could not be checked: %w: %s", name, err, strings.TrimSpace(string(out)))
		}
		return fmt.Errorf("the signature of %s is not the one of the release workflow: %s", name, strings.TrimSpace(string(out)))
	}
	program := filepath.Join(tmp, binaryName)
	if err := unpack(archive, program); err != nil {
		return err
	}
	out, err := exec.CommandContext(ctx, program, "version").Output() //nolint:gosec // The verified program.
	if err != nil {
		return fmt.Errorf("run the downloaded program: %w", err)
	}
	if f := strings.Fields(string(out)); len(f) < 2 || f[1] != want {
		return fmt.Errorf("the archive %s does not hold the version %s", name, want)
	}
	dir := filepath.Join(u.Dir, want)
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // Programs are readable.
		return fmt.Errorf("make %s: %w", dir, err)
	}
	if err := os.Rename(program, filepath.Join(dir, binaryName)); err != nil {
		return fmt.Errorf("install the program: %w", err)
	}
	link := filepath.Join(u.Dir, currentName)
	next := filepath.Join(tmp, currentName)
	if err := os.Symlink(dir, next); err != nil {
		return fmt.Errorf("make the link: %w", err)
	}
	if err := os.Rename(next, link); err != nil {
		return fmt.Errorf("switch the link: %w", err)
	}
	return nil
}

// ensureCosign returns the pinned cosign, and downloads it when the one there is another.
func (u *Updater) ensureCosign(ctx context.Context) (string, error) {
	path := filepath.Join(u.Dir, cosignName)
	url, want := u.Cosign.URL[runtime.GOARCH], u.Cosign.SHA256[runtime.GOARCH]
	if url == "" || want == "" {
		return "", fmt.Errorf("no pinned download of cosign for the architecture %s", runtime.GOARCH)
	}
	if fileSum(path) == want {
		return path, nil
	}
	next := path + ".new"
	defer func() { _ = os.Remove(next) }()
	if err := u.download(ctx, url, next, maxArchive); err != nil {
		return "", err
	}
	if fileSum(next) != want {
		return "", errors.New("cosign does not match its pinned checksum")
	}
	if err := os.Chmod(next, 0o755); err != nil { //nolint:gosec // A program.
		return "", err
	}
	return path, os.Rename(next, path)
}

func fileSum(path string) string {
	f, err := os.Open(path) //nolint:gosec // A file of the service.
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func (u *Updater) download(ctx context.Context, url, path string, limit int64) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	client := u.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download %s: HTTP status %d", url, resp.StatusCode)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600) //nolint:gosec // A file of the service.
	if err != nil {
		return err
	}
	n, err := io.Copy(f, io.LimitReader(resp.Body, limit+1))
	if err := errors.Join(err, f.Close()); err != nil {
		return fmt.Errorf("download %s: %w", url, err)
	}
	if n > limit {
		return fmt.Errorf("download %s: the file is too large", url)
	}
	return nil
}

// unpack writes the runner program of an archive of a release to path.
func unpack(archive, path string) error {
	f, err := os.Open(archive) //nolint:gosec // The verified download.
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("unpack the archive: %w", err)
	}
	r := tar.NewReader(gz)
	for {
		h, err := r.Next()
		if err != nil {
			return fmt.Errorf("the archive holds no %s: %w", binaryName, err)
		}
		if h.Name != binaryName || h.Typeflag != tar.TypeReg {
			continue
		}
		out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755) //nolint:gosec // A program.
		if err != nil {
			return err
		}
		_, err = io.Copy(out, io.LimitReader(r, maxArchive))
		return errors.Join(err, out.Close())
	}
}
