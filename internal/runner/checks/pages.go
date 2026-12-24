// SPDX-License-Identifier: Elastic-2.0

package checks

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// allPages reads every page of a list of GitHub: the items under key, each
// named by its id. get reads one page into its first argument, and its error
// comes back unchanged. A list that GitHub does not give in full is an error,
// so that a part of it never passes for the whole.
func allPages[T any](path, key, what string, id func(T) int64, get func(into any, path string) error) ([]T, error) {
	sep := "?"
	if strings.Contains(path, "?") {
		sep = "&"
	}
	var all []T
	at := map[int64]int{}
	total := 0
	for page := 1; ; page++ {
		var body map[string]json.RawMessage
		if err := get(&body, path+sep+"per_page=100&page="+strconv.Itoa(page)); err != nil {
			return nil, err
		}
		var count int
		var items []T
		for name, into := range map[string]any{"total_count": &count, key: &items} {
			if raw, ok := body[name]; ok {
				if err := json.Unmarshal(raw, into); err != nil {
					return nil, fmt.Errorf("read gh api: %w", err)
				}
			}
		}
		total = max(total, count)
		before := len(all)
		for _, item := range items {
			// A list can move between two pages. The later copy is the newer state.
			if i, ok := at[id(item)]; ok {
				all[i] = item
				continue
			}
			at[id(item)] = len(all)
			all = append(all, item)
		}
		if len(all) >= total {
			return all, nil
		}
		if len(all) == before {
			return nil, fmt.Errorf("GitHub listed %d of %d %s", len(all), total, what)
		}
	}
}
