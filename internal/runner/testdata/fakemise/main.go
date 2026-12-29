// SPDX-License-Identifier: Elastic-2.0

// Command fakemise reports the Playwright setting during repository setup.
package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) != 4 || os.Args[1] != "-C" || os.Args[3] != "install" {
		os.Exit(2)
	}
	fmt.Print(os.Getenv("PLAYWRIGHT_SKIP_BROWSER_GC"))
}
