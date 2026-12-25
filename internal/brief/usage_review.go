// SPDX-License-Identifier: Elastic-2.0

package brief

import (
	"bytes"
	_ "embed" // The template is embedded.
	"fmt"
	"strings"
	"text/template"
)

//go:embed usage_review.tmpl
var usageReviewSource string

var usageReviewTmpl = template.Must(template.New("usage_review").Funcs(template.FuncMap{"data": data}).Parse(usageReviewSource))

// BuildUsageReview writes the brief of the run of a usage review. numbers is
// the input as JSON, which the server bounds. The text is data: the brief
// escapes it.
func BuildUsageReview(numbers string) (string, error) {
	var b bytes.Buffer
	if err := usageReviewTmpl.Execute(&b, numbers); err != nil {
		return "", fmt.Errorf("build usage review brief: %w", err)
	}
	return strings.TrimSpace(b.String()) + "\n", nil
}
