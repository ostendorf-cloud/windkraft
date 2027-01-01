// SPDX-License-Identifier: Elastic-2.0

// Package hetznertest is a stand-in for the API of the Hetzner Cloud in the
// tests: one project in memory, with the few calls that a rental makes. It
// refuses a call it does not know.
package hetznertest

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/hetznercloud/hcloud-go/v2/hcloud/schema"
)

// Token is the token the project accepts.
//
//nolint:gosec // A made-up value of the tests.
const Token = "canary-hetzner-token-0815"

// The kinds of resources, as the paths name them.
const (
	Servers    = "servers"
	Volumes    = "volumes"
	PrimaryIPs = "primary_ips"
	SSHKeys    = "ssh_keys"
	Firewalls  = "firewalls"
)

type resource struct {
	id      int64
	labels  map[string]string
	created time.Time
	// server is the server a volume or an address hangs on, firewall the one of a server.
	server, firewall int64
	// fingerprint is the one of an SSH key.
	fingerprint string
}

// Cloud is the project.
type Cloud struct {
	URL string
	t   *testing.T

	mu     sync.Mutex
	nextID int64
	all    map[string]map[int64]*resource
	log    []string
	// hidden makes the token see another, empty project.
	hidden bool
	// fail answers a call with this status instead, when it returns one.
	fail func(method, path string) int
	// before is called with every deletion, before it happens.
	before func(kind string, id int64)
	// slow is how many lists still show a deleted server.
	slow     int
	deleting map[int64]int
}

// New starts a project.
func New(t *testing.T) *Cloud {
	t.Helper()
	c := &Cloud{t: t, nextID: 100, all: map[string]map[int64]*resource{}, deleting: map[int64]int{}}
	srv := httptest.NewServer(c)
	t.Cleanup(srv.Close)
	c.URL = srv.URL
	return c
}

// Add adds a resource with a label, or without one when label is empty.
func (c *Cloud) Add(kind, label string) int64 { return c.add(kind, &resource{labels: labels(label)}) }

// AddServer adds a server behind a firewall.
func (c *Cloud) AddServer(label string, firewall int64, created time.Time) int64 {
	return c.add(Servers, &resource{labels: labels(label), firewall: firewall, created: created})
}

// AddSSHKey adds an SSH key with its fingerprint.
func (c *Cloud) AddSSHKey(label, fingerprint string) int64 {
	return c.add(SSHKeys, &resource{labels: labels(label), fingerprint: fingerprint})
}

// Attach adds a volume or an address without a label to a server.
func (c *Cloud) Attach(kind string, server int64) int64 {
	return c.add(kind, &resource{server: server})
}

func labels(rental string) map[string]string {
	if rental == "" {
		return map[string]string{}
	}
	return map[string]string{"windkraft-rental": rental}
}

func (c *Cloud) add(kind string, r *resource) int64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.nextID++
	r.id = c.nextID
	if c.all[kind] == nil {
		c.all[kind] = map[int64]*resource{}
	}
	c.all[kind][r.id] = r
	return r.id
}

// Drop deletes a resource, as a person does in the console.
func (c *Cloud) Drop(kind string, id int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.all[kind], id)
}

// Left names what the project still holds, sorted, such as "servers/101".
func (c *Cloud) Left() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := []string{}
	for kind, list := range c.all {
		for id := range list {
			out = append(out, kind+"/"+strconv.FormatInt(id, 10))
		}
	}
	slices.Sort(out)
	return out
}

// Calls lists the calls so far, such as "DELETE /servers/101".
func (c *Cloud) Calls() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.log)
}

// Hide makes the token see another project, which is empty, or the right one again.
func (c *Cloud) Hide(hidden bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hidden = hidden
}

// Fail sets the answer of the calls that fail. Nil lets every call pass.
func (c *Cloud) Fail(f func(method, path string) int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.fail = f
}

// BeforeDelete sets what happens before each deletion.
func (c *Cloud) BeforeDelete(f func(kind string, id int64)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.before = f
}

// SlowServers makes a deleted server show in the next n lists.
func (c *Cloud) SlowServers(n int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.slow = n
}

func (c *Cloud) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.mu.Lock()
	c.log = append(c.log, r.Method+" "+r.URL.Path)
	fail, before := c.fail, c.before
	c.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer "+Token {
		answerError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if fail != nil {
		if status := fail(r.Method, r.URL.Path); status != 0 {
			answerError(w, status, "server_error")
			return
		}
	}
	kind, rest, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/"), "/")
	id, err := strconv.ParseInt(rest, 10, 64)
	if rest != "" && err != nil {
		answerError(w, http.StatusNotFound, "not_found")
		return
	}
	if r.Method == http.MethodDelete && before != nil {
		before(kind, id)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	switch {
	case r.Method == http.MethodGet && kind == "server_types":
		answer(w, serverTypes(r.URL.Query().Get("name")))
	case r.Method == http.MethodGet && kind == "pricing":
		answer(w, pricing())
	case r.Method == http.MethodGet && rest == "" && slices.Contains([]string{Servers, Volumes, PrimaryIPs, SSHKeys, Firewalls}, kind):
		c.list(w, kind, r.URL.Query().Get("label_selector"))
	case r.Method == http.MethodGet && kind == Firewalls:
		f, ok := c.all[Firewalls][id]
		if !ok || c.hidden {
			answerError(w, http.StatusNotFound, "not_found")
			return
		}
		answer(w, schema.FirewallGetResponse{Firewall: schema.Firewall{ID: f.id, Labels: f.labels}})
	case r.Method == http.MethodDelete:
		c.delete(w, kind, id)
	default:
		c.t.Errorf("the stand-in of Hetzner does not know %s %s", r.Method, r.URL.Path)
		answerError(w, http.StatusNotImplemented, "unknown")
	}
}

func (c *Cloud) list(w http.ResponseWriter, kind, selector string) {
	key, value, ok := strings.Cut(selector, "=")
	if !ok {
		c.t.Errorf("a list of %s without a label", kind)
	}
	var list []*resource
	for _, r := range c.all[kind] {
		if !c.hidden && r.labels[key] == value {
			list = append(list, r)
		}
	}
	slices.SortFunc(list, func(a, b *resource) int { return int(a.id - b.id) })
	switch kind {
	case Servers:
		out := schema.ServerListResponse{Servers: []schema.Server{}}
		for _, r := range list {
			s := schema.Server{ID: r.id, Labels: r.labels, Created: r.created}
			for _, v := range c.all[Volumes] {
				if v.server == r.id {
					s.Volumes = append(s.Volumes, v.id)
				}
			}
			for _, ip := range c.all[PrimaryIPs] {
				if ip.server == r.id {
					s.PublicNet.IPv4.ID = ip.id
				}
			}
			out.Servers = append(out.Servers, s)
			if left, in := c.deleting[r.id]; in {
				if left <= 1 {
					delete(c.all[Servers], r.id)
				}
				c.deleting[r.id] = left - 1
			}
		}
		answer(w, out)
	case Volumes:
		out := schema.VolumeListResponse{Volumes: []schema.Volume{}}
		for _, r := range list {
			out.Volumes = append(out.Volumes, schema.Volume{ID: r.id, Labels: r.labels})
		}
		answer(w, out)
	case PrimaryIPs:
		out := schema.PrimaryIPListResponse{PrimaryIPs: []schema.PrimaryIP{}}
		for _, r := range list {
			out.PrimaryIPs = append(out.PrimaryIPs, schema.PrimaryIP{ID: r.id, Labels: r.labels, IP: "192.0.2.1", Type: "ipv4"})
		}
		answer(w, out)
	case SSHKeys:
		out := schema.SSHKeyListResponse{SSHKeys: []schema.SSHKey{}}
		for _, r := range list {
			out.SSHKeys = append(out.SSHKeys, schema.SSHKey{ID: r.id, Labels: r.labels})
		}
		answer(w, out)
	case Firewalls:
		out := schema.FirewallListResponse{Firewalls: []schema.Firewall{}}
		for _, r := range list {
			out.Firewalls = append(out.Firewalls, schema.Firewall{ID: r.id, Labels: r.labels})
		}
		answer(w, out)
	}
}

func (c *Cloud) delete(w http.ResponseWriter, kind string, id int64) {
	r, ok := c.all[kind][id]
	if !ok || c.hidden {
		answerError(w, http.StatusNotFound, "not_found")
		return
	}
	switch kind {
	case Servers:
		if c.slow > 0 {
			c.deleting[id] = c.slow
		} else {
			delete(c.all[Servers], id)
		}
		answer(w, schema.ServerDeleteResponse{Action: schema.Action{ID: 1, Status: "running"}})
		return
	case Volumes, PrimaryIPs:
		if _, in := c.all[Servers][r.server]; in && r.server != 0 {
			answerError(w, http.StatusUnprocessableEntity, "service_error")
			return
		}
	case Firewalls:
		for _, s := range c.all[Servers] {
			if s.firewall == id {
				answerError(w, http.StatusUnprocessableEntity, "resource_in_use")
				return
			}
		}
	case SSHKeys:
	default:
		c.t.Errorf("the stand-in of Hetzner deletes no %s", kind)
	}
	delete(c.all[kind], id)
	w.WriteHeader(http.StatusNoContent)
}

func serverTypes(name string) schema.ServerTypeListResponse {
	out := schema.ServerTypeListResponse{ServerTypes: []schema.ServerType{}}
	if name == "cpx62" {
		out.ServerTypes = append(out.ServerTypes, schema.ServerType{
			ID: 1, Name: name, Cores: 16, Memory: 32,
			Locations: []schema.ServerTypeLocation{{ID: 1, Name: "fsn1", Available: true}, {ID: 2, Name: "hel1", Available: false}},
		})
	}
	return out
}

// The prices the project names, gross.
const (
	ServerHourly  = "0.0990000000000000"
	ServerMonthly = "61.5000000000000000"
	IPv4Hourly    = "0.0010000000000000"
	IPv4Monthly   = "0.6000000000000000"
)

func pricing() schema.PricingGetResponse {
	return schema.PricingGetResponse{Pricing: schema.Pricing{
		Currency: "EUR",
		ServerTypes: []schema.PricingServerType{{ID: 1, Name: "cpx62", Prices: []schema.PricingServerTypePrice{
			{Location: "fsn1", PriceHourly: schema.Price{Net: "0.08", Gross: ServerHourly}, PriceMonthly: schema.Price{Net: "50", Gross: ServerMonthly}},
		}}},
		PrimaryIPs: []schema.PricingPrimaryIP{{Type: "ipv4", Prices: []schema.PricingPrimaryIPTypePrice{
			{Location: "fsn1", PriceHourly: schema.Price{Net: "0.0008", Gross: IPv4Hourly}, PriceMonthly: schema.Price{Net: "0.5", Gross: IPv4Monthly}},
		}}},
	}}
}

func answer(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func answerError(w http.ResponseWriter, status int, code string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"error":{"code":%q,"message":"the stand-in refuses"}}`, code)
}
