// SPDX-License-Identifier: Elastic-2.0

package hetznertest

import (
	"bytes"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"go.yaml.in/yaml/v4"
	"golang.org/x/crypto/ssh"
)

// Address is the address of the server that the stand-in of hcloud buys.
const Address = "192.0.2.10"

// addressFile names the test that answers for a stand-in, beside the program.
const addressFile = "answers-at"

// Call is one start of hcloud or ssh.
type Call struct {
	Program string
	Args    []string
	Env     []string
	Stdin   string
	// File is the content of the file the arguments name, a public key or the known hosts. It is
	// empty when the program could not read it.
	File string
}

// Line is the call on one line, without its standard input.
func (c Call) Line() string { return c.Program + " " + strings.Join(c.Args, " ") }

// Answer is what a program prints and how it ends.
type Answer struct {
	Stdout, Stderr string
	Code           int
}

// RunProgram is the program hcloud or ssh when the test binary was started under that name: it hands
// its call to the test and prints the answer. Otherwise it does nothing. Call it first in TestMain.
func RunProgram() {
	name := filepath.Base(os.Args[0])
	if name != "hcloud" && name != "ssh" {
		return
	}
	fail := func(err error) {
		_, _ = fmt.Fprintln(os.Stderr, "the stand-in failed:", err)
		os.Exit(99)
	}
	address, err := os.ReadFile(filepath.Join(filepath.Dir(os.Args[0]), addressFile)) //nolint:gosec // The folder of the test that started this.
	if err != nil {
		fail(err)
	}
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		fail(err)
	}
	// The program opens its files itself, as the real one does. The test opens no path that a call names.
	var file []byte
	if path := fileOf(os.Args[1:]); path != "" {
		file, _ = os.ReadFile(path) //nolint:gosec // The file of the command under test.
	}
	body, err := json.Marshal(Call{Program: name, Args: os.Args[1:], Env: os.Environ(), Stdin: string(stdin), File: string(file)})
	if err != nil {
		fail(err)
	}
	res, err := http.Post(string(address), "application/json", bytes.NewReader(body)) //nolint:gosec,noctx // The address of the test that started this.
	if err != nil {
		fail(err)
	}
	defer func() { _ = res.Body.Close() }()
	var a Answer
	if err := json.NewDecoder(res.Body).Decode(&a); err != nil {
		fail(err)
	}
	_, _ = os.Stdout.WriteString(a.Stdout)
	_, _ = os.Stderr.WriteString(a.Stderr)
	os.Exit(a.Code) //nolint:gocritic // Nothing is left to close.
}

// Computer is the computer of a person who rents a server: it has the programs hcloud and ssh, whose
// context reaches Project, and one machine that hcloud bought.
type Computer struct {
	// Bin is the folder of the programs, for the PATH.
	Bin     string
	Project *Cloud
	t       *testing.T

	mu    sync.Mutex
	calls []Call
	// before answers a call in place of the stand-in when it returns an answer.
	before func(Call) *Answer
	// after runs once the stand-in did its work, and can replace its answer.
	after func(Call) *Answer
	// enroll is the install script on the machine.
	enroll func(address, token string) error
	// closed is how often the machine still refuses the connection.
	closed int
	// shown is the host key the machine shows, next the one that waits to be used.
	shown, next string
}

// NewComputer makes a computer whose context of hcloud belongs to a project.
func NewComputer(t *testing.T, project *Cloud) *Computer {
	t.Helper()
	c := &Computer{Bin: t.TempDir(), Project: project, t: t, enroll: func(string, string) error { return nil }}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"hcloud", "ssh"} {
		if err := os.Symlink(self, filepath.Join(c.Bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	path := "/" + uuid.NewString()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var call Call
		if r.URL.Path != path || json.NewDecoder(r.Body).Decode(&call) != nil {
			http.NotFound(w, r)
			return
		}
		answer(w, c.answer(call))
	}))
	t.Cleanup(srv.Close)
	if err := os.WriteFile(filepath.Join(c.Bin, addressFile), []byte(srv.URL+path), 0o600); err != nil {
		t.Fatal(err)
	}
	return c
}

// Before sets what answers a call in place of the stand-in. Nil lets the stand-in do it.
func (c *Computer) Before(f func(Call) *Answer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.before = f
}

// After sets what replaces the answer of a call that did its work, such as a connection that broke.
func (c *Computer) After(f func(Call) *Answer) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.after = f
}

// OnEnroll sets what the install script does on the machine.
func (c *Computer) OnEnroll(f func(address, token string) error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.enroll = f
}

// Booting makes the machine refuse the next n connections.
func (c *Computer) Booting(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = n
}

// Replaced puts another machine at the address: it shows a host key nobody knows.
func (c *Computer) Replaced() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.shown = newKey(c.t)
}

// Calls lists the calls so far.
func (c *Computer) Calls() []Call {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.calls)
}

// Called tells whether a program was started with these words in its line.
func (c *Computer) Called(words string) bool {
	return slices.ContainsFunc(c.Calls(), func(call Call) bool { return strings.Contains(call.Line(), words) })
}

func (c *Computer) answer(call Call) Answer {
	c.mu.Lock()
	c.calls = append(c.calls, call)
	before, after := c.before, c.after
	c.mu.Unlock()
	if before != nil {
		if a := before(call); a != nil {
			return *a
		}
	}
	var out Answer
	if call.Program == "ssh" {
		out = c.ssh(call)
	} else {
		out = c.hcloud(call)
	}
	if after != nil {
		if a := after(call); a != nil {
			return *a
		}
	}
	return out
}

// option returns the value after an option.
func option(args []string, name string) string {
	if i := slices.Index(args, name); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

// fileOf returns the path of the file that the arguments of hcloud or ssh name.
func fileOf(args []string) string {
	for _, a := range args {
		if v, ok := strings.CutPrefix(a, "UserKnownHostsFile="); ok {
			return strings.ReplaceAll(strings.Trim(v, `"`), "%%", "%")
		}
	}
	return option(args, "--public-key-from-file")
}

func number(s string) int64 {
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return 0
	}
	return n
}

func jsonAnswer(v any) Answer {
	data, err := json.Marshal(v)
	if err != nil {
		return Answer{Stderr: err.Error(), Code: 1}
	}
	return Answer{Stdout: string(data)}
}

// object is JSON of hcloud.
type object map[string]any

func (c *Computer) hcloud(call Call) Answer {
	args := call.Args
	if len(args) > 1 && args[0] == "--context" {
		args = args[2:]
	}
	if len(args) < 2 {
		return Answer{Stderr: "hcloud: no command", Code: 1}
	}
	_, rental, _ := strings.Cut(option(args, "--label"), "=")
	switch args[0] + " " + args[1] {
	case "firewall create":
		return jsonAnswer(object{"firewall": object{"id": c.Project.Add(Firewalls, rental)}})
	case "firewall delete":
		c.Project.Drop(Firewalls, number(args[2]))
		return Answer{}
	case "ssh-key list":
		list := []object{}
		c.Project.mu.Lock()
		for id, k := range c.Project.all[SSHKeys] {
			list = append(list, object{"id": id, "fingerprint": k.fingerprint})
		}
		c.Project.mu.Unlock()
		return jsonAnswer(list)
	case "ssh-key create":
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(call.File)) //nolint:dogsled // Only the key counts.
		if err != nil {
			return Answer{Stderr: err.Error(), Code: 1}
		}
		return jsonAnswer(object{"ssh_key": object{"id": c.Project.AddSSHKey(rental, ssh.FingerprintLegacyMD5(key))}})
	case "server create":
		return c.buyServer(args, rental, call.Stdin)
	}
	c.t.Errorf("the stand-in of hcloud does not know %s", call.Line())
	return Answer{Stderr: "hcloud: unknown command", Code: 1}
}

func (c *Computer) buyServer(args []string, rental, userData string) Answer {
	var data struct {
		SSHKeys struct {
			Private string `yaml:"ed25519_private"`
			Public  string `yaml:"ed25519_public"`
		} `yaml:"ssh_keys"`
	}
	if err := yaml.Unmarshal([]byte(userData), &data); err != nil || !strings.HasPrefix(userData, "#cloud-config\n") {
		c.t.Errorf("the cloud-init data is not valid: %v", err)
	}
	signer, err := ssh.ParsePrivateKey([]byte(data.SSHKeys.Private))
	if err != nil {
		c.t.Errorf("the cloud-init data has no host key: %v", err)
		return Answer{Code: 1}
	}
	public := line(signer.PublicKey())
	if public != data.SSHKeys.Public {
		c.t.Errorf("the public host key %q does not belong to the private one", data.SSHKeys.Public)
	}
	c.mu.Lock()
	c.shown, c.next = public, ""
	c.mu.Unlock()
	id := c.Project.AddServer(rental, number(option(args, "--firewall")), time.Now())
	return jsonAnswer(object{
		"server":        object{"id": id, "public_net": object{"ipv4": object{"ip": Address}}},
		"root_password": "canary-root-password",
	})
}

func newKey(t *testing.T) string {
	public, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Errorf("make a host key: %v", err)
		return ""
	}
	key, err := ssh.NewPublicKey(public)
	if err != nil {
		t.Errorf("encode a host key: %v", err)
		return ""
	}
	return line(key)
}

func line(key ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

var installAddress = regexp.MustCompile(`'(https?://[^']+)'`)

// ssh is the client and the machine in one: it compares the host key of the machine with the file of
// known hosts as ssh does, and does what the scripts of a rental do.
func (c *Computer) ssh(call Call) Answer {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(call.Args) < 2 || !slices.Contains(call.Args, "StrictHostKeyChecking=yes") {
		c.t.Errorf("ssh does not check the host key: %s", call.Line())
		return Answer{Code: 255}
	}
	script, target := call.Args[len(call.Args)-1], call.Args[len(call.Args)-2]
	if target != "root@"+Address || c.shown == "" {
		c.t.Errorf("ssh goes to %s, where no machine is", target)
		return Answer{Code: 255}
	}
	if c.closed > 0 {
		c.closed--
		return Answer{Stderr: "ssh: connect to host " + Address + " port 22: Connection refused", Code: 255}
	}
	if !slices.Contains(strings.Split(call.File, "\n"), Address+" "+c.shown) {
		return Answer{Stderr: "No ED25519 host key is known for " + Address + " and you have requested strict checking.\nHost key verification failed.", Code: 255}
	}
	switch {
	case strings.Contains(script, "--token-stdin"):
		m := installAddress.FindStringSubmatch(script)
		if m == nil {
			return Answer{Stderr: "curl: no address", Code: 2}
		}
		enroll := c.enroll
		c.mu.Unlock()
		err := enroll(m[1], strings.TrimSpace(call.Stdin))
		c.mu.Lock()
		if err != nil {
			return Answer{Stderr: err.Error(), Code: 1}
		}
		return Answer{}
	case strings.Contains(script, "ssh-keygen"):
		if c.next == "" {
			c.next = newKey(c.t)
		}
		return Answer{Stdout: c.next + " windkraft-rental\n"}
	case strings.Contains(script, "mv -f"):
		if c.next == "" {
			return Answer{Stderr: "mv: cannot stat", Code: 1}
		}
		c.shown, c.next = c.next, ""
		return Answer{}
	case script == "true":
		return Answer{}
	}
	c.t.Errorf("the machine does not know the script %s", script)
	return Answer{Code: 127}
}
