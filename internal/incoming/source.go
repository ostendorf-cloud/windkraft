// SPDX-License-Identifier: Elastic-2.0

// Package incoming brings issues of other systems into windkraft. A source is
// one GitHub repository or one Linear team. A new issue becomes an incoming
// item. A rule of the source starts a task by itself or lets the item wait for
// a person. windkraft reports the state back in one comment on the issue.
//
// Webhooks and the reconcile job both end in Ingest. An adapter knows one
// system: alerts can be a third adapter later without a change of the core.
package incoming

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/ostendorf-cloud/windkraft/internal/db/sqlcgen"
)

// The kinds of sources.
const (
	KindGitHub = "github"
	KindLinear = "linear"
)

// The states of an incoming item.
const (
	StateWaiting = "waiting"
	StateStarted = "started"
	StateIgnored = "ignored"
)

// MaxBodyBytes caps the body of an issue that windkraft keeps.
const MaxBodyBytes = 64 * 1024

// ErrBadSignature is the error of Verify for a delivery that is not signed
// right.
var ErrBadSignature = errors.New("incoming: the signature does not match")

// ErrNotInstalled is the error of CanRead when the GitHub App is not installed
// on the repository, so the access of a person is unknown.
var ErrNotInstalled = errors.New("incoming: the GitHub App is not installed on the repository")

// Reader is a person whose read access is asked: who they are on GitHub.
type Reader struct {
	GitHubID int64
	Login    string
}

// Issue is an issue of an external system, as an adapter reads it.
type Issue struct {
	// SourceKey is the external key of the source the issue belongs to: owner/repo
	// for GitHub, the team ID for Linear.
	SourceKey string
	// ProjectKey is the Linear project of the issue, empty when it has none.
	ProjectKey string
	// ExternalID identifies the issue for ever: the node ID of GitHub, the ID of Linear.
	ExternalID string
	// NumberLabel is what people say: #12 or ENG-12.
	NumberLabel string
	URL         string
	Title       string
	Body        string
	// Author is the login on GitHub and the email on Linear.
	Author string
	Labels []string
	// Open is false for a closed, canceled, completed or deleted issue.
	Open bool
}

// Adapter speaks to one system.
type Adapter interface {
	Kind() string
	// CanRead reports whether the person may read the place with this external
	// key. False is a definite no. An error means that it could not be checked.
	CanRead(ctx context.Context, externalKey string, who Reader) (bool, error)
	// Verify checks the signature of a delivery. It returns ErrBadSignature.
	Verify(r *http.Request, body []byte) error
	// Parse reads a verified delivery. It returns no issue for an event it
	// ignores.
	Parse(h http.Header, body []byte) ([]Issue, error)
	// List returns the open issues of a source changed since the time.
	List(ctx context.Context, src sqlcgen.Source, since time.Time) ([]Issue, error)
	// Report writes the status comment of an item, or edits it when the item
	// has a comment already, and returns the ID of the comment.
	Report(ctx context.Context, src sqlcgen.Source, item sqlcgen.IncomingItem, text string) (string, error)
}

// Observer counts what happens. A nil Observer counts nothing.
type Observer interface {
	// Delivery counts one delivery or reconciled issue: result is ok, ignored or error.
	Delivery(kind, result string)
	// Report counts one write to an issue: result is ok or error.
	Report(kind, result string)
}

type noObserver struct{}

func (noObserver) Delivery(string, string) {}
func (noObserver) Report(string, string)   {}
