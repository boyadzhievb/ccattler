// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// This file checks that every package step of the Ansible playbooks waits for a
// package update that the machine runs itself, for example right after its boot.
package integration

import (
	"testing"
)

// minimumAptLockWaitSeconds is the shortest wait for the apt lock a package step may have. Ansible's own
// default of 60 s was too short for an update after a boot (E2E run 53144661914).
const minimumAptLockWaitSeconds = 600

// aptModuleNames are the names of the Ansible module that takes the apt lock.
var aptModuleNames = []string{"apt", "ansible.builtin.apt"}

// aptLockWait returns the seconds an apt task waits for the lock, 0 when it does not say so, and whether the
// task is an apt task at all.
func aptLockWait(task ansibleTask) (waitSeconds int, isAptTask bool) {
	for _, moduleName := range aptModuleNames {
		moduleValue, usesModule := task.fields[moduleName]
		if !usesModule {
			continue
		}
		moduleArguments, _ := moduleValue.(map[string]any)
		waitSeconds, _ = moduleArguments["lock_timeout"].(int)
		return waitSeconds, true
	}
	return 0, false
}

// TestAnsibleAptStepsWaitForTheLock: no apt task of the playbooks and roles gives up on the apt lock early.
func TestAnsibleAptStepsWaitForTheLock(testContext *testing.T) {
	aptTaskCount := 0
	for _, task := range readAnsibleTasks(testContext) {
		waitSeconds, isAptTask := aptLockWait(task)
		if !isAptTask {
			continue
		}
		aptTaskCount++
		if waitSeconds < minimumAptLockWaitSeconds {
			testContext.Errorf("%s: task %q waits %d s for the apt lock (0: Ansible's default), want lock_timeout: %d",
				task.relativePath, task.displayName(), waitSeconds, minimumAptLockWaitSeconds)
		}
	}
	if aptTaskCount == 0 {
		testContext.Fatal("no apt task found: the check would prove nothing")
	}
}

// TestAptLockWaitReadsEveryForm: both module names are found, and a missing or unusable value counts as none.
func TestAptLockWaitReadsEveryForm(testContext *testing.T) {
	const playbook = `
- block:
    - apt: {name: curl, lock_timeout: 600}
- ansible.builtin.apt: {name: curl}
- apt: name=curl lock_timeout=600
- command: apt list
`
	tasks, parseError := parseAnsibleTasks("example.yml", []byte(playbook))
	if parseError != nil {
		testContext.Fatal(parseError)
	}
	waits := []int{}
	for _, task := range tasks {
		if waitSeconds, isAptTask := aptLockWait(task); isAptTask {
			waits = append(waits, waitSeconds)
		}
	}
	if len(waits) != 3 || waits[0] != minimumAptLockWaitSeconds || waits[1] != 0 || waits[2] != 0 {
		testContext.Errorf("waits = %v, want [600 0 0]", waits)
	}
}
