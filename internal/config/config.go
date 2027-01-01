// SPDX-License-Identifier: Elastic-2.0

// Package config reads the settings of the server from the environment.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// MaxDrainDelay is the longest drain delay the server accepts.
const MaxDrainDelay = 60 * time.Second

// MaxDatabaseWait is the longest time to wait for the database the server accepts.
const MaxDatabaseWait = 10 * time.Minute

// Prefix is the prefix of every environment variable of the server itself. The
// standard variables of OpenTelemetry keep their own names.
const Prefix = "WINDKRAFT_"

// MaxInstanceLabel is the most characters the label of an instance takes: it
// stands next to the name of the product on a phone.
const MaxInstanceLabel = 20

// instanceColors are the colors of the label of an instance. The first one is
// the default.
var instanceColors = []string{"gray", "blue", "green", "yellow", "orange", "red", "purple"}

// Instance tells one installation apart from another. Both fields are empty
// without a label.
type Instance struct {
	Label string
	Color string
}

// Secret is a string that never shows itself in a log line, an error or an
// encoded document.
type Secret string

// String hides the value.
func (Secret) String() string { return "[redacted]" }

// GoString hides the value.
func (Secret) GoString() string { return "[redacted]" }

// LogValue hides the value in a structured log line.
func (Secret) LogValue() slog.Value { return slog.StringValue("[redacted]") }

// MarshalText hides the value in JSON and other text encodings.
func (Secret) MarshalText() ([]byte, error) { return []byte("[redacted]"), nil }

// Reveal returns the value.
func (s Secret) Reveal() string { return string(s) }

// Config holds every setting of the server. It is read once at start.
type Config struct {
	// ListenAddr is the address of the API.
	ListenAddr string
	// MetricsAddr is the address of the metrics endpoint.
	MetricsAddr string
	// DatabaseURL is the connection string of PostgreSQL.
	DatabaseURL Secret
	// DatabaseWait is how long a command waits for the database at start.
	DatabaseWait time.Duration
	// AllowedOrigins are the origins of the web app, for example https://app.example.com.
	AllowedOrigins []string
	// AllowedHosts are the host names the API answers to, with an optional port.
	AllowedHosts []string
	// LogLevel is the minimum level of the log.
	LogLevel slog.Level
	// ShutdownDrainDelay is how long the server waits between failing
	// readiness and closing the listener.
	ShutdownDrainDelay time.Duration
	// Auth holds the settings of the sign-in.
	Auth Auth
	// GitHubChecksApp holds the settings of the App that reads the default branches.
	GitHubChecksApp GitHubChecksApp
	// Recordings holds the settings of the terminal recordings.
	Recordings Recordings
	// Usage holds the settings of the usage of agent runs.
	Usage Usage
	// VAPID holds the key pair for web push. Push is off without it.
	VAPID VAPID
	// Alert holds the settings of the alarm webhook. It is off without a URL.
	Alert Alert
	// Hosts holds the settings of the hosts the server sets up. They are off without a master key.
	Hosts Hosts
	// Hetzner holds the access to the project of the rented servers. Rentals are off without it.
	Hetzner Hetzner
	// ResumeSessions lets a repeated run continue the session of the agent on
	// the same runner. Off: every run starts a fresh agent from the brief and
	// the pushed branch.
	ResumeSessions bool
	// DemoData lets `server demo-data` fill an empty database with invented data. Only a test
	// instance sets it.
	DemoData bool
	// Instance holds the label a person tells this installation apart by.
	Instance Instance
	// Incoming holds the credentials of the sources issues come from. A kind
	// is off without them.
	Incoming Incoming
	// OTLPMetrics holds the settings of the export of the metrics over OTLP.
	OTLPMetrics OTLPMetrics
}

// Lookup reads one environment variable. os.LookupEnv is the production value.
type Lookup func(name string) (string, bool)

// Load reads and validates the settings. It reports every problem at once.
func Load(lookup Lookup) (Config, error) {
	r := reader{lookup: lookup}

	cfg := Config{
		ListenAddr:  r.value("LISTEN_ADDR", ":8080"),
		MetricsAddr: r.value("METRICS_ADDR", ":9090"),
		DatabaseURL: Secret(r.secret("DATABASE_URL")),
	}

	r.checkAddr("LISTEN_ADDR", cfg.ListenAddr)
	r.checkAddr("METRICS_ADDR", cfg.MetricsAddr)
	if cfg.ListenAddr == cfg.MetricsAddr {
		r.fail("METRICS_ADDR", errors.New("must differ from LISTEN_ADDR"))
	}

	if dsn := cfg.DatabaseURL.Reveal(); dsn == "" {
		r.fail("DATABASE_URL", errors.New("is required"))
	} else if _, err := pgx.ParseConfig(dsn); err != nil {
		// The error of the parser is dropped: it can quote the string.
		r.fail("DATABASE_URL", errors.New("is not a valid PostgreSQL connection string"))
	}

	origins, err := parseOrigins(splitList(r.value("ALLOWED_ORIGINS", "")))
	if err != nil {
		r.fail("ALLOWED_ORIGINS", err)
	}
	cfg.AllowedOrigins = origins

	hosts, err := parseHosts(splitList(r.value("ALLOWED_HOSTS", "")))
	if err != nil {
		r.fail("ALLOWED_HOSTS", err)
	}
	cfg.AllowedHosts = hosts

	cfg.VAPID = loadVAPID(&r)
	cfg.Alert = loadAlert(&r)
	cfg.Hosts = loadHosts(&r)
	cfg.Hetzner = loadHetzner(&r)
	cfg.Incoming = loadIncoming(&r)
	cfg.Auth = loadAuth(&r)
	cfg.Auth.check(&r, cfg.AllowedOrigins)
	cfg.GitHubChecksApp = loadGitHubChecksApp(&r, cfg.Auth.InsecureCookies)
	cfg.Recordings = loadRecordings(&r)
	cfg.Usage = loadUsage(&r)

	demo, err := parseBool(r.value("DEMO_DATA", "false"))
	if err != nil {
		r.fail("DEMO_DATA", err)
	}
	cfg.DemoData = demo

	cfg.Instance = loadInstance(&r)

	cfg.OTLPMetrics = loadOTLPMetrics(&r)

	drain, err := time.ParseDuration(r.value("SHUTDOWN_DRAIN_DELAY", "0s"))
	if err != nil || drain < 0 || drain > MaxDrainDelay {
		r.fail("SHUTDOWN_DRAIN_DELAY", fmt.Errorf("must be a duration like 5s between 0s and %s", MaxDrainDelay))
	}
	cfg.ShutdownDrainDelay = drain

	resume, err := parseBool(r.value("RESUME_SESSIONS", "false"))
	if err != nil {
		r.fail("RESUME_SESSIONS", err)
	}
	cfg.ResumeSessions = resume

	wait, err := time.ParseDuration(r.value("DATABASE_WAIT", "60s"))
	if err != nil || wait < 0 || wait > MaxDatabaseWait {
		r.fail("DATABASE_WAIT", fmt.Errorf("must be a duration like 60s between 0s and %s", MaxDatabaseWait))
	}
	cfg.DatabaseWait = wait

	if err := cfg.LogLevel.UnmarshalText([]byte(r.value("LOG_LEVEL", "info"))); err != nil {
		r.fail("LOG_LEVEL", errors.New("must be debug, info, warn or error"))
	}

	if err := errors.Join(r.errs...); err != nil {
		return Config{}, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

func loadInstance(r *reader) Instance {
	in := Instance{Label: r.value("INSTANCE_LABEL", ""), Color: r.value("INSTANCE_COLOR", "")}
	switch {
	case !utf8.ValidString(in.Label) || strings.ContainsFunc(in.Label, func(c rune) bool { return !unicode.IsPrint(c) }):
		r.fail("INSTANCE_LABEL", errors.New("must hold printable characters only"))
	case utf8.RuneCountInString(in.Label) > MaxInstanceLabel:
		r.fail("INSTANCE_LABEL", fmt.Errorf("must have at most %d characters", MaxInstanceLabel))
	}
	switch {
	case in.Color == "":
		if in.Label != "" {
			in.Color = instanceColors[0]
		}
	case !slices.Contains(instanceColors, in.Color):
		r.fail("INSTANCE_COLOR", fmt.Errorf("must be one of %s", strings.Join(instanceColors, ", ")))
	case in.Label == "":
		r.fail("INSTANCE_COLOR", fmt.Errorf("needs %sINSTANCE_LABEL", Prefix))
	}
	return in
}

// LoadListenAddr reads the one setting the health check needs: the address
// the server listens on.
func LoadListenAddr(lookup Lookup) (string, error) {
	r := reader{lookup: lookup}
	addr := r.value("LISTEN_ADDR", ":8080")
	r.checkAddr("LISTEN_ADDR", addr)
	if err := errors.Join(r.errs...); err != nil {
		return "", fmt.Errorf("invalid configuration: %w", err)
	}
	return addr, nil
}

// ValidateServe checks the settings only the API needs.
func (c Config) ValidateServe() error {
	var errs []error
	if len(c.AllowedOrigins) == 0 {
		errs = append(errs, fmt.Errorf("%sALLOWED_ORIGINS: at least one origin is required", Prefix))
	}
	if len(c.AllowedHosts) == 0 {
		errs = append(errs, fmt.Errorf("%sALLOWED_HOSTS: at least one host is required", Prefix))
	}
	if c.Recordings.DataDir == "" {
		errs = append(errs, fmt.Errorf("%sDATA_DIR: is required", Prefix))
	}
	if err := checkPool(c.DatabaseURL.Reveal()); err != nil {
		errs = append(errs, fmt.Errorf("%sDATABASE_URL: %w", Prefix, err))
	}
	errs = append(errs, c.Auth.validateServe()...)
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	return nil
}

// minPoolConns is the smallest connection pool the server works with. A pass of
// the scheduler holds one connection for its lock and needs another one for its
// queries.
const minPoolConns = 2

// checkPool refuses a connection string that limits the pool too much. The error
// of the parser is dropped: it can quote the string.
func checkPool(dsn string) error {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return errors.New("is not a valid PostgreSQL connection string")
	}
	if cfg.MaxConns < minPoolConns {
		return fmt.Errorf("pool_max_conns is %d, the server needs at least %d", cfg.MaxConns, minPoolConns)
	}
	return nil
}

type reader struct {
	lookup Lookup
	errs   []error
}

func (r *reader) fail(name string, err error) {
	r.errs = append(r.errs, fmt.Errorf("%s%s: %w", Prefix, name, err))
}

func (r *reader) checkAddr(name, addr string) {
	if _, port, err := net.SplitHostPort(addr); err != nil || port == "" {
		r.fail(name, errors.New("must be host:port or :port"))
	}
}

// value returns the trimmed variable, or the fallback when it is empty.
func (r *reader) value(name, fallback string) string {
	if v := r.env(Prefix + name); v != "" {
		return v
	}
	return fallback
}

// env returns the trimmed variable of a full name, for the variables of a
// standard that do not have the prefix.
func (r *reader) env(name string) string {
	v, _ := r.lookup(name)
	return strings.TrimSpace(v)
}

// secret reads NAME or, when it is not set, the file named in NAME_FILE.
// Setting both is an error.
func (r *reader) secret(name string) string {
	direct := r.value(name, "")
	path := r.value(name+"_FILE", "")
	switch {
	case direct != "" && path != "":
		r.fail(name, fmt.Errorf("set either %s%s or %s%s_FILE, not both", Prefix, name, Prefix, name))
		return ""
	case path != "":
		data, err := os.ReadFile(path) //nolint:gosec // The path is operator configuration.
		if err != nil {
			r.fail(name+"_FILE", errors.New("cannot read the file"))
			return ""
		}
		return strings.TrimSpace(string(data))
	case direct != "":
		return direct
	}
	return ""
}

func splitList(s string) []string {
	var out []string
	for part := range strings.SplitSeq(s, ",") {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func parseOrigins(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	for _, item := range list {
		u, err := url.Parse(item)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" ||
			(u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.User != nil {
			return nil, fmt.Errorf("%q is not an origin like https://app.example.com", item)
		}
		if strings.HasSuffix(u.Hostname(), ".") {
			return nil, fmt.Errorf("%q has a trailing dot: browsers send the origin without it", item)
		}
		if (u.Scheme == "https" && u.Port() == "443") || (u.Scheme == "http" && u.Port() == "80") {
			return nil, fmt.Errorf("%q names the default port: browsers send the origin without it", item)
		}
		out = append(out, strings.ToLower(u.Scheme+"://"+u.Host))
	}
	return out, nil
}

func parseHosts(list []string) ([]string, error) {
	out := make([]string, 0, len(list))
	for _, item := range list {
		item = strings.ToLower(item)
		if !validHost(item) {
			return nil, fmt.Errorf("%q is not a host name or IP address with an optional port, without a trailing dot", item)
		}
		out = append(out, item)
	}
	return out, nil
}

var dnsLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// validHost accepts name, name:port, ipv4, ipv4:port, [ipv6] and [ipv6]:port.
func validHost(s string) bool {
	host, port := s, ""
	switch {
	case strings.HasPrefix(s, "["):
		end := strings.Index(s, "]")
		if end < 0 {
			return false
		}
		addr := s[1:end]
		if ip := net.ParseIP(addr); ip == nil || !strings.Contains(addr, ":") {
			return false
		}
		rest := s[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return false
			}
			return validPort(rest[1:])
		}
		return true
	case strings.Contains(s, ":"):
		var err error
		if host, port, err = net.SplitHostPort(s); err != nil || !validPort(port) {
			return false
		}
	}
	if net.ParseIP(host) != nil {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !dnsLabel.MatchString(label) {
			return false
		}
	}
	return true
}

func validPort(p string) bool {
	n, err := strconv.Atoi(p)
	return err == nil && n >= 1 && n <= 65535 && p == strconv.Itoa(n)
}
