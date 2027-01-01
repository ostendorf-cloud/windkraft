// SPDX-License-Identifier: Elastic-2.0

package httpserver

func RoutesWithoutSession() []string {
	var patterns []string
	for pattern := range exemptFromSession {
		patterns = append(patterns, pattern)
	}
	for _, route := range hookRoutes(nil, nil, "") {
		if isHookPattern(route.Pattern) {
			patterns = append(patterns, route.Pattern)
		}
	}
	if isHookPattern(PatternGitHubChecksWebhook) {
		patterns = append(patterns, PatternGitHubChecksWebhook)
	}
	return append(patterns, patternRunnerConnect)
}
