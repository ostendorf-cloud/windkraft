// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// Limits of a rental and of its name, as the API has them.
const (
	MaxRentalHours = 48
	// RentalCommandSeconds is how long the command that adds a rented machine is valid.
	RentalCommandSeconds = 600
	// rentalPriorityStep is how far a rented runner goes below the lowest other one.
	rentalPriorityStep = 10
	lowestPriority     = -100
	// A server is expected to carry three runs for each eight cores.
	runsPerCores, coresPerRuns = 3, 8
)

var rentalName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,38}[a-z0-9])?$`)

// CheckRentalName refuses a name that no server can have.
func CheckRentalName(name string) error {
	if !rentalName.MatchString(name) {
		return errors.New("the name of a rental has 1 to 40 lowercase letters, digits and hyphens, and starts and ends with a letter or a digit")
	}
	return nil
}

func rentalPath(id uuid.UUID) string { return "/rentals/" + id.String() }

// ListRentals returns the rentals that are over or the ones that are not, the newest first, following
// the cursor.
func (c *Client) ListRentals(ctx context.Context, ended bool) ([]gen.Rental, error) {
	var out []gen.Rental
	query := url.Values{}
	if ended {
		query.Set("state", string(gen.RentalEnded))
	}
	err := walkPages(ctx, c, "/rentals", query, allPages, func(page gen.RentalList) (int, *string) {
		out = append(out, page.Items...)
		return len(page.Items), page.NextCursor
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetRental returns one rental by its ID.
func (c *Client) GetRental(ctx context.Context, id uuid.UUID) (gen.Rental, error) {
	var out gen.Rental
	err := c.do(ctx, http.MethodGet, rentalPath(id), nil, nil, &out)
	return out, err
}

// FindRental returns the rental a person names by ID or by name. A name can be used again after a
// rental ended, so it means the newest one.
func (c *Client) FindRental(ctx context.Context, ref string) (gen.Rental, error) {
	ref = strings.TrimSpace(ref)
	if id, err := uuid.Parse(ref); err == nil {
		return c.GetRental(ctx, id)
	}
	// A live rental is newer than every one with its name that is over.
	for _, ended := range []bool{false, true} {
		list, err := c.ListRentals(ctx, ended)
		if err != nil {
			return gen.Rental{}, err
		}
		for _, r := range list {
			if r.Name == ref {
				return r, nil
			}
		}
	}
	return gen.Rental{}, fmt.Errorf("no rental named %q", ref)
}

// GetRentalOffer prices a server.
func (c *Client) GetRentalOffer(ctx context.Context, serverType, location string, hours int) (gen.RentalOffer, error) {
	var out gen.RentalOffer
	err := c.do(ctx, http.MethodGet, "/rental-offers", url.Values{"server_type": {serverType}, "location": {location}, "hours": {strconv.Itoa(hours)}}, nil, &out)
	return out, err
}

// CreateRental makes a rental with its host. It buys nothing.
func (c *Client) CreateRental(ctx context.Context, in gen.RentalCreate) (gen.Rental, error) {
	var out gen.Rental
	err := c.do(ctx, http.MethodPost, "/rentals", nil, in, &out)
	return out, err
}

// ConfirmRentalProject lets the server look for the firewall of a rental with its own token.
func (c *Client) ConfirmRentalProject(ctx context.Context, id uuid.UUID, firewall int64) (gen.Rental, error) {
	var out gen.Rental
	err := c.do(ctx, http.MethodPost, rentalPath(id)+"/confirm-project", nil, gen.RentalProjectConfirm{FirewallId: firewall}, &out)
	return out, err
}

// StopRental ends a rental, or makes the server try the end again at once.
func (c *Client) StopRental(ctx context.Context, id uuid.UUID, stopRuns bool) (gen.Rental, error) {
	var out gen.Rental
	err := c.do(ctx, http.MethodPost, rentalPath(id)+"/stop", nil, gen.RentalStop{StopRuns: &stopRuns}, &out)
	return out, err
}

// CreateShortHostCommand is CreateHostCommand for a command that is valid for the given seconds.
func (c *Client) CreateShortHostCommand(ctx context.Context, id uuid.UUID, seconds int) (gen.HostCommand, error) {
	var out gen.HostCommand
	err := c.do(ctx, http.MethodPost, hostPath(id)+"/command", nil, gen.HostCommandCreate{ExpiresInSeconds: &seconds}, &out)
	return out, err
}

// InstallAddress is the address of the install script in the command of a host. It comes from the
// command, because the machine may reach the server at another address than this computer.
func InstallAddress(command string) (string, error) {
	rest, ok := strings.CutPrefix(command, "curl -fsSL ")
	address, _, piped := strings.Cut(rest, " | ")
	u, err := url.Parse(address)
	if !ok || !piped || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil || strings.ContainsAny(address, "'\\ \t\r\n") {
		return "", errors.New("the server gave a command for the host that this version cannot read: update windkraft")
	}
	return address, nil
}

// RentalPriority is the priority of a rented runner when the person names none: every other runner
// goes first.
func RentalPriority(runners []gen.Runner) (int, error) {
	lowest := 0
	for i, r := range runners {
		if i == 0 || r.Priority < lowest {
			lowest = r.Priority
		}
	}
	if lowest-rentalPriorityStep < lowestPriority {
		return 0, fmt.Errorf("a runner has the priority %d, so nothing %d below it is left: choose one with --priority", lowest, rentalPriorityStep)
	}
	return lowest - rentalPriorityStep, nil
}

// RentalRuns is how many runs at once a server with that many cores is expected to carry.
func RentalRuns(cores int) int { return cores * runsPerCores / coresPerRuns }

// RentalSlots turns settings such as claude=4 and codex:work=2 into the slots of a rental.
func RentalSlots(values []string) ([]gen.RunnerCapacity, error) {
	set, err := ParseSlots(values)
	if err != nil {
		return nil, err
	}
	if len(set) == 0 {
		return nil, errors.New("--slots is required, for example claude=4,codex=2")
	}
	out := make([]gen.RunnerCapacity, 0, len(set))
	for _, s := range set {
		if s.Slots < 1 {
			return nil, fmt.Errorf("the slots of %s are 0: name only what the server shall run", s.AgentType)
		}
		c := gen.RunnerCapacity{AgentType: s.AgentType, Slots: s.Slots}
		if s.Account != "" {
			c.Account = &s.Account
		}
		out = append(out, c)
	}
	return out, nil
}

// RentalFiles are the known_hosts files of the rentals this computer started, one for each rental.
type RentalFiles struct{ dir string }

const knownHostsEnd = ".known_hosts"

// NewRentalFiles keeps the files below the configuration folder.
func NewRentalFiles(configDir string) RentalFiles {
	return RentalFiles{dir: filepath.Join(configDir, "rentals")}
}

// Path is the file of a rental.
func (f RentalFiles) Path(id uuid.UUID) string {
	return filepath.Join(f.dir, id.String()+knownHostsEnd)
}

// Write stores the host keys of the machine at an address, each as its authorized_keys line.
func (f RentalFiles) Write(id uuid.UUID, address string, keys ...string) error {
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(address + " " + k + "\n")
	}
	if err := writePrivate(f.Path(id), []byte(b.String())); err != nil {
		return fmt.Errorf("write the host key of the rental: %w", err)
	}
	return nil
}

// Read returns the address and the host keys of the machine of a rental. found is false on a
// computer that did not buy it.
func (f RentalFiles) Read(id uuid.UUID) (address string, keys []string, found bool, err error) {
	data, err := os.ReadFile(f.Path(id))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, false, nil
	}
	if err != nil {
		return "", nil, false, fmt.Errorf("read the host key of the rental: %w", err)
	}
	for line := range strings.Lines(string(data)) {
		host, key, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok || (address != "" && host != address) {
			return "", nil, false, fmt.Errorf("the file %s is not one that windkraft wrote", f.Path(id))
		}
		address, keys = host, append(keys, key)
	}
	if address == "" {
		return "", nil, false, fmt.Errorf("the file %s is empty", f.Path(id))
	}
	return address, keys, true, nil
}

// Clean deletes the files of the rentals that ended. The file of a rental of another server, or of one
// that cannot be read now, stays.
func (f RentalFiles) Clean(ctx context.Context, c *Client) {
	entries, err := os.ReadDir(f.dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		name, ours := strings.CutSuffix(e.Name(), knownHostsEnd)
		id, err := uuid.Parse(name)
		if !ours || err != nil {
			continue
		}
		if r, err := c.GetRental(ctx, id); err == nil && r.State == gen.RentalEnded {
			_ = os.Remove(f.Path(id))
		}
	}
}
