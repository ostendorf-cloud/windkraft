// SPDX-License-Identifier: Elastic-2.0

package gen_test

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/ostendorf-cloud/windkraft/api"
	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

func TestDocumentIsTheFileOfTheRepository(t *testing.T) {
	t.Parallel()
	want, err := os.ReadFile("../../../api/openapi.yaml")
	if err != nil {
		t.Fatalf("read the document: %v", err)
	}
	if !bytes.Equal(api.Document, want) {
		t.Errorf("api.Document has %d bytes and differs from api/openapi.yaml with %d bytes",
			len(api.Document), len(want))
	}
}

func TestGetSpec(t *testing.T) {
	t.Parallel()
	first, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("GetSpec: %v", err)
	}
	if err := first.Validate(context.Background()); err != nil {
		t.Fatalf("Validate: %v", err)
	}
	second, err := gen.GetSpec()
	if err != nil {
		t.Fatalf("GetSpec: %v", err)
	}
	title := second.Info.Title
	first.Info.Title = title + " changed"
	if second.Info.Title != title {
		t.Errorf("a change of one document reached the other: title %q", second.Info.Title)
	}
}
