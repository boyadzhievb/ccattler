// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// container_version.go checks the installed nerdctl when the nerdctl runtime is selected (M358).
package runtime

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// minimumNerdctlVersion is the first nerdctl whose images cannot set nerdctl's own labels, such as the name.
var minimumNerdctlVersion = [3]int{2, 4, 0}

// nerdctlUpgradeAdvice ends every refusal of the nerdctl runtime.
const nerdctlUpgradeAdvice = "the nerdctl runtime needs 2.4.0 or newer; upgrade nerdctl. Before using " +
	"--runtime containerd instead, stop the agent and remove or resolve the existing containers of the nerdctl " +
	"runtime: they are not taken over, and one that still runs keeps its exclusive volume closed"

// CheckVersion fails unless the installed nerdctl is 2.4.0 or newer. It asks `nerdctl --version`, which needs
// no daemon; a version that cannot be read is refused.
func (containerRuntime *ContainerRuntime) CheckVersion(ctx context.Context) error {
	versionContext, cancelVersion := context.WithTimeout(ctx, nerdctlCommandTimeout)
	defer cancelVersion()
	output, versionError := containerRuntime.runNerdctl(versionContext, "--version")
	if versionError != nil {
		return fmt.Errorf("cannot read the nerdctl version (%w): %s", versionError, nerdctlUpgradeAdvice)
	}
	firstLine, _, _ := strings.Cut(strings.TrimSpace(output), "\n")
	version, found := strings.CutPrefix(strings.TrimSpace(firstLine), "nerdctl version ")
	if !found || !versionAtLeast(version, minimumNerdctlVersion) {
		return fmt.Errorf("found %q: %s", firstLine, nerdctlUpgradeAdvice)
	}
	return nil
}

// versionAtLeast reports whether a version such as "2.4.5" or "v2.4.5" is minimum or newer. A pre-release of
// the minimum is older; what cannot be read is too old.
func versionAtLeast(version string, minimum [3]int) bool {
	core, _, _ := strings.Cut(strings.TrimPrefix(strings.TrimSpace(version), "v"), "+")
	core, _, preRelease := strings.Cut(core, "-")
	parts := strings.Split(core, ".")
	if len(parts) != len(minimum) {
		return false
	}
	var numbers [3]int
	for index, part := range parts {
		number, parseError := strconv.Atoi(part)
		if parseError != nil {
			return false
		}
		numbers[index] = number
	}
	order := slices.Compare(numbers[:], minimum[:])
	return order > 0 || (order == 0 && !preRelease)
}
