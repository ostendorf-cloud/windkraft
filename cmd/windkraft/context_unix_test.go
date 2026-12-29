// SPDX-License-Identifier: Elastic-2.0

//go:build linux || darwin

package main

import (
	"os"
	"testing"

	"golang.org/x/sys/unix"
)

func TestContextCreateFromUnixDevice(t *testing.T) {
	t.Parallel()
	t.Run("null", func(t *testing.T) {
		t.Parallel()
		in, err := os.Open(os.DevNull)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = in.Close() })
		checkContextInput(t, in, "null")
	})
	t.Run("socket", func(t *testing.T) {
		t.Parallel()
		pair, err := unix.Socketpair(unix.AF_UNIX, unix.SOCK_STREAM, 0)
		if err != nil {
			t.Fatal(err)
		}
		in := os.NewFile(uintptr(pair[0]), "input")
		out := os.NewFile(uintptr(pair[1]), "output")
		t.Cleanup(func() { _ = in.Close() })
		if _, err := out.WriteString(secret + "\n"); err != nil {
			_ = out.Close()
			t.Fatal(err)
		}
		if err := out.Close(); err != nil {
			t.Fatal(err)
		}
		checkContextInput(t, in, "socket")
	})
}
