// SPDX-License-Identifier: Elastic-2.0

package runner

import (
	"os"
	"runtime"
	"strings"

	"github.com/ostendorf-cloud/windkraft/internal/api/gen"
)

// hostPlatform is what this runner runs on, empty when it cannot tell.
func hostPlatform() string {
	release, err := os.ReadFile("/proc/sys/kernel/osrelease")
	return platformOf(runtime.GOOS, os.Getenv("KUBERNETES_SERVICE_HOST"), string(release), err == nil)
}

// platformOf names the platform by the operating system, the variable every pod has and the kernel
// release, with whether that could be read. The outermost thing the owner set up wins: a pod is a
// Kubernetes runner on any kernel, and a container is named by its machine.
func platformOf(goos, kubernetesHost, release string, releaseRead bool) string {
	switch {
	case goos != "linux":
		return ""
	case kubernetesHost != "":
		return string(gen.RunnerPlatformKubernetes)
	case !releaseRead:
		return ""
	case strings.Contains(strings.ToLower(release), "microsoft"):
		return string(gen.RunnerPlatformWSL)
	}
	return string(gen.RunnerPlatformLinux)
}
