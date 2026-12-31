// SPDX-License-Identifier: Elastic-2.0

package problem

import "context"

type recordKey struct{}

// WithRecord returns a context in which Record hands the cause of an error
// answer to record. The edge sets it for the one log line of the request.
func WithRecord(ctx context.Context, record func(error)) context.Context {
	return context.WithValue(ctx, recordKey{}, record)
}

// Record hands the cause of an error answer to the edge. Without WithRecord it
// returns false.
func Record(ctx context.Context, err error) bool {
	if record, ok := ctx.Value(recordKey{}).(func(error)); ok {
		record(err)
		return true
	}
	return false
}
