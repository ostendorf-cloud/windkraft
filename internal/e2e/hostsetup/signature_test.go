// SPDX-License-Identifier: Elastic-2.0

//go:build hostsetup

package hostsetup

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/ostendorf-cloud/windkraft/internal/hosts/setup"
	"github.com/ostendorf-cloud/windkraft/internal/hostservice"
)

// signedRelease is a release that stays published, with the signature of the release workflow.
const signedRelease = "0.9.0"

// TestUpdateToARealRelease updates the service program to a published release with the pinned
// cosign, so the identity and the issuer built into the program match what the release workflow
// signs. No container is needed.
func TestUpdateToARealRelease(t *testing.T) {
	built, err := setup.New(setup.Options{})
	if err != nil {
		t.Fatal(err)
	}
	cosign, base, identity, issuer := built.Release()
	updater := func(identity string) *hostservice.Updater {
		return &hostservice.Updater{Dir: t.TempDir(), Base: base, Identity: identity, Issuer: issuer, Cosign: cosign}
	}

	right := updater(identity)
	if err := right.Update(t.Context(), "0.0.1", signedRelease); err != nil {
		t.Fatalf("update to the release %s: %v", signedRelease, err)
	}
	if _, err := os.Stat(filepath.Join(right.Dir, "current", "windkraft-runner")); err != nil {
		t.Fatalf("the release is not the current program: %v", err)
	}

	wrong := updater(identity + ".other")
	if err := wrong.Update(t.Context(), "0.0.1", signedRelease); err == nil {
		t.Fatal("a release signed by another identity was installed")
	}
	if _, err := os.Lstat(filepath.Join(wrong.Dir, "current")); !os.IsNotExist(err) {
		t.Fatalf("a refused release changed the current program: %v", err)
	}
}
