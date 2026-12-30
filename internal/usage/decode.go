// SPDX-License-Identifier: Elastic-2.0

// Package usage reads the token usage of agent runs and the names of the skills
// they used from the OpenTelemetry export of Claude Code.
//
// The export carries more than usage: the email address and the account of the
// person who is signed in, the organization, and, when the operator switches
// it on in the agent, prompts, answers and file paths. With the details of tools,
// which the runner switches on to learn the names of skills, it also carries
// commands and tool input. The decoder keeps an allow list of fields of two
// event types, the requests and the skill activations, and never looks at the
// rest, so nothing else reaches a file, the store or a log line.
package usage

import (
	"errors"
	"fmt"
	"math"
	"mime"
	"strconv"
	"time"

	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logsv1 "go.opentelemetry.io/proto/otlp/logs/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// ErrContentType says the body is neither OTLP protobuf nor OTLP JSON.
var ErrContentType = errors.New("unsupported content type")

// MaxEvents is the most requests one export may carry. The server also limits
// the size of the body.
const MaxEvents = 10000

// eventName is the name of the log record that reports one API request. Claude
// Code sends it as the body, with the prefix of its own scope.
const eventName = "claude_code.api_request"

// skillEventName is the body of the record that reports a used skill. Of its
// attributes only skillNameAttr is read.
const (
	skillEventName = "claude_code.skill_activated"
	skillNameAttr  = "skill.name"
)

// Event is one request to the model API.
type Event struct {
	// RequestID is the id the API gave the request. A run reports it once.
	RequestID string `json:"request_id"`
	// Model is the model that answered.
	Model string `json:"model"`
	// InputTokens excludes the tokens read from and written to the cache.
	InputTokens         int64 `json:"input_tokens"`
	OutputTokens        int64 `json:"output_tokens"`
	CacheReadTokens     int64 `json:"cache_read_tokens"`
	CacheCreationTokens int64 `json:"cache_creation_tokens"`
	// CostMicros is the estimated cost in millionths of a US dollar at list
	// price. Nil means the agent reported none.
	CostMicros *int64 `json:"cost_micros"`
	// DurationMS is the time of the request in milliseconds. Nil means not
	// reported.
	DurationMS *int64 `json:"duration_ms"`
	// QuerySource is the part of the agent that made the request.
	QuerySource string `json:"query_source"`
	// Speed is "normal" or "fast".
	Speed string `json:"speed"`
	// OccurredAt is the time of the request.
	OccurredAt time.Time `json:"occurred_at"`
}

// Result is what one export held.
type Result struct {
	// Events are the requests, in the order of the export.
	Events []Event
	// Skills are the names of the used skills, as the export holds them: a
	// name can repeat and is not checked against any limit.
	Skills []string
	// Skipped counts the requests the decoder dropped because a required field
	// is missing or invalid.
	Skipped int
}

// Decode reads an OTLP logs export. contentType is the header of the request:
// application/x-protobuf or application/json.
func Decode(contentType string, body []byte) (Result, error) {
	media, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return Result{}, fmt.Errorf("%w: %q", ErrContentType, contentType)
	}
	// LogsData has the wire format of the export request: field 1 holds the resource logs.
	// The collector package is not used, because it links gRPC into the runner.
	var req logsv1.LogsData
	switch media {
	case "application/x-protobuf":
		err = proto.Unmarshal(body, &req)
	case "application/json":
		err = protojson.UnmarshalOptions{DiscardUnknown: true}.Unmarshal(body, &req)
	default:
		return Result{}, fmt.Errorf("%w: %q", ErrContentType, media)
	}
	if err != nil {
		// The error of the parser can quote the body, so it is dropped.
		return Result{}, errors.New("the body is not a valid OTLP logs export")
	}

	var res Result
	for _, rl := range req.GetResourceLogs() {
		for _, sl := range rl.GetScopeLogs() {
			for _, rec := range sl.GetLogRecords() {
				switch rec.GetBody().GetStringValue() {
				case eventName:
				case skillEventName:
					if name := attribute(rec.GetAttributes(), skillNameAttr); name != "" {
						res.Skills = append(res.Skills, name)
					}
					continue
				default:
					continue
				}
				if len(res.Events)+res.Skipped >= MaxEvents {
					return Result{}, fmt.Errorf("the export holds more than %d requests", MaxEvents)
				}
				ev, ok := parseEvent(rec.GetAttributes(), rec.GetTimeUnixNano())
				if !ok {
					res.Skipped++
					continue
				}
				res.Events = append(res.Events, ev)
			}
		}
	}
	return res, nil
}

// attribute returns the string value of one attribute, without reading the values of the others.
func attribute(attrs []*commonpb.KeyValue, key string) string {
	for _, kv := range attrs {
		if kv.GetKey() == key {
			return str(kv.GetValue())
		}
	}
	return ""
}

// parseEvent copies the allow listed attributes of one record.
func parseEvent(attrs []*commonpb.KeyValue, nanos uint64) (Event, bool) {
	vals := make(map[string]*commonpb.AnyValue, len(attrs))
	for _, kv := range attrs {
		vals[kv.GetKey()] = kv.GetValue()
	}

	ev := Event{
		RequestID:   str(vals["request_id"]),
		Model:       str(vals["model"]),
		QuerySource: str(vals["query_source"]),
		Speed:       str(vals["speed"]),
	}
	if ev.RequestID == "" || ev.Model == "" || nanos == 0 || nanos > math.MaxInt64 {
		return Event{}, false
	}
	ev.OccurredAt = time.Unix(0, int64(nanos)).UTC() //nolint:gosec // Checked against MaxInt64 above.

	for _, f := range []struct {
		key string
		dst *int64
	}{
		{"input_tokens", &ev.InputTokens},
		{"output_tokens", &ev.OutputTokens},
		{"cache_read_tokens", &ev.CacheReadTokens},
		{"cache_creation_tokens", &ev.CacheCreationTokens},
	} {
		n, present, ok := integer(vals[f.key])
		if present && !ok || n < 0 {
			return Event{}, false
		}
		*f.dst = n
	}

	if n, present, ok := integer(vals["duration_ms"]); present && ok && n >= 0 {
		ev.DurationMS = &n
	}
	ev.cleanText()
	ev.CostMicros = cost(vals)
	return ev, true
}

// cost prefers the integer in millionths and falls back to the decimal dollar
// figure. It returns nil when neither is there or valid.
func cost(vals map[string]*commonpb.AnyValue) *int64 {
	if n, present, ok := integer(vals["cost_usd_micros"]); present && ok && n >= 0 {
		return &n
	}
	if v := vals["cost_usd"]; v != nil {
		if f, ok := v.GetValue().(*commonpb.AnyValue_DoubleValue); ok && f.DoubleValue >= 0 && f.DoubleValue < 1e12 {
			n := int64(math.Round(f.DoubleValue * 1e6))
			return &n
		}
	}
	return nil
}

func str(v *commonpb.AnyValue) string {
	if v == nil {
		return ""
	}
	return v.GetStringValue()
}

// integer reads a number that Claude Code sends as an int, a whole double or
// a string, for the reason that some of its fields change type between
// versions. present says the attribute exists, ok says it is a number.
func integer(v *commonpb.AnyValue) (n int64, present, ok bool) {
	if v == nil {
		return 0, false, false
	}
	switch x := v.GetValue().(type) {
	case *commonpb.AnyValue_IntValue:
		return x.IntValue, true, true
	case *commonpb.AnyValue_DoubleValue:
		if x.DoubleValue == math.Trunc(x.DoubleValue) && math.Abs(x.DoubleValue) < 1e15 {
			return int64(x.DoubleValue), true, true
		}
	case *commonpb.AnyValue_StringValue:
		if n, err := strconv.ParseInt(x.StringValue, 10, 64); err == nil {
			return n, true, true
		}
	}
	return 0, true, false
}
