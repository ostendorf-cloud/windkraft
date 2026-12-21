// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/condition"
)

// Limits of a probe.
const (
	// MaxProbeBody is how much of an answer a probe reads.
	MaxProbeBody = 1 << 20
	// HTTPTimeout is how long one request of a probe may take.
	HTTPTimeout = 30 * time.Second
	// maxFound is how much of the value it found a probe names in its detail.
	maxFound = 200
	// maxRedirects bounds the redirects of one request.
	maxRedirects = 5
)

// Probe is one look at a condition. It never waits for the condition to hold.
type Probe struct {
	Kind      string
	Target    string
	Expect    string
	JSONField string
}

// ProbeResult is the answer of a probe. OK is false for "not yet"; the detail
// says what the probe found.
type ProbeResult struct {
	OK     bool
	Detail string
}

// Prober looks at the conditions of tasks. Zero values take the defaults.
type Prober struct {
	// Exec runs gh. Default OSExec in the current directory.
	Exec Exec
	// HTTP is the client of the requests. Default a client with HTTPTimeout.
	HTTP *http.Client
	// RegistryScheme is the scheme of an OCI registry. Default https.
	RegistryScheme string
}

// Probe looks once at the condition. A target that does not pass the rules of
// its kind is refused before any request or program runs.
func (p *Prober) Probe(ctx context.Context, in Probe) ProbeResult {
	if bad := condition.Check(in.Kind, in.Target, in.Expect, in.JSONField); bad != nil {
		return ProbeResult{Detail: "refused: " + bad.Field + " " + bad.Detail}
	}
	switch in.Kind {
	case condition.PullRequestMerged:
		return p.pullRequestMerged(ctx, in)
	case condition.ReleasePublished:
		return p.releasePublished(ctx, in)
	case condition.ImagePublished:
		return p.imagePublished(ctx, in)
	case condition.HTTPVersion:
		return p.httpVersion(ctx, in)
	}
	return ProbeResult{Detail: "refused: the kind " + in.Kind + " is not probed by a runner"}
}

func (p *Prober) exec() Exec {
	if p.Exec != nil {
		return p.Exec
	}
	return OSExec("")
}

func (p *Prober) client() *http.Client {
	if p.HTTP != nil {
		return p.HTTP
	}
	return &http.Client{Timeout: HTTPTimeout}
}

func (p *Prober) pullRequestMerged(ctx context.Context, in Probe) ProbeResult {
	pr, err := condition.ParsePullRequest(in.Target)
	if err != nil {
		return ProbeResult{Detail: "refused: " + err.Error()}
	}
	url := "https://github.com/" + pr.Owner + "/" + pr.Repo + "/pull/" + strconv.Itoa(pr.Number)
	out, err := p.exec()(ctx, "gh", "pr", "view", url, "--json", "state")
	if err != nil {
		return ProbeResult{Detail: shorten(err.Error())}
	}
	if out.ExitCode != 0 {
		return ProbeResult{Detail: "gh could not read the pull request: " + shorten(firstLineOf(out.Stderr))}
	}
	var v struct {
		State string `json:"state"`
	}
	if err := json.Unmarshal([]byte(out.Stdout), &v); err != nil {
		return ProbeResult{Detail: "gh answered with something this runner cannot read"}
	}
	if v.State == "MERGED" {
		return ProbeResult{OK: true, Detail: "The pull request is merged."}
	}
	return ProbeResult{Detail: "The pull request is " + shorten(v.State) + "."}
}

func (p *Prober) releasePublished(ctx context.Context, in Probe) ProbeResult {
	owner, repo, err := condition.ParseRepository(in.Target)
	if err != nil {
		return ProbeResult{Detail: "refused: " + err.Error()}
	}
	path := "repos/" + url.PathEscape(owner) + "/" + url.PathEscape(repo) + "/git/ref/tags/" + url.PathEscape(in.Expect)
	out, err := p.exec()(ctx, "gh", "api", path)
	if err != nil {
		return ProbeResult{Detail: shorten(err.Error())}
	}
	switch {
	case out.ExitCode == 0:
		return ProbeResult{OK: true, Detail: "The tag " + shorten(in.Expect) + " exists."}
	case strings.Contains(out.Stderr, "404"):
		return ProbeResult{Detail: "The tag " + shorten(in.Expect) + " does not exist yet."}
	}
	return ProbeResult{Detail: "gh could not read the repository: " + shorten(firstLineOf(out.Stderr))}
}

var bearerParam = regexp.MustCompile(`(\w+)="([^"]*)"`)

const manifestAccept = "application/vnd.oci.image.index.v1+json, application/vnd.oci.image.manifest.v1+json, " +
	"application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.docker.distribution.manifest.v2+json"

func (p *Prober) imagePublished(ctx context.Context, in Probe) ProbeResult {
	img, err := condition.ParseImage(in.Target)
	if err != nil {
		return ProbeResult{Detail: "refused: " + err.Error()}
	}
	scheme := p.RegistryScheme
	if scheme == "" {
		scheme = "https"
	}
	manifest := scheme + "://" + img.Registry + "/v2/" + img.Repository + "/manifests/" + url.PathEscape(img.Tag)
	resp, err := p.registryHead(ctx, manifest, "")
	if err != nil {
		return ProbeResult{Detail: shorten(err.Error())}
	}
	if resp.StatusCode == http.StatusUnauthorized {
		token, terr := p.registryToken(ctx, resp.Header.Get("Www-Authenticate"), scheme)
		if terr != nil {
			return ProbeResult{Detail: shorten(terr.Error())}
		}
		if resp, err = p.registryHead(ctx, manifest, token); err != nil {
			return ProbeResult{Detail: shorten(err.Error())}
		}
	}
	switch resp.StatusCode {
	case http.StatusOK:
	case http.StatusNotFound:
		return ProbeResult{Detail: "The image " + shorten(in.Target) + " does not exist yet."}
	case http.StatusUnauthorized, http.StatusForbidden:
		return ProbeResult{Detail: "The registry asks for credentials. Only images that can be pulled anonymously are supported."}
	default:
		return ProbeResult{Detail: "The registry answered " + strconv.Itoa(resp.StatusCode) + "."}
	}
	got := resp.Header.Get("Docker-Content-Digest")
	if in.Expect == "" {
		return ProbeResult{OK: true, Detail: "The image exists with the digest " + shorten(got) + "."}
	}
	if got != in.Expect {
		return ProbeResult{Detail: "The tag points to the digest " + shorten(got) + ", not to " + shorten(in.Expect) + "."}
	}
	return ProbeResult{OK: true, Detail: "The tag points to the digest " + shorten(got) + "."}
}

// registryAnswer is the status and the headers of a HEAD answer. The body of a
// HEAD answer is empty and closed.
type registryAnswer struct {
	StatusCode int
	Header     http.Header
}

func (p *Prober) registryHead(ctx context.Context, target, token string) (registryAnswer, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, target, nil)
	if err != nil {
		return registryAnswer{}, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("Accept", manifestAccept)
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := p.sameHostClient(req.URL.Host).Do(req)
	if err != nil {
		return registryAnswer{}, fmt.Errorf("ask the registry: %w", err)
	}
	_ = resp.Body.Close()
	return registryAnswer{StatusCode: resp.StatusCode, Header: resp.Header}, nil
}

// registryToken gets an anonymous pull token for the challenge of a registry.
func (p *Prober) registryToken(ctx context.Context, challenge, scheme string) (string, error) {
	if !strings.HasPrefix(strings.ToLower(challenge), "bearer ") {
		return "", errors.New("the registry asks for credentials, only images that can be pulled anonymously are supported")
	}
	params := map[string]string{}
	for _, m := range bearerParam.FindAllStringSubmatch(challenge, -1) {
		params[strings.ToLower(m[1])] = m[2]
	}
	realm, err := url.Parse(params["realm"])
	if err != nil || realm.Scheme != scheme || realm.Host == "" || realm.User != nil {
		return "", errors.New("the registry named a token service this runner does not use")
	}
	q := realm.Query()
	if s := params["service"]; s != "" {
		q.Set("service", s)
	}
	if s := params["scope"]; s != "" {
		q.Set("scope", s)
	}
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", fmt.Errorf("build request: %w", err)
	}
	resp, err := p.sameHostClient(realm.Host).Do(req)
	if err != nil {
		return "", fmt.Errorf("ask the token service: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", errors.New("the registry asks for credentials, only images that can be pulled anonymously are supported")
	}
	var body struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&body); err != nil {
		return "", errors.New("the token service answered with something this runner cannot read")
	}
	if body.Token != "" {
		return body.Token, nil
	}
	if body.AccessToken != "" {
		return body.AccessToken, nil
	}
	return "", errors.New("the token service gave no token")
}

// sameHostClient returns the client of the prober that follows redirects only
// on the host it started on, to the same scheme or from http to https.
func (p *Prober) sameHostClient(host string) *http.Client {
	c := *p.client()
	c.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= maxRedirects {
			return errors.New("too many redirects")
		}
		if req.URL.Host != host || (req.URL.Scheme != "http" && req.URL.Scheme != "https") {
			return fmt.Errorf("redirect to another host (%s) refused", req.URL.Host)
		}
		return nil
	}
	return &c
}

func (p *Prober) httpVersion(ctx context.Context, in Probe) ProbeResult {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, in.Target, nil)
	if err != nil {
		return ProbeResult{Detail: "refused: the URL is not valid"}
	}
	req.Header.Set("Accept", "application/json, text/plain;q=0.9, */*;q=0.5")
	resp, err := p.sameHostClient(req.URL.Host).Do(req)
	if err != nil {
		return ProbeResult{Detail: shorten(err.Error())}
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return ProbeResult{Detail: "The URL answered " + strconv.Itoa(resp.StatusCode) + ", not 200."}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxProbeBody+1))
	if err != nil {
		return ProbeResult{Detail: shorten("The body could not be read: " + err.Error())}
	}
	if len(body) > MaxProbeBody {
		return ProbeResult{Detail: "The body is larger than 1 MiB, so it was not read."}
	}
	if in.JSONField == "" {
		if bytes.Contains(body, []byte(in.Expect)) {
			return ProbeResult{OK: true, Detail: "The body holds " + shorten(in.Expect) + "."}
		}
		return ProbeResult{Detail: "The body does not hold " + shorten(in.Expect) + "."}
	}
	value, err := jsonValue(body, in.JSONField)
	if err != nil {
		return ProbeResult{Detail: shorten(err.Error())}
	}
	if value == in.Expect {
		return ProbeResult{OK: true, Detail: "The field " + in.JSONField + " is " + shorten(value) + "."}
	}
	return ProbeResult{Detail: "The field " + in.JSONField + " is " + shorten(value) + ", not " + shorten(in.Expect) + "."}
}

// jsonValue returns the value at a dotted path as text. A number in an array is
// an index.
func jsonValue(body []byte, path string) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return "", errors.New("the body is not JSON")
	}
	for _, part := range strings.Split(path, ".") {
		switch node := v.(type) {
		case map[string]any:
			next, ok := node[part]
			if !ok {
				return "", errors.New("The field " + path + " is missing.")
			}
			v = next
		case []any:
			i, err := strconv.Atoi(part)
			if err != nil || i < 0 || i >= len(node) {
				return "", errors.New("The field " + path + " is missing.")
			}
			v = node[i]
		default:
			return "", errors.New("The field " + path + " is missing.")
		}
	}
	switch x := v.(type) {
	case string:
		return x, nil
	case json.Number:
		return x.String(), nil
	case bool:
		return strconv.FormatBool(x), nil
	case nil:
		return "null", nil
	}
	return "", errors.New("The field " + path + " is an object or a list, not a value.")
}

func shorten(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) <= maxFound {
		return s
	}
	cut := maxFound
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "…"
}

func firstLineOf(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}
