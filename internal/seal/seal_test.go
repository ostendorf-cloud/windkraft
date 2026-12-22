// SPDX-License-Identifier: Elastic-2.0

package seal_test

import (
	"bytes"
	"errors"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/seal"
)

func TestAValueOpensOnlyWhereItWasSealed(t *testing.T) {
	t.Parallel()
	key, other := bytes.Repeat([]byte{1}, 32), bytes.Repeat([]byte{2}, 32)
	sealed, err := seal.Seal(key, []byte("table.one"), []byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	if got, err := seal.Open(key, []byte("table.one"), sealed); err != nil || string(got) != "secret" {
		t.Fatalf("open = %q, %v", got, err)
	}
	for name, tt := range map[string]struct{ key, ad []byte }{
		"another field": {key, []byte("table.two")},
		"another key":   {other, []byte("table.one")},
	} {
		if _, err := seal.Open(tt.key, tt.ad, sealed); !errors.Is(err, seal.ErrOpen) {
			t.Errorf("%s: %v, want ErrOpen", name, err)
		}
	}
}
