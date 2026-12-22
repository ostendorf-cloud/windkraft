// SPDX-License-Identifier: Elastic-2.0

package runnerpod

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
)

// errChecksum is a download that is not the pinned one. A repeat does not help.
var errChecksum = errors.New("the download does not match the pinned checksum")

// program is an agent program the pod installs.
type program struct {
	// name is the directory below agents, binary the program and the name of the link.
	name, version, binary string
	// files are the files the program needs, binary among them.
	files []string
	// fetch puts the files into the directory.
	fetch func(ctx context.Context, dir string) error
}

func (o PrepareOptions) programs() ([]program, error) {
	var out []program
	if o.Claude {
		claude, ok := o.Versions.Package(claudePackage)
		if !ok {
			return nil, fmt.Errorf("there is no pinned version of %s", claudePackage)
		}
		out = append(out, program{name: "claude", version: claude.Version, binary: "claude", files: []string{"claude"}, fetch: func(ctx context.Context, dir string) error {
			return o.fetchClaude(ctx, claude, dir)
		}})
	}
	for _, a := range []struct {
		name string
		on   bool
	}{{"codex", o.Codex}, {"antigravity", o.Antigravity}} {
		if !a.on {
			continue
		}
		agent, ok := o.Versions.Agents[a.name]
		if !ok {
			return nil, fmt.Errorf("there is no pinned version of %s", a.name)
		}
		archive, ok := agent.Archives[o.Arch]
		if !ok {
			return nil, fmt.Errorf("there is no pinned download of %s for the architecture %s", a.name, o.Arch)
		}
		out = append(out, program{name: a.name, version: agent.Version, binary: agent.Binary, files: slices.Sorted(maps.Keys(agent.Files)), fetch: func(ctx context.Context, dir string) error {
			return fetchArchive(ctx, o.Client, agent, archive, dir)
		}})
	}
	return out, nil
}

// removeDisabled removes the programs that are switched off, which an earlier
// start may have installed.
func (o PrepareOptions) removeDisabled(agents string) error {
	// binaries maps the directory of each program that is off to the name of its link.
	binaries := map[string]string{}
	// Claude Code is a package, so Versions.Agents does not name it.
	if !o.Claude {
		binaries["claude"] = "claude"
	}
	for name, on := range map[string]bool{"codex": o.Codex, "antigravity": o.Antigravity} {
		if agent, ok := o.Versions.Agents[name]; ok && !on {
			binaries[name] = agent.Binary
		}
	}
	for name, binary := range binaries {
		for _, path := range []string{filepath.Join(agents, "bin", binary), filepath.Join(agents, name)} {
			if err := os.RemoveAll(path); err != nil {
				return fmt.Errorf("remove %s, which is switched off: %w", name, err)
			}
		}
	}
	return nil
}

// install brings one program to its pinned version below agents and links it
// in agents/bin. A version appears with one rename, so a broken download leaves
// nothing half done.
func (o PrepareOptions) install(ctx context.Context, agents string, p program) error {
	log := logger(o.Log).With("program", p.name, "version", p.version)
	home := filepath.Join(agents, p.name)
	target := filepath.Join(home, p.version)
	if err := os.MkdirAll(home, 0o755); err != nil { //nolint:gosec // the programs hold no secret
		return fmt.Errorf("make %s: %w", home, err)
	}
	if isComplete(target, p.files) {
		log.Info("already installed")
	} else {
		// What an earlier start left behind.
		if err := removeOthers(home, ""); err != nil {
			return err
		}
		log.Info("downloading")
		err := o.retry(ctx, func() error {
			staging, err := os.MkdirTemp(home, ".partial-*")
			if err != nil {
				return err
			}
			defer func() { _ = os.RemoveAll(staging) }()
			if err := p.fetch(ctx, staging); err != nil {
				return err
			}
			if err := os.Chmod(staging, 0o755); err != nil { //nolint:gosec // the programs hold no secret
				return err
			}
			if err := os.RemoveAll(target); err != nil {
				return err
			}
			return os.Rename(staging, target)
		})
		if err != nil {
			return fmt.Errorf("install %s %s: %w", p.name, p.version, err)
		}
		log.Info("installed")
	}
	if err := link(filepath.Join(agents, "bin"), p.binary, filepath.Join("..", p.name, p.version, p.binary)); err != nil {
		return err
	}
	return removeOthers(home, p.version)
}

// isComplete reports whether the directory holds every file as a program.
func isComplete(dir string, files []string) bool {
	return !slices.ContainsFunc(files, func(name string) bool { return !isProgram(filepath.Join(dir, name)) })
}

func isProgram(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

// removeOthers removes every entry of a directory but the one to keep.
func removeOthers(dir, keep string) error {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return fmt.Errorf("list %s: %w", dir, err)
	}
	for _, e := range entries {
		if e.Name() == keep {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
			return fmt.Errorf("remove an old version in %s: %w", dir, err)
		}
	}
	return nil
}

// link points dir/name at the target, in one step. The target is relative: the
// runner container mounts the programs at another path than the init container.
func link(dir, name, target string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil { //nolint:gosec // the programs hold no secret
		return fmt.Errorf("make %s: %w", dir, err)
	}
	next := filepath.Join(dir, "."+name)
	if err := os.Remove(next); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("link %s: %w", name, err)
	}
	if err := os.Symlink(target, next); err != nil {
		return fmt.Errorf("link %s: %w", name, err)
	}
	if err := os.Rename(next, filepath.Join(dir, name)); err != nil {
		return fmt.Errorf("link %s: %w", name, err)
	}
	return nil
}

// retry repeats a download for a while: a network policy can hold a new pod back
// for some seconds.
func (o PrepareOptions) retry(ctx context.Context, f func() error) error {
	start := time.Now()
	for {
		err := f()
		if err == nil || errors.Is(err, errChecksum) || time.Since(start) >= o.RetryFor {
			return err
		}
		logger(o.Log).Warn("the download failed, trying again", "error", err.Error())
		select {
		case <-ctx.Done():
			return errors.Join(err, ctx.Err())
		case <-time.After(o.RetryPause):
		}
	}
}

// fetchClaude downloads the package of Claude Code with apt, which checks the
// signature of the repository, and unpacks it. Neither needs root: lists and
// cache are in a temporary folder.
func (o PrepareOptions) fetchClaude(ctx context.Context, pkg setup.Package, dir string) error {
	tmp, err := os.MkdirTemp("", "claude-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	state, cache, download := filepath.Join(tmp, "state"), filepath.Join(tmp, "cache"), filepath.Join(tmp, "download")
	for _, d := range []string{filepath.Join(state, "lists", "partial"), filepath.Join(cache, "archives", "partial"), download} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	root := o.Root
	if root == "" {
		root = "/"
	}
	options := []string{
		"-o", "Dir::Etc::SourceList=" + sourcesPath(root, claudePackage),
		"-o", "Dir::Etc::SourceParts=-",
		"-o", "Dir::State=" + state,
		"-o", "Dir::State::status=" + filepath.Join(root, "var/lib/dpkg/status"),
		"-o", "Dir::Cache=" + cache,
		"-o", "Debug::NoLocking=1",
		// Without it a failed fetch of the lists is only a warning.
		"-o", "APT::Update::Error-Mode=any",
	}
	if err := run(ctx, o.Run, download, "apt-get", append(options, "update")...); err != nil {
		return err
	}
	if err := run(ctx, o.Run, download, "apt-get", append(options, "download", pkg.Name+"="+pkg.Version)...); err != nil {
		return err
	}
	debs, err := filepath.Glob(filepath.Join(download, "*.deb"))
	if err != nil || len(debs) != 1 {
		return fmt.Errorf("apt-get downloaded %d packages, not one", len(debs))
	}
	// Unpack on the volume, beside the target.
	unpacked := filepath.Join(dir, "package")
	if err := run(ctx, o.Run, "", "dpkg-deb", "-x", debs[0], unpacked); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(unpacked, "usr", "bin", "claude"), filepath.Join(dir, "claude")); err != nil {
		return fmt.Errorf("the package has no program usr/bin/claude: %w", err)
	}
	return os.RemoveAll(unpacked)
}

// fetchArchive downloads a pinned archive, checks it and takes the files out.
func fetchArchive(ctx context.Context, client *http.Client, agent setup.Agent, a setup.Archive, dir string) error {
	var h hash.Hash
	switch agent.Hash {
	case "sha256":
		h = sha256.New()
	case "sha512":
		h = sha512.New()
	default:
		return fmt.Errorf("unknown hash %q", agent.Hash)
	}
	body, err := get(ctx, client, a.URL)
	if err != nil {
		return err
	}
	defer func() { _ = body.Close() }()
	archive, err := os.CreateTemp("", "archive-*")
	if err != nil {
		return err
	}
	defer func() { _ = errors.Join(archive.Close(), os.Remove(archive.Name())) }()
	if _, err := io.Copy(io.MultiWriter(archive, h), body); err != nil {
		return fmt.Errorf("download %s: %w", a.URL, err)
	}
	if hex.EncodeToString(h.Sum(nil)) != a.Sum {
		return fmt.Errorf("%s: %w (%s)", a.URL, errChecksum, strings.ToUpper(agent.Hash))
	}
	if _, err := archive.Seek(0, io.SeekStart); err != nil {
		return err
	}
	targets := map[string]string{}
	for name, member := range agent.Files {
		targets[path.Join(a.Dir, member)] = filepath.Join(dir, name)
	}
	return extract(archive, targets)
}

// extract writes files of a tar.gz as programs, in one pass. targets maps the
// path of each file in the archive to where it goes.
func extract(archive io.Reader, targets map[string]string) error {
	zipped, err := gzip.NewReader(archive)
	if err != nil {
		return fmt.Errorf("read the archive: %w", err)
	}
	files := tar.NewReader(zipped)
	missing := maps.Clone(targets)
	for len(missing) > 0 {
		h, err := files.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("the archive has no file %s", slices.Sorted(maps.Keys(missing))[0])
		}
		if err != nil {
			return fmt.Errorf("read the archive: %w", err)
		}
		member := strings.TrimPrefix(h.Name, "./")
		target, wanted := missing[member]
		if h.Typeflag != tar.TypeReg || !wanted {
			continue
		}
		if err := writeProgram(target, files); err != nil {
			return err
		}
		delete(missing, member)
	}
	return nil
}

func writeProgram(target string, content io.Reader) error {
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o755) //nolint:gosec // a path below the staging directory
	if err != nil {
		return err
	}
	_, cerr := io.Copy(out, content) //nolint:gosec // the archive has the pinned checksum
	return errors.Join(cerr, out.Chmod(0o755), out.Close())
}
