// SPDX-License-Identifier: Elastic-2.0

package httpserver

func RoutesWithoutSession() []string {
	var patterns []string
	for pattern := range exemptFromSession {
		patterns = append(patterns, pattern)
	}
	for _, route := range hookRoutes(nil, nil, "") {
		patterns = append(patterns, route.Pattern)
	}
	return append(patterns, PatternGitHubChecksWebhook, patternRunnerConnect)
}
