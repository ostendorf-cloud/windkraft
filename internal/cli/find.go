// SPDX-License-Identifier: Elastic-2.0

package cli

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// find returns the item a person names by ID or by name. The name is compared
// as it is first, then without regard to case. It is an error when the
// reference is empty or fits no item or more than one.
func find[T any](ctx context.Context, kind, ref string, list func(context.Context) ([]T, error), key func(T) (uuid.UUID, string)) (T, error) {
	var none T
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return none, fmt.Errorf("the %s is empty", kind)
	}
	items, err := list(ctx)
	if err != nil {
		return none, err
	}
	if id, err := uuid.Parse(ref); err == nil {
		for _, item := range items {
			if got, _ := key(item); got == id {
				return item, nil
			}
		}
		return none, fmt.Errorf("no %s with the ID %s", kind, ref)
	}
	for _, same := range []func(string, string) bool{func(a, b string) bool { return a == b }, strings.EqualFold} {
		var found []T
		for _, item := range items {
			if _, name := key(item); same(name, ref) {
				found = append(found, item)
			}
		}
		switch len(found) {
		case 0:
		case 1:
			return found[0], nil
		default:
			return none, fmt.Errorf("%d %ss are named %q: use the ID", len(found), kind, ref)
		}
	}
	return none, fmt.Errorf("no %s named %q", kind, ref)
}
