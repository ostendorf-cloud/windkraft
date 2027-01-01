// SPDX-License-Identifier: Elastic-2.0

package rentals

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"slices"
	"strconv"
	"time"

	"github.com/google/uuid"
	"github.com/hetznercloud/hcloud-go/v2/hcloud"

	"github.com/ostendorf-cloud/windkraft/internal/config"
)

// Label is the label that every cloud resource of a rental carries, with the ID
// of the rental as its value. Nothing without it is deleted, except what hangs
// on a server with it.
const Label = "windkraft-rental"

// callTimeout is how long one call of the cloud may take, with its retries.
const callTimeout = 45 * time.Second

// errNoOffer says that the cloud does not sell a server type in a location.
var errNoOffer = errors.New("no offer")

// cloud is the part of the Hetzner Cloud a rental needs. A deletion of something
// that is gone already is no error, so every step can run again.
type cloud struct {
	c *hcloud.Client
}

func newCloud(token config.Secret, endpoint string, client *http.Client) *cloud {
	if client == nil {
		client = &http.Client{}
	}
	opts := []hcloud.ClientOption{
		hcloud.WithToken(token.Reveal()),
		hcloud.WithApplication("windkraft", ""),
		hcloud.WithHTTPClient(client),
		// The worker looks again by itself, so a call gives up early.
		hcloud.WithRetryOpts(hcloud.RetryOpts{BackoffFunc: hcloud.ConstantBackoff(2 * time.Second), MaxRetries: 2}),
	}
	if endpoint != "" {
		opts = append(opts, hcloud.WithEndpoint(endpoint))
	}
	return &cloud{c: hcloud.NewClient(opts...)}
}

// offer is what a server type costs in a location, gross.
type offer struct {
	serverType, location, currency string
	cores                          int
	memoryGB                       float64
	serverHourly, serverMonthly    *big.Rat
	ipv4Hourly, ipv4Monthly        *big.Rat
}

func (o offer) hourly() *big.Rat  { return new(big.Rat).Add(o.serverHourly, o.ipv4Hourly) }
func (o offer) monthly() *big.Rat { return new(big.Rat).Add(o.serverMonthly, o.ipv4Monthly) }

// highest is what the hours cost when the server ends on time: each resource is
// billed for its started hours, and at most for a month.
func (o offer) highest(hours int) *big.Rat {
	n := new(big.Rat).SetInt64(int64(hours))
	return new(big.Rat).Add(
		lower(new(big.Rat).Mul(n, o.serverHourly), o.serverMonthly),
		lower(new(big.Rat).Mul(n, o.ipv4Hourly), o.ipv4Monthly))
}

func lower(a, b *big.Rat) *big.Rat {
	if a.Cmp(b) > 0 {
		return b
	}
	return a
}

// offer reads a server type and its prices. It returns errNoOffer with a
// sentence for an unknown type or location.
func (c *cloud) offer(ctx context.Context, serverType, location string) (offer, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	t, _, err := c.c.ServerType.GetByName(ctx, serverType)
	if err != nil {
		return offer{}, fmt.Errorf("read the server type: %w", err)
	}
	if t == nil {
		return offer{}, fmt.Errorf("%w: Hetzner has no server type %s", errNoOffer, serverType)
	}
	if !slices.ContainsFunc(t.Locations, func(l hcloud.ServerTypeLocation) bool {
		return l.Location != nil && l.Location.Name == location && l.Available
	}) {
		return offer{}, fmt.Errorf("%w: Hetzner does not sell %s in %s now", errNoOffer, serverType, location)
	}
	prices, _, err := c.c.Pricing.Get(ctx)
	if err != nil {
		return offer{}, fmt.Errorf("read the prices: %w", err)
	}
	out := offer{serverType: t.Name, location: location, currency: prices.Currency, cores: t.Cores, memoryGB: float64(t.Memory)}
	for _, p := range prices.ServerTypes {
		if p.ServerType == nil || p.ServerType.Name != t.Name {
			continue
		}
		for _, at := range p.Pricings {
			if at.Location == nil || at.Location.Name != location {
				continue
			}
			if out.serverHourly, out.serverMonthly, err = amounts(at.Hourly.Gross, at.Monthly.Gross); err != nil {
				return offer{}, err
			}
		}
	}
	for _, p := range prices.PrimaryIPs {
		if p.Type != string(hcloud.PrimaryIPTypeIPv4) {
			continue
		}
		for _, at := range p.Pricings {
			if at.Location != location {
				continue
			}
			if out.ipv4Hourly, out.ipv4Monthly, err = amounts(at.Hourly.Gross, at.Monthly.Gross); err != nil {
				return offer{}, err
			}
		}
	}
	if out.serverHourly == nil || out.ipv4Hourly == nil {
		return offer{}, fmt.Errorf("%w: Hetzner names no price of %s with an IPv4 address in %s", errNoOffer, serverType, location)
	}
	return out, nil
}

func amounts(hourly, monthly string) (h, m *big.Rat, err error) {
	h, ok := new(big.Rat).SetString(hourly)
	m, also := new(big.Rat).SetString(monthly)
	if !ok || !also || h.Sign() < 0 || m.Sign() < 0 {
		return nil, nil, errors.New("the cloud answered with a price that is no number")
	}
	return h, m, nil
}

// firewall reads the labels of a firewall. found is false when the token does not see it.
func (c *cloud) firewall(ctx context.Context, id int64) (labels map[string]string, found bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	f, _, err := c.c.Firewall.GetByID(ctx, id)
	if err != nil {
		return nil, false, fmt.Errorf("read the firewall: %w", err)
	}
	if f == nil {
		return nil, false, nil
	}
	return f.Labels, true, nil
}

// attached are resources that hang on a server and would outlive it.
type attached struct {
	Volumes    []int64 `json:"volumes,omitempty"`
	PrimaryIPs []int64 `json:"primary_ips,omitempty"`
}

// with returns both lists without repeats.
func (a attached) with(b attached) attached {
	merge := func(x, y []int64) []int64 {
		out := append(slices.Clone(x), y...)
		slices.Sort(out)
		return slices.Compact(out)
	}
	return attached{Volumes: merge(a.Volumes, b.Volumes), PrimaryIPs: merge(a.PrimaryIPs, b.PrimaryIPs)}
}

func (a attached) equal(b attached) bool {
	return slices.Equal(a.Volumes, b.Volumes) && slices.Equal(a.PrimaryIPs, b.PrimaryIPs)
}

// server is a server of a rental.
type server struct {
	id      int64
	created time.Time
	attached
}

func selector(rental uuid.UUID) hcloud.ListOpts {
	return hcloud.ListOpts{LabelSelector: Label + "=" + rental.String(), PerPage: 50}
}

// servers lists the servers of a rental.
func (c *cloud) servers(ctx context.Context, rental uuid.UUID) ([]server, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	list, err := c.c.Server.AllWithOpts(ctx, hcloud.ServerListOpts{ListOpts: selector(rental)})
	if err != nil {
		return nil, fmt.Errorf("list the servers: %w", err)
	}
	out := make([]server, 0, len(list))
	for _, s := range list {
		one := server{id: s.ID, created: s.Created}
		for _, v := range s.Volumes {
			one.Volumes = append(one.Volumes, v.ID)
		}
		for _, id := range []int64{s.PublicNet.IPv4.ID, s.PublicNet.IPv6.ID} {
			if id != 0 {
				one.PrimaryIPs = append(one.PrimaryIPs, id)
			}
		}
		out = append(out, one)
	}
	return out, nil
}

// labeled lists the volumes and addresses of a rental that carry its label, and its SSH keys.
func (c *cloud) labeled(ctx context.Context, rental uuid.UUID) (attached, []int64, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	var out attached
	volumes, err := c.c.Volume.AllWithOpts(ctx, hcloud.VolumeListOpts{ListOpts: selector(rental)})
	if err != nil {
		return out, nil, fmt.Errorf("list the volumes: %w", err)
	}
	for _, v := range volumes {
		out.Volumes = append(out.Volumes, v.ID)
	}
	ips, err := c.c.PrimaryIP.AllWithOpts(ctx, hcloud.PrimaryIPListOpts{ListOpts: selector(rental)})
	if err != nil {
		return out, nil, fmt.Errorf("list the addresses: %w", err)
	}
	for _, ip := range ips {
		out.PrimaryIPs = append(out.PrimaryIPs, ip.ID)
	}
	keys, err := c.c.SSHKey.AllWithOpts(ctx, hcloud.SSHKeyListOpts{ListOpts: selector(rental)})
	if err != nil {
		return out, nil, fmt.Errorf("list the SSH keys: %w", err)
	}
	ids := make([]int64, 0, len(keys))
	for _, k := range keys {
		ids = append(ids, k.ID)
	}
	return out, ids, nil
}

// firewalls lists the firewalls of a rental.
func (c *cloud) firewalls(ctx context.Context, rental uuid.UUID) ([]int64, error) {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	list, err := c.c.Firewall.AllWithOpts(ctx, hcloud.FirewallListOpts{ListOpts: selector(rental)})
	if err != nil {
		return nil, fmt.Errorf("list the firewalls: %w", err)
	}
	ids := make([]int64, 0, len(list))
	for _, f := range list {
		ids = append(ids, f.ID)
	}
	return ids, nil
}

// remove deletes one thing. What is gone already counts as deleted.
func remove(ctx context.Context, what string, id int64, del func(context.Context) error) error {
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	if err := del(ctx); err != nil && !hcloud.IsError(err, hcloud.ErrorCodeNotFound) {
		return fmt.Errorf("delete the %s %s: %w", what, strconv.FormatInt(id, 10), err)
	}
	return nil
}

func (c *cloud) deleteServer(ctx context.Context, id int64) error {
	return remove(ctx, "server", id, func(ctx context.Context) error {
		_, _, err := c.c.Server.DeleteWithResult(ctx, &hcloud.Server{ID: id})
		return err
	})
}

func (c *cloud) deleteAttached(ctx context.Context, a attached) error {
	var errs []error
	for _, id := range a.Volumes {
		errs = append(errs, remove(ctx, "volume", id, func(ctx context.Context) error {
			_, err := c.c.Volume.Delete(ctx, &hcloud.Volume{ID: id})
			return err
		}))
	}
	for _, id := range a.PrimaryIPs {
		errs = append(errs, remove(ctx, "address", id, func(ctx context.Context) error {
			_, err := c.c.PrimaryIP.Delete(ctx, &hcloud.PrimaryIP{ID: id})
			return err
		}))
	}
	return errors.Join(errs...)
}

func (c *cloud) deleteSSHKey(ctx context.Context, id int64) error {
	return remove(ctx, "SSH key", id, func(ctx context.Context) error {
		_, err := c.c.SSHKey.Delete(ctx, &hcloud.SSHKey{ID: id})
		return err
	})
}

func (c *cloud) deleteFirewall(ctx context.Context, id int64) error {
	return remove(ctx, "firewall", id, func(ctx context.Context) error {
		_, err := c.c.Firewall.Delete(ctx, &hcloud.Firewall{ID: id})
		return err
	})
}

// cloudSentence says to a person why a call failed, without the text of the answer.
func cloudSentence(err error) string {
	var e hcloud.Error
	switch {
	case hcloud.IsError(err, hcloud.ErrorCodeUnauthorized, hcloud.ErrorCodeForbidden):
		return "Hetzner refuses the token of WINDKRAFT_HCLOUD_TOKEN. It needs read and write access."
	case errors.As(err, &e):
		return "Hetzner answered with the error " + string(e.Code) + "."
	default:
		return "Hetzner could not be reached."
	}
}
