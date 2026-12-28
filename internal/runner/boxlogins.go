// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"

	"github.com/ostendorf-cloud/windkraft/internal/runner/agent"

	"github.com/ostendorf-cloud/windkraft/internal/runner/workspace"
)

// maxLoginFile is the most bytes of a login file the runner copies.
const maxLoginFile = agent.MaxLoginFile

// copiedFile names what the runner copied into the home beside it. It lies
// outside every box.
const copiedFile = "copied.json"

// noteCopies records the files the runner is about to copy into a home, so it
// finds them again after a crash.
func noteCopies(home string, names []string) error {
	data, err := json.Marshal(names)
	if err != nil {
		return err
	}
	return workspace.WriteFileAtomic(filepath.Join(filepath.Dir(home), copiedFile), data)
}

// removeCopies removes from a home what the runner copied into it, for whatever
// program and account: a runner that crashed left it there, and a later run must
// not read it. Nothing is copied back to the host. No box may use the home.
func removeCopies(home string, log *slog.Logger) {
	data, err := os.ReadFile(filepath.Join(filepath.Dir(home), copiedFile))
	if errors.Is(err, fs.ErrNotExist) {
		return
	}
	var names []string
	if err == nil {
		err = json.Unmarshal(data, &names)
	}
	var root *os.Root
	if err == nil {
		root, err = os.OpenRoot(home)
	}
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			log.Warn("the copies in the home of a task are not removed", "home", home, "error", err)
		}
		return
	}
	defer func() { _ = root.Close() }()
	for _, name := range names {
		// The second one is what a crash in the middle of writeInside leaves.
		for _, file := range []string{name, name + ".windkraft"} {
			if err := root.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
				log.Warn("remove a copy from the home of a task", "home", home, "error", err)
			}
		}
	}
}

// Login files are copied into the home of a task at the start of a run and
// removed at its end. A directory shared by the runs would let one leave hooks
// for the next, and a file mounted alone cannot be replaced by a rename, which
// is how some programs store a renewed login.

// loginFile is one login file of a run.
type loginFile struct {
	codex  bool
	create bool
	host   string // the file of the runner user
	name   string // the file in the home of the task, relative to it
}

// loginBox is the login files of one live run.
type loginBox struct {
	group *loginGroup
	home  string
	files []loginFile
	seen  map[string][sha256.Size]byte // by name: what the box or the host held last
	log   *slog.Logger
}

// logins copies renewed logins from a box back to the host and to the other
// boxes that hold the same file.
type (
	logins     struct{ groups sync.Map }
	loginGroup struct {
		mu   sync.Mutex
		live map[*loginBox]bool
	}
)

// add copies the logins of the host into the home of a task.
func (l *logins) add(home string, files []loginFile, log *slog.Logger) (*loginBox, error) {
	key := ""
	if len(files) == 1 && files[0].codex {
		dir := filepath.Dir(files[0].host)
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
			files[0].host = filepath.Join(dir, "auth.json")
		}
		key = dir
	}
	g, _ := l.groups.LoadOrStore(key, &loginGroup{})
	box := &loginBox{group: g.(*loginGroup), home: home, files: files, seen: map[string][sha256.Size]byte{}, log: log}
	root, err := os.OpenRoot(home)
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	group := box.group
	group.mu.Lock()
	defer group.mu.Unlock()
	for _, f := range files {
		var data []byte
		var err error
		if f.codex {
			data, err = hostLogin(f.host)
		} else {
			data, err = os.ReadFile(f.host)
		}
		if errors.Is(err, fs.ErrNotExist) {
			_ = root.Remove(f.name)
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read the login file %s: %w", f.host, err)
		}
		if err := writeInside(root, f.name, data); err != nil {
			return nil, fmt.Errorf("copy the login file %s: %w", f.host, err)
		}
		box.seen[f.name] = sha256.Sum256(data)
	}
	if group.live == nil {
		group.live = map[*loginBox]bool{}
	}
	group.live[box] = true
	return box, nil
}

// sync copies what the program of a box renewed to the host and the other boxes.
func (l *logins) sync(box *loginBox) {
	group := box.group
	group.mu.Lock()
	defer group.mu.Unlock()
	l.syncLocked(box)
}

func (l *logins) syncLocked(box *loginBox) {
	root, err := os.OpenRoot(box.home)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	for _, f := range box.files {
		data, err := readLogin(root, f.name)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			box.log.Warn("a login file of the box is not copied back", "file", f.host, "error", err)
			continue
		}
		sum := sha256.Sum256(data)
		if old, ok := box.seen[f.name]; ok && old == sum {
			continue
		}
		if f.codex {
			if !promote(f, box.seen[f.name], data) {
				continue
			}
		} else {
			// A login the host does not have is one the agent made up.
			if _, err := os.Stat(f.host); err != nil {
				continue
			}
			if err := workspace.WriteFileAtomic(f.host, data); err != nil {
				box.log.Warn("a renewed login is not stored", "file", f.host, "error", err)
				continue
			}
		}
		box.seen[f.name] = sum
		box.log.Info("a renewed login is stored", "file", f.host)
		for other := range box.group.live {
			if other != box {
				other.take(f.host, data)
			}
		}
	}
}

// take gives a box a login another box renewed.
func (b *loginBox) take(host string, data []byte) {
	root, err := os.OpenRoot(b.home)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	for _, f := range b.files {
		if f.host != host {
			continue
		}
		if f.codex {
			lock, err := root.OpenFile(filepath.Join(filepath.Dir(f.name), "auth.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NONBLOCK, 0o600)
			if err != nil {
				return
			}
			defer func() { _ = lock.Close() }()
			if tryLockAuth(lock) != nil {
				return
			}
			current, err := boundedLogin(root, f.name)
			if err != nil || sha256.Sum256(current) != b.seen[f.name] {
				continue
			}
		}
		if err := writeInside(root, f.name, data); err != nil {
			b.log.Warn("a renewed login does not reach the box", "file", host, "error", err)
			continue
		}
		b.seen[f.name] = sha256.Sum256(data)
	}
}

// remove copies a last renewal back and removes the logins from the home.
func (l *logins) remove(box *loginBox) {
	group := box.group
	group.mu.Lock()
	defer group.mu.Unlock()
	l.syncLocked(box)
	delete(group.live, box)
	root, err := os.OpenRoot(box.home)
	if err != nil {
		return
	}
	defer func() { _ = root.Close() }()
	for _, f := range box.files {
		if err := root.Remove(f.name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			box.log.Warn("remove a login file from the home of the task", "error", err)
		}
	}
}

// readLogin reads a login file an agent could write: a regular file of limited
// size that holds JSON. A link never leads out of the home.
func readLogin(root *os.Root, name string) ([]byte, error) {
	data, err := boundedLogin(root, name)
	if err == nil && !json.Valid(data) {
		return nil, errors.New("invalid login JSON")
	}
	return data, err
}

func boundedLogin(root *os.Root, name string) ([]byte, error) {
	f, st, err := openInside(root, name, fs.FileMode.IsRegular)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	if st.Size() > maxLoginFile {
		return nil, errors.New("it is larger than 1 MiB")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxLoginFile+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxLoginFile {
		return nil, errors.New("it is not valid JSON of at most 1 MiB")
	}
	return data, nil
}

// openInside opens a file or a folder below a root an agent writes, when wanted takes its type.
// It follows no link at the name and never blocks, also not on a named pipe. The agent can put
// something else there between the look and the open, so the opened file is checked again.
func openInside(root *os.Root, name string, wanted func(fs.FileMode) bool) (*os.File, fs.FileInfo, error) {
	st, err := root.Lstat(name)
	if err != nil {
		return nil, nil, err
	}
	if !wanted(st.Mode()) {
		return nil, nil, errors.New("it is not of the expected type")
	}
	f, err := root.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, nil, err
	}
	if opened, err := f.Stat(); err != nil || !os.SameFile(st, opened) {
		_ = f.Close()
		return nil, nil, errors.New("it changed while it was opened")
	}
	return f, st, nil
}

// writeInside replaces a file below a root an agent writes. It follows no link
// out of the root and never writes through one: the file is made anew.
func writeInside(root *os.Root, name string, data []byte) error {
	if dir := filepath.Dir(name); dir != "." {
		if err := root.MkdirAll(dir, 0o700); err != nil {
			return err
		}
	}
	tmp := name + ".windkraft"
	_ = root.Remove(tmp)
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = root.Remove(tmp) }()
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Close()); err != nil {
		return err
	}
	return root.Rename(tmp, name)
}

func hostLogin(path string) ([]byte, error) {
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	return boundedLogin(root, filepath.Base(path))
}

// promote compares the snapshot under Codex's own write lock. Only an
// interactive sign-in may create a login that was absent at the start.
func promote(file loginFile, baseline [sha256.Size]byte, data []byte) bool {
	dir := filepath.Dir(file.host)
	root, err := os.OpenRoot(dir)
	if err != nil {
		return false
	}
	defer func() { _ = root.Close() }()
	lock, err := root.OpenFile("auth.lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return false
	}
	defer func() { _ = lock.Close() }()
	if lockAuth(lock) != nil {
		return false
	}
	current, err := hostLogin(file.host)
	if err != nil {
		if !file.create || !errors.Is(err, fs.ErrNotExist) || baseline != ([sha256.Size]byte{}) {
			return false
		}
	} else if sha256.Sum256(current) != baseline {
		return false
	}
	stage, err := os.CreateTemp(dir, ".auth-*")
	if err != nil {
		return false
	}
	defer func() { _ = os.Remove(stage.Name()) }()
	_, err = stage.Write(data)
	if errors.Join(err, stage.Close()) != nil {
		return false
	}
	staged, err := hostLogin(stage.Name())
	return err == nil && sha256.Sum256(staged) == sha256.Sum256(data) && agent.CodexCredential(staged) != "" && os.Rename(stage.Name(), file.host) == nil
}
