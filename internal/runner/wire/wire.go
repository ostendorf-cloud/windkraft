// SPDX-License-Identifier: Elastic-2.0

// Package wire holds the frames of the runner protocol and their codec.
//
// The frames follow the schemas Runner* of api/openapi.yaml. The generated
// code does not contain them, because no operation references them, so they
// are written here. The enums come from the generated package.
package wire

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
	"github.com/ostendorf-cloud/windkraft/internal/usage"
)

// Protocol version 5 binds push confirmation to a run, branch and commit.
const Protocol = 5

// Limits of the protocol.
const (
	// MaxTextFrame is the size of a JSON frame at most.
	MaxTextFrame = 2 << 20
	// MaxOutputPayload is the number of terminal bytes in one binary frame at most.
	MaxOutputPayload = 64 << 10
	// MaxResultSize is the size of the result file at most.
	MaxResultSize = 1 << 20
	// OutputHeaderSize is the length of the header of a binary frame.
	OutputHeaderSize = 24
)

// Close codes of the server.
const (
	CloseDisabled     = 4001
	CloseProtocol     = 4002
	CloseReplaced     = 4003
	CloseResendOutput = 4004
)

// Types of the JSON frames.
const (
	TypeHello             = "hello"
	TypeWelcome           = "welcome"
	TypeHeartbeat         = "heartbeat"
	TypeStart             = "start"
	TypeTokenWarning      = "token_warning"
	TypeStarted           = "started"
	TypeRefused           = "refused"
	TypeReady             = "ready"
	TypeSecretCaught      = "secret_caught"
	TypeFinished          = "finished"
	TypeFinishedAck       = "finished_ack"
	TypeStop              = "stop"
	TypePreReview         = "pre_review"
	TypePreReviewFinished = "pre_review_finished"
	TypeCheck             = "check"
	TypeCheckFinished     = "check_finished"
	TypeCheckCancel       = "check_cancel"
	TypeCheckRepeat       = "check_repeat"
	TypeConfirm           = "confirm"
	TypeConfirmed         = "confirmed"
	TypeCleanup           = "cleanup"
	TypeCleanupFinished   = "cleanup_finished"
	TypeAccounts          = "accounts"
	// TypeRepositoryIndex reports the decision records and the concept of a
	// repository. A server that does not know the frame ignores it.
	TypeRepositoryIndex = "repository_index"

	// Sign-in frames. The runner sends the status, the prompt and the end of a
	// sign-in. The server sends the check, the start and the cancel.
	TypeSignInStatus   = "sign_in_status"
	TypeSignInPrompt   = "sign_in_prompt"
	TypeSignInFinished = "sign_in_finished"
	TypeSignInCheck    = "sign_in_check"
	TypeSignInStart    = "sign_in_start"
	TypeSignInCancel   = "sign_in_cancel"
)

// Effects a runner asks to confirm.
const (
	Publication        = "runner"
	FeaturePublication = "publication_v1"
	EffectPublish      = "publish"
	EffectPush         = "push"
	EffectMerge        = "merge"
)

// Run states of the hello.
const (
	RunRunning  = "running"
	RunFinished = "finished"
)

// Check outcomes.
const (
	OutcomeOK      = "ok"
	OutcomeFailed  = "failed"
	OutcomeTimeout = "timeout"
	OutcomeError   = "error"
)

// Hello is the first frame of the runner.
type Hello struct {
	Type       string          `json:"type"`
	Protocol   int             `json:"protocol"`
	Version    string          `json:"version"`
	AgentTypes []gen.AgentType `json:"agent_types"`
	Problems   []string        `json:"problems"`
	Runs       []RunReport     `json:"runs"`
	Checks     []uuid.UUID     `json:"checks"`
	Workspaces []uuid.UUID     `json:"workspaces"`
	// ReadyCheck says that this runner checks its host itself and sends a ready
	// frame. Without it the server ends the state "not ready" at the hello.
	ReadyCheck bool `json:"ready_check,omitempty"`
	// Features name what the runner can do beyond the protocol version.
	Features []string `json:"features,omitempty"`
	// AllowedRepositories is the list of the runner, "owner" or "owner/repository". With the
	// feature repositories and without entries the runner serves every repository.
	AllowedRepositories []string `json:"allowed_repositories,omitempty"`
	// Boundary says whether agents run in a box. A runner of an earlier release
	// does not send it.
	Boundary *Boundary `json:"boundary,omitempty"`
	// Platform is wsl, kubernetes or linux, empty when the runner cannot tell. A runner of an
	// earlier release does not send it.
	Platform string `json:"platform,omitempty"`
}

// Boundary is the state of the box agents run in.
type Boundary struct {
	// State is active, off or unavailable.
	State string `json:"state"`
	// Reason says why no box can be built, empty when State is active.
	Reason string `json:"reason,omitempty"`
}

// RunReport is a run of the hello.
type RunReport struct {
	Lease        int64     `json:"lease,omitempty"`
	UsageEnabled *bool     `json:"usage_enabled,omitempty"`
	RunID        uuid.UUID `json:"run_id"`
	State        string    `json:"state"`
}

// Welcome answers the hello.
type Welcome struct {
	Type             string      `json:"type"`
	HeartbeatSeconds int         `json:"heartbeat_seconds"`
	Runs             []RunOffset `json:"runs"`
	// NotReady is set while the server holds the runner not ready. An older
	// server does not send it.
	NotReady *NotReadyCheck `json:"not_ready,omitempty"`
}

// NotReadyCheck is what a runner that is not ready checks besides its host.
type NotReadyCheck struct {
	// RepositoryURL is the repository that failed, empty when none did.
	RepositoryURL string `json:"repository_url,omitempty"`
	// Push says that the push to the repository failed.
	Push bool `json:"push,omitempty"`
}

// RunOffset is the number of bytes the server holds of a run.
type RunOffset struct {
	RunID          uuid.UUID `json:"run_id"`
	ReceivedOffset int64     `json:"received_offset"`
}

// Heartbeat keeps the connection alive.
type Heartbeat struct {
	Type string `json:"type"`
	// Metrics is a sample of the host of the runner. An older runner does not
	// send it, an older server ignores it.
	Metrics *Metrics `json:"metrics,omitempty"`
	// Limits are the limits of the account per agent type, as the program of
	// the agent type reported them. An agent type whose program reports none is
	// absent. An older runner does not send them, an older server ignores them.
	Limits map[string][]Limit `json:"limits,omitempty"`
	// CheckLimits lists each check that waits for the API limit of GitHub now.
	// An older runner does not send them, an older server ignores them.
	CheckLimits []CheckLimit `json:"check_limits,omitempty"`
	// AccountLimits are the limits of the further accounts.
	AccountLimits []AccountLimits `json:"account_limits,omitempty"`
}

// CheckLimit is the wait of one check for the API limit of GitHub.
type CheckLimit struct {
	CheckID uuid.UUID `json:"check_id"`
	// Until is the time the wait ends.
	Until time.Time `json:"until"`
	// WaitedSeconds is the sum of all waits of the check so far, with the one
	// that runs now up to Until.
	WaitedSeconds int `json:"waited_seconds"`
}

// The reasons a limit has no value. A reason is a fixed key, never free text.
const (
	LimitNotReported         = "not_reported"
	LimitProgramHasNoReading = "program_has_no_reading"
	LimitAPIKey              = "api_key"
	LimitReadFailed          = "read_failed"
)

// Limit is one limit of an account: the five hour window, the week or the
// limit of one model.
type Limit struct {
	// Window is "five_hour", "week" or "model:<name>".
	Window string `json:"window"`
	// LeftPercent is the share that is left, from 0 to 100. Nil when the program shows no value.
	LeftPercent *int       `json:"left_percent,omitempty"`
	ResetsAt    *time.Time `json:"resets_at,omitempty"`
	// ObservedAt is when the runner read the value, when it is older than the heartbeat.
	ObservedAt *time.Time `json:"observed_at,omitempty"`
	// Unavailable is one of the Limit* reasons and is set exactly when LeftPercent is nil.
	Unavailable string `json:"unavailable,omitempty"`
}

// Metrics is one sample of the host of a runner. A value the runner could not
// read is absent, never 0.
type Metrics struct {
	CPUPercent       *float64 `json:"cpu_percent,omitempty"`
	MemoryUsedBytes  *int64   `json:"memory_used_bytes,omitempty"`
	MemoryTotalBytes *int64   `json:"memory_total_bytes,omitempty"`
	DiskUsedBytes    *int64   `json:"disk_used_bytes,omitempty"`
	DiskTotalBytes   *int64   `json:"disk_total_bytes,omitempty"`
	UptimeSeconds    *int64   `json:"uptime_seconds,omitempty"`
}

// Start asks the runner to start a run. A run belongs to a task or to an
// initiative, exactly one: a turn of an initiative has no repository, no task
// number and no default branch.
type Start struct {
	PublicationHelper  bool  `json:"publication_helper,omitempty"`
	PictureHelper      bool  `json:"picture_helper,omitempty"`
	PrepareRebase      bool  `json:"prepare_rebase,omitempty"`
	CommandOutputChars int   `json:"command_output_chars,omitempty"`
	RunWarningTokens   int64 `json:"run_warning_tokens,omitempty"`
	RunStopTokens      int64 `json:"run_stop_tokens,omitempty"`
	TaskLimitTokens    int64 `json:"task_limit_tokens,omitempty"`

	Type         string    `json:"type"`
	RunID        uuid.UUID `json:"run_id"`
	SessionID    uuid.UUID `json:"session_id"`
	TaskID       uuid.UUID `json:"task_id"`
	InitiativeID uuid.UUID `json:"initiative_id"`
	TaskNumber   int64     `json:"task_number"`
	// Lease is the lease of the task for this run. A turn of an initiative and
	// the sorting of a message have 0.
	Lease int64 `json:"lease"`
	// Branch is the branch of the task. BranchPushed means the task reported the
	// branch on the remote. PendingPushCommit must match any existing tip.
	Branch            string `json:"branch"`
	PendingPushCommit string `json:"pending_push_commit,omitempty"`
	BranchPushed      bool   `json:"branch_pushed"`
	StepKey           string `json:"step_key"`
	Resume            bool   `json:"resume"`
	// Push says the runner pushes the branch after the step. A step that only
	// reads has it off, and a commit it leaves fails the run.
	Push bool `json:"push"`
	// PushRule is checked over the commits of the branch right before the push.
	PushRule      PushRule      `json:"push_rule"`
	RepositoryURL string        `json:"repository_url"`
	DefaultBranch string        `json:"default_branch"`
	AgentType     gen.AgentType `json:"agent_type"`
	// Model is the model to start the program with. Empty is its default.
	Model string `json:"model"`
	// Thinking is the thinking level to start the program with: low, medium or
	// high. Empty is its default.
	Thinking string `json:"thinking"`
	// Account is the provider account the run uses.
	Account string `json:"account"`
	// Login is the login directory of the account. Empty is the default login of the program.
	Login       string           `json:"login,omitempty"`
	Brief       string           `json:"brief"`
	Sections    map[string]int64 `json:"sections,omitempty"`
	TimeoutSecs int64            `json:"timeout_seconds"`
	Cols        int              `json:"cols"`
	Rows        int              `json:"rows"`
	// ReadonlyRepositories are repositories of other projects the agent may
	// read. The runner skips those its policy does not allow.
	ReadonlyRepositories []ReadonlyRepository `json:"readonly_repositories,omitempty"`
	// ReadToken is the read-only token of the run for the API of the server.
	// It is empty when the runner does not allow read access.
	ReadToken string `json:"read_token,omitempty"`
	// IndexRepositories are the repositories whose decision records and concept
	// the server asks for. The runner reports those this run prepared. An older
	// runner ignores the field.
	IndexRepositories []IndexRepository `json:"index_repositories,omitempty"`
}

// MarshalJSON leaves out the fields that belong to the other kind of run, so a
// turn of an initiative carries no task_id and a run of a task no initiative_id.
func (s Start) MarshalJSON() ([]byte, error) {
	type plain Start
	aux := struct {
		plain
		TaskID        *uuid.UUID `json:"task_id,omitempty"`
		InitiativeID  *uuid.UUID `json:"initiative_id,omitempty"`
		TaskNumber    int64      `json:"task_number,omitempty"`
		Branch        string     `json:"branch,omitempty"`
		RepositoryURL string     `json:"repository_url,omitempty"`
		DefaultBranch string     `json:"default_branch,omitempty"`
	}{plain: plain(s), TaskNumber: s.TaskNumber, Branch: s.Branch, RepositoryURL: s.RepositoryURL, DefaultBranch: s.DefaultBranch}
	if s.TaskID != uuid.Nil {
		aux.TaskID = &s.TaskID
	}
	if s.InitiativeID != uuid.Nil {
		aux.InitiativeID = &s.InitiativeID
	}
	b, err := json.Marshal(aux)
	if err != nil {
		return nil, fmt.Errorf("encode start frame: %w", err)
	}
	return b, nil
}

// PushRule is what the project asks of the commits a runner pushes.
type PushRule struct {
	RequireSignoff   bool     `json:"require_signoff"`
	RequireSignature bool     `json:"require_signature"`
	BlockedPaths     []string `json:"blocked_paths"`
}

// Limits of a push rule.
const (
	MaxBlockedPaths      = 100
	MaxBlockedPathLength = 200
)

// Active reports whether the rule asks for anything.
func (p PushRule) Active() bool {
	return p.RequireSignoff || p.RequireSignature || len(p.BlockedPaths) > 0
}

// Validate checks the rule. A pattern ends up in a file git reads, so it is a
// single line.
func (p PushRule) Validate() error {
	if len(p.BlockedPaths) > MaxBlockedPaths {
		return fmt.Errorf("blocked_paths holds more than %d patterns", MaxBlockedPaths)
	}
	for i, pat := range p.BlockedPaths {
		switch {
		case strings.TrimSpace(pat) == "":
			return fmt.Errorf("blocked_paths[%d] is empty", i)
		case len(pat) > MaxBlockedPathLength:
			return fmt.Errorf("blocked_paths[%d] is longer than %d characters", i, MaxBlockedPathLength)
		case strings.ContainsAny(pat, "\x00\r\n"):
			return fmt.Errorf("blocked_paths[%d] holds a control character", i)
		case !ValidBlockedPattern(pat):
			return fmt.Errorf("blocked_paths[%d] is not a valid pattern", i)
		}
	}
	return nil
}

// Glob turns one segment of a .gitignore pattern into a pattern of path.Match,
// which writes a negated class [^…] where .gitignore also takes [!…].
func Glob(segment string) string {
	out := []byte(segment)
	inClass := false
	for i := 0; i < len(out); i++ {
		switch {
		case out[i] == '\\':
			i++
		case !inClass && out[i] == '[':
			inClass = true
			if i+1 < len(out) && out[i+1] == '!' {
				out[i+1] = '^'
				i++
			}
		case inClass && out[i] == ']':
			inClass = false
		}
	}
	return string(out)
}

// ValidBlockedPattern reports whether the matcher of the push rule can read a
// pattern. One it cannot read would block nothing, so it is refused. A named
// class such as [[:digit:]] is one of them.
func ValidBlockedPattern(pattern string) bool {
	if strings.HasPrefix(pattern, "#") {
		return true // A comment, as in a .gitignore file.
	}
	for _, segment := range strings.Split(strings.TrimRight(pattern, " \t"), "/") {
		if strings.Contains(segment, "[:") {
			return false
		}
		// Match reads the whole pattern for its syntax, also when nothing matches.
		if _, err := path.Match(Glob(segment), ""); err != nil {
			return false
		}
	}
	return true
}

// MaxReadonlyRepositories is how many read-only repositories a start frame may carry.
const MaxReadonlyRepositories = 100

// ReadonlyRepository is a repository the agent reads and does not change.
type ReadonlyRepository struct {
	RepositoryURL string `json:"repository_url"`
	DefaultBranch string `json:"default_branch"`
}

// IndexRepository is a repository whose index the server asks for.
type IndexRepository struct {
	RepositoryURL string `json:"repository_url"`
	// Commit is the commit of the index the server holds, empty when it holds
	// none. The runner reports nothing while the default branch is there.
	Commit string `json:"commit"`
}

// Limits of the index of a repository.
const (
	// ConceptFile is the file of the concept, in the root of the repository.
	ConceptFile = "CONCEPT.md"
	// DecisionsDir holds the decision records.
	DecisionsDir = "decisions"
	// MaxIndexFile is the size of one file of an index at most.
	MaxIndexFile = 64 << 10
	// MaxDecisionRecords is how many records of one repository are read.
	MaxDecisionRecords = 300
	// MaxIndexSkipped is how many files a report names as not read at most.
	MaxIndexSkipped = 500
)

// The reasons a file of an index is not read.
const (
	SkipNoFrontMatter = "no_front_matter"
	SkipUnknownStatus = "unknown_status"
	SkipTooLarge      = "too_large"
	SkipOverLimit     = "over_limit"
)

var recordPattern = regexp.MustCompile(`^decisions/[0-9]{4}-[A-Za-z0-9._-]{1,150}\.md$`)

// RecordPath reports whether a path is the one of a decision record:
// decisions/NNNN-<slug>.md.
func RecordPath(p string) bool { return recordPattern.MatchString(p) }

// IndexPath reports whether a path may be part of an index.
func IndexPath(p string) bool { return p == ConceptFile || RecordPath(p) }

// IndexFile is one file of a repository, as it is.
type IndexFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}

// SkippedFile is a file of an index that is not read, with the reason.
type SkippedFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// RepositoryIndex reports the decision records and the concept on the default
// branch of a repository. It is the whole state: what it does not name is gone.
type RepositoryIndex struct {
	Type          string        `json:"type"`
	RunID         uuid.UUID     `json:"run_id"`
	RepositoryURL string        `json:"repository_url"`
	Commit        string        `json:"commit"`
	Files         []IndexFile   `json:"files"`
	Skipped       []SkippedFile `json:"skipped"`
}

// Started tells that the agent runs.
type Started struct {
	UsageEnabled *bool     `json:"usage_enabled,omitempty"`
	Type         string    `json:"type"`
	RunID        uuid.UUID `json:"run_id"`
	Lease        int64     `json:"lease"`
}

// Refused tells that the runner will not start the agent of a run: its host or
// the repository failed the preflight. It is no failed run.
type Refused struct {
	Type   string    `json:"type"`
	RunID  uuid.UUID `json:"run_id"`
	Reason string    `json:"reason"`
	// Host is set when the failure is one of the host: the runner is not ready
	// until it sends a ready frame. An older server ignores it.
	Host *HostFailure `json:"host,omitempty"`
	// Repository says that the check of the repository failed, without an error
	// of the host: the server holds the runner off for the project of the run
	// only. An older server ignores it, an older runner does not send it.
	Repository bool `json:"repository,omitempty"`
}

// HostFailure is an error of the host of a runner.
type HostFailure struct {
	Cause gen.RunnerNotReadyCause `json:"cause"`
	// RepositoryURL is the repository that failed, empty when none did.
	RepositoryURL string `json:"repository_url,omitempty"`
	// Push says that the push to the repository failed.
	Push bool `json:"push,omitempty"`
}

// ValidRepositoryAddress reports whether an address may name a repository a
// runner reads in its check.
func ValidRepositoryAddress(raw string) bool {
	_, err := ParseRepository(raw)
	return err == nil
}

// Ready tells that the check of the host passed.
type Ready struct {
	Type string `json:"type"`
}

// SecretCaught tells that the runner found a secret in a text of a run and
// removed it, or refused to push it. It never holds the value. It is sent once
// per run and login. A server that does not know the frame ignores it.
type SecretCaught struct {
	Type  string    `json:"type"`
	RunID uuid.UUID `json:"run_id"`
	// Place is where it was found: one of the Place constants.
	Place string `json:"place"`
	// Source is where the value comes from: one of the Source constants.
	Source string `json:"source"`
	// Name is the variable, or the kind of token of a pattern. It is empty for a login the source names.
	Name string `json:"name"`
}

// The places a secret is found in.
const (
	PlaceOutput = "output"
	PlaceResult = "result"
	PlaceError  = "error"
	PlaceCommit = "commit"
)

// MaxRefusedReason is the longest reason of a refused frame, in characters.
const MaxRefusedReason = 2000

var titleRule = regexp.MustCompile(`#\d+|\(\s*#?\d+\s*\)\s*$`)

// HasTaskNumber reports a task number or a trailing squash number.
func HasTaskNumber(title string) bool { return titleRule.MatchString(title) }

var conventionalTitle = regexp.MustCompile(`^(feat|fix|docs|test|refactor|perf|build|ci|chore|revert)(\([a-z0-9._/-]+\))?!?: \S.*$`)

// PublicationTitle checks the reviewed project's title format. The default
// follows the same subject rules as scripts/commit_msg.py.
func PublicationTitle(title, pattern string, limit int) bool {
	if limit == 0 {
		limit = 72
	}
	if limit < 1 || limit > 256 || utf8.RuneCountInString(title) > limit || strings.TrimSpace(title) != title || strings.ContainsAny(title, "\r\n") || titleRule.MatchString(title) {
		return false
	}
	if pattern == "" {
		return conventionalTitle.MatchString(title) && !strings.HasSuffix(title, ".")
	}
	if len(pattern) > 512 {
		return false
	}
	rule, err := regexp.Compile("^(?:" + pattern + ")$")
	return err == nil && rule.MatchString(title) && strings.Contains(title, " ")
}

// PublicationPicture binds a public caption to the exact PNG inspected by the helper.
type PublicationPicture struct {
	Name, SHA256, Caption string
}

// PublicationInput contains only the reviewed text and approved settings.
type PublicationInput struct {
	Attachments                 []PublicationPicture
	TitlePattern                string
	TitleLimit                  int
	PreparedHead                string
	Missing                     string
	Pictures                    bool
	PictureNote                 string
	Retried                     bool
	NeedsTitle                  bool
	Title                       string
	GitOnly                     bool
	Head, Diff, URL, Linked     string
	Summary, Why, Tests, Reason string
	Labels                      []string
	Draft                       bool
}

// Finished tells that a run ended.
type Finished struct {
	CheckedHead         string    `json:"checked_head,omitempty"`
	WarningTokensUsed   int64     `json:"warning_tokens_used,omitempty"`
	StoppedByTokenLimit bool      `json:"stopped_by_token_limit,omitempty"`
	SignedOut           bool      `json:"signed_out,omitempty"`
	Type                string    `json:"type"`
	RunID               uuid.UUID `json:"run_id"`
	// Lease is the lease of the start frame. The server drops a result of a
	// lower lease than the lease of the task.
	Lease          int64      `json:"lease"`
	ExitCode       *int       `json:"exit_code"`
	OutputSize     int64      `json:"output_size"`
	TimedOut       bool       `json:"timed_out"`
	Stopped        bool       `json:"stopped"`
	UsageLimit     bool       `json:"usage_limit"`
	UsageLimitUtil *time.Time `json:"usage_limit_until,omitempty"`
	Result         *string    `json:"result"`
	Error          *string    `json:"error"`
	// Usage is what the agent used, filtered on the host. An older runner does
	// not send it, an older server ignores it.
	Usage *Usage `json:"usage,omitempty"`
	// Context is the size of the brief, the loaded plugins and the used skills.
	// It is left out when all are unknown. An older runner does not send it, an
	// older server ignores it.
	Context *RunContext `json:"context,omitempty"`
	// BranchMoved tells whether the tip of the task branch in the worktree
	// differs from the tip when the run started. A recovered run sends it too. It
	// is left out when the tip at the start is unknown. An older runner does not
	// send it, an older server ignores it.
	BranchMoved *bool `json:"branch_moved,omitempty"`
	// MovedTipPushed is true when the tip moved as BranchMoved says and the
	// remote branch holds that tip after the run. A recovered run says it too. It
	// is left out when the tip at the start of the run is unknown. An older runner
	// does not send it, an older server ignores it.
	MovedTipPushed *bool `json:"moved_tip_pushed,omitempty"`
	// Interrupted tells that the runner shut down or restarted and the run left
	// no valid result. An older runner does not send it, an older server ignores it.
	Interrupted bool `json:"interrupted,omitempty"`
	// Pushed tells whether the branch of the task is on the remote after the
	// run. Absent counts as pushed, so the server never renames a branch it
	// cannot be sure about.
	Pushed *bool `json:"pushed,omitempty"`
	// DiffIdentity identifies the hand-written diff of the task branch against
	// the default branch. An older runner does not send it, an older server
	// ignores it, and it is absent when the runner could not compute it.
	DiffIdentity *string `json:"diff_identity,omitempty"`
	// ChangeIdentity identifies the added and removed lines of the task alone,
	// without the lines around them. The server counts returns with it. An older
	// runner does not send it, an older server ignores it.
	ChangeIdentity *string `json:"change_identity,omitempty"`
	// PushedCommit is the commit of the task branch on the remote, as the runner
	// saw it when the run ended. It is left out when the branch is not on the
	// remote. An older runner does not send it, an older server ignores it.
	PushedCommit *string `json:"pushed_commit,omitempty"`
	// VerifiedPush names a confirmed commit verified on origin. FailedPushes
	// can accompany it when later attempts left that commit in place.
	VerifiedPush string   `json:"verified_push,omitempty"`
	FailedPushes []string `json:"failed_pushes,omitempty"`
}

// Usage is the usage of one run: the sums and the single requests. It holds
// no prompt, no answer and nothing about the account of the agent.
type Usage = usage.Report

// FinishedAck confirms a finished frame.
type FinishedAck struct {
	Type  string    `json:"type"`
	RunID uuid.UUID `json:"run_id"`
}

// Stop asks the runner to end a run.
type Stop struct {
	Type  string    `json:"type"`
	RunID uuid.UUID `json:"run_id"`
}

// Check asks the runner to run a built-in action.
type Check struct {
	Type           string          `json:"type"`
	CheckID        uuid.UUID       `json:"check_id"`
	TaskID         uuid.UUID       `json:"task_id"`
	Lease          int64           `json:"lease"`
	Action         gen.CheckAction `json:"action"`
	RepositoryURL  string          `json:"repository_url"`
	PullRequestURL string          `json:"pull_request_url"`
	TimeoutSecs    int64           `json:"timeout_seconds"`
}

// CheckFinished answers a check.
type CheckFinished struct {
	Type    string    `json:"type"`
	CheckID uuid.UUID `json:"check_id"`
	Lease   int64     `json:"lease"`
	Outcome string    `json:"outcome"`
	Detail  string    `json:"detail,omitempty"`
	// Conflict marks a failed check whose only cause is that the pull request
	// conflicts with its base branch.
	Conflict bool `json:"conflict,omitempty"`
	// ChangedLines are the lines of the merged pull request. They are set only
	// on a merge that ended ok, and only when the runner could read them.
	ChangedLines *ChangedLines `json:"changed_lines,omitempty"`
}

// ChangedLines are the added and removed lines of a pull request, as GitHub
// counts them.
type ChangedLines struct {
	Added   int64 `json:"added"`
	Removed int64 `json:"removed"`
}

// Limits of CheckRepeat.
const (
	MaxRepeatChecks    = 100
	MaxRepeatCheckName = 200
)

// CheckRepeat tells that the failed checks of a pending check run again.
// Checks is empty when no repeat runs any more.
type CheckRepeat struct {
	Type    string    `json:"type"`
	CheckID uuid.UUID `json:"check_id"`
	Checks  []string  `json:"checks"`
}

// CheckCancel ends a check.
type CheckCancel struct {
	Type    string    `json:"type"`
	CheckID uuid.UUID `json:"check_id"`
}

// Confirm asks the server whether the runner is still responsible for a task,
// before the runner pushes or merges.
type Confirm struct {
	Type      string     `json:"type"`
	RunID     *uuid.UUID `json:"run_id,omitempty"`
	Branch    string     `json:"branch,omitempty"`
	Commit    string     `json:"commit,omitempty"`
	ConfirmID uuid.UUID  `json:"confirm_id"`
	TaskID    uuid.UUID  `json:"task_id"`
	Lease     int64      `json:"lease"`
	Effect    string     `json:"effect"`
}

// Confirmed answers a confirm frame.
type Confirmed struct {
	Type      string    `json:"type"`
	ConfirmID uuid.UUID `json:"confirm_id"`
	OK        bool      `json:"ok"`
	Reason    string    `json:"reason,omitempty"`
}

// MaxConfirmReason is the longest reason of a confirmed frame, in characters.
const MaxConfirmReason = 500

// LowerHex reports whether s is a nonempty string of lowercase hexadecimal digits.
func LowerHex(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// IsObjectID accepts full SHA-1 and SHA-256 IDs, including the deletion marker.
func IsObjectID(id string) bool { return (len(id) == 40 || len(id) == 64) && LowerHex(id) }

// ValidCommit accepts full object IDs except the deletion marker.
func ValidCommit(id string) bool { return IsObjectID(id) && strings.Trim(id, "0") != "" }

// Validate checks a confirm frame.
func (c *Confirm) Validate() error {
	var errs []error
	if c.ConfirmID == uuid.Nil || c.TaskID == uuid.Nil {
		errs = append(errs, errors.New("confirm_id and task_id are required"))
	}
	if c.Lease < 0 {
		errs = append(errs, errors.New("lease is negative"))
	}
	if (c.Effect == EffectPush || c.Effect == EffectPublish) && (c.RunID == nil || *c.RunID == uuid.Nil || !ValidTaskBranch(c.Branch) || !ValidCommit(c.Commit)) {
		errs = append(errs, errors.New("push requires run_id, branch and commit"))
	}
	if c.Effect != EffectPush && c.Effect != EffectMerge && c.Effect != EffectPublish {
		errs = append(errs, fmt.Errorf("unknown effect %q", c.Effect))
	}
	return errors.Join(errs...)
}

// FeatureCheckedCleanup is the feature of the hello of a runner that checks a
// workspace for work that is not pushed before a cleanup with KeepUnpushed.
const FeatureCheckedCleanup = "checked_cleanup"

// Cleanup asks the runner to remove the workspace of a task.
type Cleanup struct {
	Type       string    `json:"type"`
	TaskID     uuid.UUID `json:"task_id"`
	TaskNumber int64     `json:"task_number"`
	// Branch is the branch of the task, deleted with the workspace.
	Branch string `json:"branch"`
	// KeepUnpushed leaves a workspace that holds work the remote lacks.
	KeepUnpushed bool `json:"keep_unpushed,omitempty"`
}

// CleanupFinished answers a cleanup.
type CleanupFinished struct {
	Type   string    `json:"type"`
	TaskID uuid.UUID `json:"task_id"`
	// Kept says that the runner keeps the workspace, after a cleanup with KeepUnpushed.
	Kept bool `json:"kept,omitempty"`
}

// FrameTooLargeError says that an encoded frame is above the text limit.
type FrameTooLargeError struct {
	// Size is the size of the encoded frame and Limit the size at most, in bytes.
	Size, Limit int
}

func (e *FrameTooLargeError) Error() string {
	return fmt.Sprintf("frame of %d bytes exceeds %d", e.Size, e.Limit)
}

// Marshal encodes a frame. It refuses a frame above the text limit with a
// *FrameTooLargeError.
func Marshal(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, fmt.Errorf("encode frame: %w", err)
	}
	b := bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
	if len(b) > MaxTextFrame {
		return nil, &FrameTooLargeError{Size: len(b), Limit: MaxTextFrame}
	}
	return b, nil
}

// ErrUnknownType is returned for a frame type the runner does not know.
var ErrUnknownType = errors.New("unknown frame type")

// Parse decodes a JSON frame sent by the server into a pointer to its struct.
// The pointer type is Welcome, Start, Stop, FinishedAck, Check, CheckCancel,
// Cleanup, SignInCheck, SignInStart, SignInCancel, Accounts or Confirmed. A frame of another known type is ErrUnknownType too, because the
// server never sends it.
func Parse(data []byte) (any, error) {
	if len(data) > MaxTextFrame {
		return nil, fmt.Errorf("frame of %d bytes exceeds %d", len(data), MaxTextFrame)
	}
	var head struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fmt.Errorf("decode frame type: %w", err)
	}
	var target any
	switch head.Type {
	case TypeWelcome:
		target = &Welcome{}
	case TypeStart:
		target = &Start{}
	case TypeStop:
		target = &Stop{}
	case TypeFinishedAck:
		target = &FinishedAck{}
	case TypePreReview:
		target = &gen.RunnerPreReview{}
	case TypeCheck:
		target = &Check{}
	case TypeCheckCancel:
		target = &CheckCancel{}
	case TypeCleanup:
		target = &Cleanup{}
	case TypeSignInCheck:
		target = &SignInCheck{}
	case TypeSignInStart:
		target = &SignInStart{}
	case TypeSignInCancel:
		target = &SignInCancel{}
	case TypeAccounts:
		target = &Accounts{}
	case TypeConfirmed:
		target = &Confirmed{}
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnknownType, head.Type)
	}
	if err := json.Unmarshal(data, target); err != nil {
		return nil, fmt.Errorf("decode %s frame: %w", head.Type, err)
	}
	return target, nil
}

// EncodeOutput builds a binary frame: 16 bytes run ID, 8 bytes big endian
// offset, then the terminal bytes.
func EncodeOutput(runID uuid.UUID, offset int64, data []byte) ([]byte, error) {
	if len(data) > MaxOutputPayload {
		return nil, fmt.Errorf("output frame of %d bytes exceeds %d", len(data), MaxOutputPayload)
	}
	if offset < 0 {
		return nil, errors.New("negative output offset")
	}
	out := make([]byte, OutputHeaderSize, OutputHeaderSize+len(data))
	copy(out, runID[:])
	binary.BigEndian.PutUint64(out[16:], uint64(offset)) //nolint:gosec // checked above, never negative
	return append(out, data...), nil
}

// DecodeOutput reads a binary frame.
func DecodeOutput(frame []byte) (runID uuid.UUID, offset int64, data []byte, err error) {
	if len(frame) < OutputHeaderSize {
		return uuid.Nil, 0, nil, fmt.Errorf("output frame of %d bytes is shorter than its header", len(frame))
	}
	if len(frame)-OutputHeaderSize > MaxOutputPayload {
		return uuid.Nil, 0, nil, errors.New("output frame is larger than 64 KiB")
	}
	copy(runID[:], frame[:16])
	raw := binary.BigEndian.Uint64(frame[16:24])
	if raw > 1<<62 {
		return uuid.Nil, 0, nil, errors.New("output offset out of range")
	}
	return runID, int64(raw), frame[OutputHeaderSize:], nil
}

var (
	stepKeyPattern = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	repoPattern    = regexp.MustCompile(`^(git@github\.com:|https://github\.com/)([A-Za-z0-9][A-Za-z0-9-]*)/([A-Za-z0-9._-]+?)(\.git)?$`)
	branchPattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$`)
	modelPattern   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,99}$`)
)

// Repository is a parsed repository URL.
type Repository struct {
	Owner string
	Name  string
}

// Key is a name for the repository that is safe as a directory name.
func (r Repository) Key() string {
	return strings.ToLower(r.Owner) + "__" + strings.ToLower(r.Name)
}

// Slug is owner/name.
func (r Repository) Slug() string { return r.Owner + "/" + r.Name }

// ParseRepository checks a repository URL against the pattern of the contract.
func ParseRepository(raw string) (Repository, error) {
	if len(raw) > 300 {
		return Repository{}, errors.New("repository URL is longer than 300 characters")
	}
	m := repoPattern.FindStringSubmatch(raw)
	if m == nil {
		return Repository{}, errors.New("repository URL is not a GitHub repository in the SSH or HTTPS form")
	}
	repo := Repository{Owner: m[2], Name: m[3]}
	if onlyDots(repo.Owner) || onlyDots(repo.Name) {
		return Repository{}, errors.New("repository URL has an invalid name")
	}
	return repo, nil
}

func onlyDots(s string) bool { return strings.Trim(s, ".") == "" }

// Validate checks a start frame. Its values end up in paths and command lines.
func (s *Start) Validate(policy Policy) error {
	var errs []error
	if s.PublicationHelper && (s.Push || s.StepKey != "open_pr" || s.AgentType == Publication) || s.PrepareRebase && !s.PublicationHelper || s.PictureHelper && (!s.PublicationHelper || s.PrepareRebase || s.InitiativeID != uuid.Nil) {
		errs = append(errs, errors.New("invalid publication helper"))
	}
	if s.CommandOutputChars != 0 && (s.CommandOutputChars < 4000 || s.CommandOutputChars > 128000) {
		errs = append(errs, errors.New("command_output_chars out of range"))
	}
	if s.RunWarningTokens < 0 || s.RunStopTokens < 0 || s.TaskLimitTokens < 0 || s.RunStopTokens > 0 && s.RunWarningTokens >= s.RunStopTokens {
		errs = append(errs, errors.New("invalid token limits"))
	}
	if s.PendingPushCommit != "" && !ValidCommit(s.PendingPushCommit) {
		errs = append(errs, errors.New("invalid pending push commit"))
	}
	if s.RunID == uuid.Nil || s.SessionID == uuid.Nil {
		errs = append(errs, errors.New("run_id and session_id are required"))
	}
	if (s.TaskID == uuid.Nil) == (s.InitiativeID == uuid.Nil) {
		errs = append(errs, errors.New("exactly one of task_id and initiative_id is required"))
	}
	// A task that was bound before the lease existed has lease 0 until it moves.
	if s.Lease < 0 {
		errs = append(errs, errors.New("lease is negative"))
	}
	if err := s.PushRule.Validate(); err != nil {
		errs = append(errs, err)
	}
	if !stepKeyPattern.MatchString(s.StepKey) {
		errs = append(errs, errors.New("step_key does not match the pattern"))
	}
	if s.InitiativeID != uuid.Nil {
		// A turn of an initiative has no repository: it runs in an empty directory.
		if s.TaskNumber != 0 || s.Branch != "" || s.RepositoryURL != "" || s.DefaultBranch != "" || len(s.ReadonlyRepositories) > 0 {
			errs = append(errs, errors.New("a start for an initiative carries no task_number, branch, repository, default_branch or readonly_repositories"))
		}
	} else {
		if s.TaskNumber < 1 || s.TaskNumber > 1<<40 {
			errs = append(errs, errors.New("task_number out of range"))
		}
		if !ValidTaskBranch(s.Branch) {
			errs = append(errs, errors.New("branch is not a valid branch name of a task"))
		}
		if repo, err := ParseRepository(s.RepositoryURL); err != nil {
			errs = append(errs, err)
		} else if !policy.RepositoryAllowed(repo) {
			errs = append(errs, fmt.Errorf("repository %s is not on the list of repositories of this runner", repo.Slug()))
		}
		if !ValidBranch(s.DefaultBranch) {
			errs = append(errs, errors.New("default_branch is not a valid branch name"))
		}
	}
	if s.Login != "" && !ValidLogin(s.Login) {
		errs = append(errs, errors.New("login does not match the pattern"))
	}
	if s.Model != "" && !modelPattern.MatchString(s.Model) {
		errs = append(errs, errors.New("model does not match the pattern"))
	}
	if s.Thinking != "" && !slices.Contains([]string{"low", "medium", "high"}, s.Thinking) {
		errs = append(errs, errors.New("thinking is not low, medium or high"))
	}
	if len(s.Brief) > 1<<20 || strings.ContainsRune(s.Brief, 0) {
		errs = append(errs, errors.New("brief is too long or holds a NUL byte"))
	}
	if s.TimeoutSecs < 1 || s.TimeoutSecs > 7*24*3600 {
		errs = append(errs, errors.New("timeout_seconds out of range"))
	}
	if s.Cols < 1 || s.Cols > 1000 || s.Rows < 1 || s.Rows > 1000 {
		errs = append(errs, errors.New("cols or rows out of range"))
	}
	runnerOnly := (s.AgentType == Publication && s.StepKey == "open_pr" && s.InitiativeID == uuid.Nil && s.Push && s.Branch != s.DefaultBranch)
	if !s.AgentType.Valid() && !runnerOnly {
		errs = append(errs, fmt.Errorf("unknown agent type %q", s.AgentType))
	}
	if len(s.ReadonlyRepositories) > MaxReadonlyRepositories {
		errs = append(errs, fmt.Errorf("readonly_repositories holds more than %d entries", MaxReadonlyRepositories))
	}
	for i, r := range s.ReadonlyRepositories {
		// A repository the policy does not allow is no error: the runner skips it.
		if _, err := ParseRepository(r.RepositoryURL); err != nil {
			errs = append(errs, fmt.Errorf("readonly_repositories[%d]: %w", i, err))
		}
		if !ValidBranch(r.DefaultBranch) {
			errs = append(errs, fmt.Errorf("readonly_repositories[%d]: default_branch is not a valid branch name", i))
		}
	}
	return errors.Join(errs...)
}

// IsCommit reports whether a ref is a full commit: 40 lowercase hexadecimal characters.
func IsCommit(ref string) bool { return len(ref) == 40 && LowerHex(ref) }

// ValidPinnedRef reports whether a pin is a full commit or a tag name. A
// branch is not a pin, and the name cannot tell it from a tag: whoever fetches
// it asks for `refs/tags/<ref>` only, so a branch fails there.
//
// Forty hex digits in upper case are refused: they look like a commit, git
// does not take them as one, and a tag of that form would be a trap.
func ValidPinnedRef(ref string) bool {
	if len(ref) == 40 && !IsCommit(ref) && isHex(ref) {
		return false
	}
	return IsCommit(ref) || ValidBranch(ref)
}

func isHex(s string) bool {
	for _, c := range s {
		if (c < '0' || c > '9') && (c < 'a' || c > 'f') && (c < 'A' || c > 'F') {
			return false
		}
	}
	return true
}

// ValidBranch reports whether a name is safe as a branch name in a command line and a ref.
func ValidBranch(name string) bool {
	if !branchPattern.MatchString(name) {
		return false
	}
	if strings.Contains(name, "..") || strings.Contains(name, "//") || strings.HasSuffix(name, "/") ||
		strings.HasSuffix(name, ".") || strings.HasSuffix(name, ".lock") || strings.Contains(name, "/.") {
		return false
	}
	return true
}

// MaxTaskBranch is the longest name of a task branch, in characters.
const MaxTaskBranch = 60

// TaskBranchTypes are the types a task branch may start with, the types of a
// conventional commit.
var TaskBranchTypes = []string{"feat", "fix", "chore", "docs", "refactor", "test", "ci", "build", "perf", "style", "revert"}

var (
	legacyTaskBranch = regexp.MustCompile(`^windkraft/[0-9]{1,15}$`)
	taskBranchSlug   = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
)

// NamedTaskBranch reports whether a name has the form <type>/<slug> with a type
// of TaskBranchTypes. It is the form an agent and a person may choose.
func NamedTaskBranch(name string) bool {
	if len(name) > MaxTaskBranch || !ValidBranch(name) {
		return false
	}
	kind, slug, ok := strings.Cut(name, "/")
	return ok && slices.Contains(TaskBranchTypes, kind) && taskBranchSlug.MatchString(slug)
}

// ValidTaskBranch reports whether a name is the branch of a task: the legacy
// form windkraft/<number> or the form <type>/<slug>.
func ValidTaskBranch(name string) bool {
	if !ValidBranch(name) {
		return false
	}
	return legacyTaskBranch.MatchString(name) || NamedTaskBranch(name)
}

// Validate checks a cleanup frame.
func (c *Cleanup) Validate() error {
	if c.TaskID == uuid.Nil {
		return errors.New("task_id is required")
	}
	if c.TaskNumber < 1 || c.TaskNumber > 1<<40 {
		return errors.New("task_number out of range")
	}
	if !ValidTaskBranch(c.Branch) {
		return errors.New("branch is not a valid branch name of a task")
	}
	return nil
}

// Validate checks a check frame.
func (c *Check) Validate() error {
	var errs []error
	if c.CheckID == uuid.Nil || c.TaskID == uuid.Nil {
		errs = append(errs, errors.New("check_id and task_id are required"))
	}
	if c.TimeoutSecs < 1 || c.TimeoutSecs > 7*24*3600 {
		errs = append(errs, errors.New("timeout_seconds out of range"))
	}
	if c.Lease < 0 {
		errs = append(errs, errors.New("lease is negative"))
	}
	if !c.Action.Valid() {
		errs = append(errs, fmt.Errorf("unknown action %q", c.Action))
	}
	return errors.Join(errs...)
}

// TokenWarning reports the first crossing of a run warning.
type TokenWarning struct {
	Type  string    `json:"type"`
	RunID uuid.UUID `json:"run_id"`
	Lease int64     `json:"lease"`
	Used  int64     `json:"used"`
}
