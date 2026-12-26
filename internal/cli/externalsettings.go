// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
)

// The settings of Claude Code are a file of the person. A change keeps every
// other entry, the order of the keys, the mode and a symbolic link.

// hookEvents are the events that report: the end of a turn and of a session.
var hookEvents = []string{"Stop", "SessionEnd"}

// hookArgs are the arguments that mark a hook as one of a setup, before the
// path of its config file.
var hookArgs = []string{"usage", "external", "hook", "--config"}

// object is a JSON object that keeps the order of its keys and the text of its
// values.
type object []member

type member struct {
	key   string
	value json.RawMessage
}

func parseObject(data []byte) (object, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var out object
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, errors.New("not valid JSON")
		}
		key, ok := t.(string)
		var value json.RawMessage
		if !ok || dec.Decode(&value) != nil {
			return nil, errors.New("not valid JSON")
		}
		out = append(out, member{key, value})
	}
	if _, err := dec.Token(); err != nil {
		return nil, errors.New("not valid JSON")
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, errors.New("not valid JSON")
	}
	return out, nil
}

// index is the place of the last member with the key, which is the one that
// counts, or -1.
func (o object) index(key string) int {
	for i := len(o) - 1; i >= 0; i-- {
		if o[i].key == key {
			return i
		}
	}
	return -1
}

func (o object) get(key string) (json.RawMessage, bool) {
	if i := o.index(key); i >= 0 {
		return o[i].value, true
	}
	return nil, false
}

// set replaces the value of a key where it stands, or appends it.
func (o object) set(key string, value json.RawMessage) object {
	if i := o.index(key); i >= 0 {
		o[i].value = value
		return o
	}
	return append(o, member{key, value})
}

func (o object) drop(key string) object {
	return slices.DeleteFunc(o, func(m member) bool { return m.key == key })
}

// encode writes a value without the escapes of HTML, which would change the
// text of a command.
func encode(v any) json.RawMessage {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	// The values are strings, numbers and raw JSON that was read before.
	_ = enc.Encode(v)
	return bytes.TrimRight(b.Bytes(), "\n")
}

func (o object) raw() json.RawMessage {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, m := range o {
		if i > 0 {
			b.WriteByte(',')
		}
		b.Write(encode(m.key))
		b.WriteByte(':')
		b.Write(m.value)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func rawList(list []json.RawMessage) json.RawMessage {
	return append(append(json.RawMessage{'['}, bytes.Join(rawBytes(list), []byte{','})...), ']')
}

func rawBytes(list []json.RawMessage) [][]byte {
	out := make([][]byte, len(list))
	for i, v := range list {
		out[i] = v
	}
	return out
}

// settingsFile is the settings.json of a folder of Claude Code, behind its
// symbolic links.
type settingsFile struct{ path string }

func hooksFile(claudeDir string) (settingsFile, error) {
	path := filepath.Join(claudeDir, "settings.json")
	// A link to a file that does not exist yet is followed too.
	for range 40 {
		info, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) || (err == nil && info.Mode()&fs.ModeSymlink == 0) {
			return settingsFile{path}, nil
		}
		if err != nil {
			return settingsFile{}, fmt.Errorf("read the settings of Claude Code: %w", err)
		}
		target, err := os.Readlink(path)
		if err != nil {
			return settingsFile{}, fmt.Errorf("read the settings of Claude Code: %w", err)
		}
		if !filepath.IsAbs(target) {
			target = filepath.Join(filepath.Dir(path), target)
		}
		path = target
	}
	return settingsFile{}, fmt.Errorf("%s has too many symbolic links", path)
}

// read gives the settings and the mode of the file. A missing or empty file has
// no entry.
func (f settingsFile) read() (object, fs.FileMode, error) {
	mode := fs.FileMode(0o600)
	data, err := os.ReadFile(f.path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, mode, nil
	}
	if err != nil {
		return nil, mode, fmt.Errorf("read the settings of Claude Code: %w", err)
	}
	if info, err := os.Stat(f.path); err == nil {
		mode = info.Mode().Perm()
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, mode, nil
	}
	o, err := parseObject(data)
	if err != nil {
		return nil, mode, fmt.Errorf("%s is %w: nothing was changed", f.path, err)
	}
	// The hooks have to be readable as well, or nothing is written.
	if _, err := hooksOf(o); err != nil {
		return nil, mode, fmt.Errorf("%s: %w: nothing was changed", f.path, err)
	}
	return o, mode, nil
}

// eventHooks are the groups of hooks of each of the two events.
type eventHooks struct {
	all    object
	groups map[string][]json.RawMessage
}

func hooksOf(settings object) (eventHooks, error) {
	out := eventHooks{groups: map[string][]json.RawMessage{}}
	raw, ok := settings.get("hooks")
	if !ok {
		return out, nil
	}
	all, err := parseObject(raw)
	if err != nil {
		return out, errors.New("hooks is not an object")
	}
	out.all = all
	for _, event := range hookEvents {
		if raw, ok := all.get(event); ok {
			var list []json.RawMessage
			if err := json.Unmarshal(raw, &list); err != nil {
				return out, fmt.Errorf("hooks.%s is not a list", event)
			}
			out.groups[event] = list
		}
	}
	return out, nil
}

// isOwn reports whether a hook is one of the setup, with whatever program.
func isOwn(hook json.RawMessage, setupPath string) bool {
	var h struct {
		Args []string `json:"args"`
	}
	return json.Unmarshal(hook, &h) == nil && len(h.Args) == len(hookArgs)+1 &&
		slices.Equal(h.Args[:len(hookArgs)], hookArgs) && h.Args[len(hookArgs)] == setupPath
}

// without removes the hooks of the setup from the groups. A group that held
// nothing else goes away.
func without(groups []json.RawMessage, setupPath string) (out []json.RawMessage, removed bool) {
	for _, raw := range groups {
		group, err := parseObject(raw)
		if err != nil {
			out = append(out, raw)
			continue
		}
		list, ok := group.get("hooks")
		var hooks []json.RawMessage
		if !ok || json.Unmarshal(list, &hooks) != nil {
			out = append(out, raw)
			continue
		}
		kept := slices.DeleteFunc(slices.Clone(hooks), func(h json.RawMessage) bool { return isOwn(h, setupPath) })
		switch {
		case len(kept) == len(hooks):
			out = append(out, raw)
		case len(kept) > 0:
			out, removed = append(out, group.set("hooks", rawList(kept)).raw()), true
		default:
			removed = true
		}
	}
	return out, removed
}

// commandHook is the hook of one event. args makes Claude Code start the program
// without a shell.
type commandHook struct {
	Type    string   `json:"type"`
	Command string   `json:"command"`
	Args    []string `json:"args"`
	Timeout int      `json:"timeout"`
	Async   bool     `json:"async,omitempty"`
}

// set puts one hook of the setup on each event.
func (f settingsFile) set(program, setupPath string) error {
	settings, mode, err := f.read()
	if err != nil {
		return err
	}
	hooks, err := hooksOf(settings)
	if err != nil {
		return err
	}
	for _, event := range hookEvents {
		groups, _ := without(hooks.groups[event], setupPath)
		hook := commandHook{Type: "command", Command: program, Args: append(slices.Clone(hookArgs), setupPath), Timeout: 5, Async: event == "Stop"}
		groups = append(groups, object{{"hooks", rawList([]json.RawMessage{encode(hook)})}}.raw())
		hooks.all = hooks.all.set(event, rawList(groups))
	}
	return f.write(settings.set("hooks", hooks.all.raw()), mode)
}

// remove takes the hooks of the setup out and reports whether there were any.
func (f settingsFile) remove(setupPath string) (bool, error) {
	settings, mode, err := f.read()
	if err != nil {
		return false, err
	}
	hooks, err := hooksOf(settings)
	if err != nil {
		return false, err
	}
	removed := false
	for _, event := range hookEvents {
		groups, gone := without(hooks.groups[event], setupPath)
		if !gone {
			continue
		}
		removed = true
		if len(groups) == 0 {
			hooks.all = hooks.all.drop(event)
		} else {
			hooks.all = hooks.all.set(event, rawList(groups))
		}
	}
	if !removed {
		return false, nil
	}
	if len(hooks.all) == 0 {
		settings = settings.drop("hooks")
	} else {
		settings = settings.set("hooks", hooks.all.raw())
	}
	return true, f.write(settings, mode)
}

func (f settingsFile) installed(setupPath string) (bool, error) {
	settings, _, err := f.read()
	if err != nil {
		return false, err
	}
	hooks, err := hooksOf(settings)
	if err != nil {
		return false, err
	}
	for _, event := range hookEvents {
		if _, found := without(hooks.groups[event], setupPath); !found {
			return false, nil
		}
	}
	return true, nil
}

// write replaces the file through a temporary file and a rename.
func (f settingsFile) write(settings object, mode fs.FileMode) (err error) {
	var b bytes.Buffer
	if err := json.Indent(&b, settings.raw(), "", "  "); err != nil {
		return fmt.Errorf("format the settings of Claude Code: %w", err)
	}
	b.WriteByte('\n')
	dir := filepath.Dir(f.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("write the settings of Claude Code: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".settings-*")
	if err != nil {
		return fmt.Errorf("write the settings of Claude Code: %w", err)
	}
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(tmp.Name())
			err = fmt.Errorf("write the settings of Claude Code: %w", err)
		}
	}()
	if _, err := tmp.Write(b.Bytes()); err != nil {
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.path)
}
