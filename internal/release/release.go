// SPDX-License-Identifier: Elastic-2.0

// Package release compares the versions of releases.
package release

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var semver = regexp.MustCompile(`^(\d+)\.(\d+)\.(\d+)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?$`)

// Valid reports whether v is the version of a release, without the "v".
func Valid(v string) bool { return semver.MatchString(v) && !strings.Contains(v, "..") }

// Higher reports whether version a comes after version b. A release comes after its pre-releases,
// and pre-releases go by their parts.
func Higher(a, b string) (bool, error) {
	x, y := semver.FindStringSubmatch(a), semver.FindStringSubmatch(b)
	if x == nil || y == nil {
		return false, fmt.Errorf("%q and %q are not two release versions", a, b)
	}
	for i := 1; i <= 3; i++ {
		if c := compareParts(x[i], y[i]); c != 0 {
			return c > 0, nil
		}
	}
	switch {
	case x[4] == y[4]:
		return false, nil
	case x[4] == "":
		return true, nil
	case y[4] == "":
		return false, nil
	}
	p, q := strings.Split(x[4], "."), strings.Split(y[4], ".")
	for i := range min(len(p), len(q)) {
		if c := compareParts(p[i], q[i]); c != 0 {
			return c > 0, nil
		}
	}
	return len(p) > len(q), nil
}

func compareParts(a, b string) int {
	x, errX := strconv.Atoi(a)
	y, errY := strconv.Atoi(b)
	if errX == nil && errY == nil {
		return x - y
	}
	return strings.Compare(a, b)
}
