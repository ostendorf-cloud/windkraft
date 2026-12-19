// SPDX-License-Identifier: Elastic-2.0

//go:build windows

package main

import "errors"

func makeFifo(string) error { return errors.New("the file system has no named pipes on this system") }
