// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// Package integration contains integration tests for the CCattler container
// orchestrator. This file checks that the Ansible roles never change the host
// firewall and that the controlplane role shows setup.sh's output (M291).
package integration

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// ansibleDirectory is the directory whose playbooks and role task files are checked.
const ansibleDirectory = "deploy/ansible"

// controlplaneTasksPath is the controlplane role's task file, which runs setup.sh.
const controlplaneTasksPath = "deploy/ansible/roles/controlplane/tasks/main.yml"

// setupScriptName is the script cca init writes; its output lists the firewall commands.
const setupScriptName = "setup.sh"

// ansibleNestedTaskKeys are the keys under which a task or a play holds more tasks.
var ansibleNestedTaskKeys = []string{"block", "rescue", "always", "tasks", "pre_tasks", "post_tasks", "handlers"}

// firewallModuleNames are the Ansible modules that change ufw or firewalld rules.
var firewallModuleNames = map[string]bool{
	"ufw": true, "community.general.ufw": true, "firewalld": true, "ansible.posix.firewalld": true,
}

// iptablesModuleNames are the iptables module names; a task with `policy:` changes a chain policy.
var iptablesModuleNames = map[string]bool{"iptables": true, "ansible.builtin.iptables": true}

// shellModuleNames are the modules whose text runs as a command line.
var shellModuleNames = map[string]bool{
	"command": true, "shell": true, "ansible.builtin.command": true, "ansible.builtin.shell": true,
}

// debugModuleNames are the module names that print a value in the Ansible run.
var debugModuleNames = map[string]bool{"debug": true, "ansible.builtin.debug": true}

// commandStartPattern is what may come right before a command name: the line
// start, whitespace, a shell operator, a quote (`sh -c "ufw …"`) or a path (`/usr/sbin/ufw`).
const commandStartPattern = `(?:^|[\s;&|("'/])`

// ufwCommandPattern matches a ufw invocation in a shell or command line.
var ufwCommandPattern = regexp.MustCompile(commandStartPattern + `ufw(?:[\s"';)]|$)`)

// firewallCmdPattern matches a firewall-cmd invocation and captures its first argument.
var firewallCmdPattern = regexp.MustCompile(commandStartPattern + `firewall-cmd(?:\s+([^\s"';)]+))?`)

// firewallCmdReadOnlyArgument is the only firewall-cmd argument allowed (it reads state).
const firewallCmdReadOnlyArgument = "--state"

// iptablesPolicyPattern matches an iptables or ip6tables call that sets a chain policy.
var iptablesPolicyPattern = regexp.MustCompile(`\bip6?tables\b[^\n;&|]*\s(-P|--policy)(\s|$)`)

// ansibleTask is one task read from a task file or a play, with the file it came from.
type ansibleTask struct {
	relativePath string         // file the task is in, relative to the project root
	fields       map[string]any // the task's keys (module, name, register, when, ...)
}

// displayName returns the task's name, or its module keys when it has no name.
func (task ansibleTask) displayName() string {
	if taskName, isString := task.fields["name"].(string); isString && taskName != "" {
		return taskName
	}
	return fmt.Sprintf("unnamed task with keys %v", sortedMapKeys(task.fields))
}

// sortedMapKeys returns a map's keys in sorted order, for deterministic output.
func sortedMapKeys(fields map[string]any) []string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// collectAnsibleTasks returns every task in a parsed YAML document, descending
// into blocks and plays. A document that is not a list (group_vars) has none.
func collectAnsibleTasks(relativePath string, document any) []ansibleTask {
	entries, isList := document.([]any)
	if !isList {
		return nil
	}
	var tasks []ansibleTask
	for _, entry := range entries {
		fields, isMap := entry.(map[string]any)
		if !isMap {
			continue
		}
		_, isPlay := fields["hosts"]
		if !isPlay {
			tasks = append(tasks, ansibleTask{relativePath: relativePath, fields: fields})
		}
		for _, nestedKey := range ansibleNestedTaskKeys {
			tasks = append(tasks, collectAnsibleTasks(relativePath, fields[nestedKey])...)
		}
	}
	return tasks
}

// parseAnsibleTasks parses one Ansible YAML file and returns its tasks.
func parseAnsibleTasks(relativePath string, fileContents []byte) ([]ansibleTask, error) {
	var document any
	if parseError := yaml.Unmarshal(fileContents, &document); parseError != nil {
		return nil, fmt.Errorf("%s: %w", relativePath, parseError)
	}
	return collectAnsibleTasks(relativePath, document), nil
}

// commandLineText returns the text a command or shell module runs: the
// string form, or the cmd/argv of the map form (argv elements joined with spaces).
func commandLineText(moduleValue any) string {
	switch typedValue := moduleValue.(type) {
	case string:
		return typedValue
	case map[string]any:
		if commandText, isString := typedValue["cmd"].(string); isString {
			return commandText
		}
		if argvElements, isList := typedValue["argv"].([]any); isList {
			argvWords := make([]string, 0, len(argvElements))
			for _, argvElement := range argvElements {
				argvWords = append(argvWords, fmt.Sprint(argvElement))
			}
			return strings.Join(argvWords, " ")
		}
	}
	return fmt.Sprint(moduleValue)
}

// firewallCommandProblems returns what in a command line changes the host
// firewall: ufw, firewall-cmd other than --state, or an iptables policy.
func firewallCommandProblems(commandText string) []string {
	var problems []string
	if ufwCommandPattern.MatchString(commandText) {
		problems = append(problems, "runs ufw")
	}
	for _, firewallCmdMatch := range firewallCmdPattern.FindAllStringSubmatch(commandText, -1) {
		if firewallCmdMatch[1] != firewallCmdReadOnlyArgument {
			problems = append(problems, "runs firewall-cmd "+firewallCmdMatch[1])
		}
	}
	if iptablesPolicyPattern.MatchString(commandText) {
		problems = append(problems, "sets an iptables chain policy")
	}
	return problems
}

// hostFirewallProblems returns one line per way a task changes the host
// firewall, naming the file and the task.
func hostFirewallProblems(task ansibleTask) []string {
	var reasons []string
	for _, moduleName := range sortedMapKeys(task.fields) {
		moduleValue := task.fields[moduleName]
		switch {
		case firewallModuleNames[moduleName]:
			reasons = append(reasons, "uses the "+moduleName+" module")
		case iptablesModuleNames[moduleName]:
			if moduleArguments, isMap := moduleValue.(map[string]any); isMap && moduleArguments["policy"] != nil {
				reasons = append(reasons, "sets an iptables chain policy with the "+moduleName+" module")
			}
		case shellModuleNames[moduleName]:
			reasons = append(reasons, firewallCommandProblems(commandLineText(moduleValue))...)
		}
	}
	problems := make([]string, 0, len(reasons))
	for _, reason := range reasons {
		problems = append(problems, fmt.Sprintf("%s: task %q %s", task.relativePath, task.displayName(), reason))
	}
	return problems
}

// readAnsibleTasks parses every *.yml file under deploy/ansible/ and returns
// their tasks in path order; it fails the test on a parse error.
func readAnsibleTasks(testContext *testing.T) []ansibleTask {
	testContext.Helper()
	var relativePaths []string
	walkError := filepath.WalkDir(filepath.Join(projectRoot, ansibleDirectory),
		func(absolutePath string, entry fs.DirEntry, entryError error) error {
			if entryError != nil {
				return entryError
			}
			if !entry.IsDir() && strings.HasSuffix(absolutePath, ".yml") {
				relativePath, relativeError := filepath.Rel(projectRoot, absolutePath)
				relativePaths = append(relativePaths, relativePath)
				return relativeError
			}
			return nil
		})
	if walkError != nil {
		testContext.Fatalf("walk %s: %v", ansibleDirectory, walkError)
	}
	sort.Strings(relativePaths)
	var tasks []ansibleTask
	for _, relativePath := range relativePaths {
		fileTasks, parseError := parseAnsibleTasks(relativePath, []byte(readProjectFile(testContext, relativePath)))
		if parseError != nil {
			testContext.Fatalf("parse: %v", parseError)
		}
		tasks = append(tasks, fileTasks...)
	}
	return tasks
}

// TestAnsibleRolesNeverChangeHostFirewall fails when a playbook or role task
// under deploy/ansible/ changes the host firewall (M291, design.md D3).
func TestAnsibleRolesNeverChangeHostFirewall(testContext *testing.T) {
	testContext.Parallel()
	tasks := readAnsibleTasks(testContext)
	if len(tasks) == 0 {
		testContext.Fatalf("no Ansible tasks found under %s", ansibleDirectory)
	}
	for _, task := range tasks {
		for _, problem := range hostFirewallProblems(task) {
			testContext.Error(problem)
		}
	}
}

// guardTestTaskFile is an in-memory task file with nested blocks, used to show
// the guard finds tasks at every level and allows CCattler's own clean-up.
const guardTestTaskFile = `
- name: Remove CCattler chains
  shell: |
    nft delete table ip cca 2>/dev/null
    iptables -t nat -F CCA_SERVICES
    iptables -t nat -D PREROUTING -j CCA_SERVICES
    iptables -F CNI-FORWARD
    iptables -X CNI-FORWARD
- name: Check firewalld
  command: firewall-cmd --state
- block:
    - name: Nested ufw module
      community.general.ufw:
        rule: allow
        port: "2379"
  rescue:
    - name: Nested policy command
      ansible.builtin.shell: iptables -P FORWARD ACCEPT
  always:
    - name: Open a firewalld port
      command:
        cmd: firewall-cmd --add-port=9770/tcp
- hosts: all
  pre_tasks:
    - name: Play ufw command
      shell: ufw allow 4789/udp
  tasks:
    - name: Play iptables policy
      iptables:
        chain: FORWARD
        policy: ACCEPT
`

// TestAnsibleFirewallGuardFindsNestedTasks runs the guard over an in-memory
// file: every nested firewall change is named, the allowed clean-up is not.
func TestAnsibleFirewallGuardFindsNestedTasks(testContext *testing.T) {
	testContext.Parallel()
	tasks, parseError := parseAnsibleTasks("guard.yml", []byte(guardTestTaskFile))
	if parseError != nil {
		testContext.Fatalf("parse: %v", parseError)
	}
	var problems []string
	for _, task := range tasks {
		problems = append(problems, hostFirewallProblems(task)...)
	}
	expectedProblems := []string{
		`guard.yml: task "Nested ufw module" uses the community.general.ufw module`,
		`guard.yml: task "Nested policy command" sets an iptables chain policy`,
		`guard.yml: task "Open a firewalld port" runs firewall-cmd --add-port=9770/tcp`,
		`guard.yml: task "Play ufw command" runs ufw`,
		`guard.yml: task "Play iptables policy" sets an iptables chain policy with the iptables module`,
	}
	sort.Strings(problems)
	sort.Strings(expectedProblems)
	if strings.Join(problems, "\n") != strings.Join(expectedProblems, "\n") {
		testContext.Fatalf("problems:\n%s\nexpected:\n%s", strings.Join(problems, "\n"), strings.Join(expectedProblems, "\n"))
	}
}

// TestAnsibleFirewallGuardCommandForms checks the command forms that hide a
// firewall command: paths, `sh -c` quoting and the argv form (M291 CR-M2).
func TestAnsibleFirewallGuardCommandForms(testContext *testing.T) {
	testContext.Parallel()
	commandFormCases := []struct {
		caseName        string // the command form
		taskYAML        string // one task in YAML
		expectedProblem string // the reported problem must contain this; empty means none
	}{
		{"absolute ufw path", "shell: /usr/sbin/ufw allow 2379/tcp", "runs ufw"},
		{"relative ufw path", "command: ./bin/ufw allow 2379/tcp", "runs ufw"},
		{"absolute firewall-cmd path", "command: /usr/bin/firewall-cmd --add-port=2379/tcp",
			"runs firewall-cmd --add-port=2379/tcp"},
		{"sh -c double-quoted ufw", `shell: sh -c "ufw allow 2379"`, "runs ufw"},
		{"bash -c single-quoted firewall-cmd", `shell: bash -c 'firewall-cmd --add-port=2379/tcp'`,
			"runs firewall-cmd --add-port=2379/tcp"},
		{"argv ufw", "command:\n  argv: [ufw, allow, '2379']", "runs ufw"},
		{"argv firewall-cmd", "command:\n  argv: [/usr/bin/firewall-cmd, --add-port=2379/tcp]",
			"runs firewall-cmd --add-port=2379/tcp"},
		{"quoted firewall-cmd --state", `shell: bash -c 'firewall-cmd --state'`, ""},
		{"argv firewall-cmd --state", "command:\n  argv: [firewall-cmd, --state]", ""},
		{"CCattler clean-up", "shell: nft delete table ip cca; iptables -t nat -X CCA_SERVICES; iptables -X CNI-FORWARD",
			""},
	}
	for _, commandFormCase := range commandFormCases {
		testContext.Run(commandFormCase.caseName, func(caseContext *testing.T) {
			caseContext.Parallel()
			taskFile := "- name: probe\n  " + strings.ReplaceAll(commandFormCase.taskYAML, "\n", "\n  ")
			tasks, parseError := parseAnsibleTasks("form.yml", []byte(taskFile))
			if parseError != nil || len(tasks) != 1 {
				caseContext.Fatalf("parse %q: %v (%d tasks)", taskFile, parseError, len(tasks))
			}
			problems := strings.Join(hostFirewallProblems(tasks[0]), "\n")
			if commandFormCase.expectedProblem == "" && problems != "" {
				caseContext.Fatalf("expected no problems, got %q", problems)
			}
			if !strings.Contains(problems, commandFormCase.expectedProblem) {
				caseContext.Fatalf("expected a problem containing %q, got %q", commandFormCase.expectedProblem, problems)
			}
		})
	}
}

// findSetupScriptTask returns the controlplane task that runs setup.sh and its index.
func findSetupScriptTask(tasks []ansibleTask) (setupTask ansibleTask, taskIndex int, found bool) {
	for candidateIndex, candidateTask := range tasks {
		for moduleName, moduleValue := range candidateTask.fields {
			if shellModuleNames[moduleName] && strings.Contains(commandLineText(moduleValue), setupScriptName) {
				return candidateTask, candidateIndex, true
			}
		}
	}
	return ansibleTask{}, 0, false
}

// printsRegisteredOutput reports whether a task is a debug task that prints
// the registered variable's stdout_lines and runs only when it has a `when:`
// naming that variable.
func printsRegisteredOutput(task ansibleTask, registeredName string) bool {
	whenText := fmt.Sprint(task.fields["when"])
	if !strings.Contains(whenText, registeredName) {
		return false
	}
	for moduleName, moduleValue := range task.fields {
		if debugModuleNames[moduleName] && strings.Contains(fmt.Sprint(moduleValue), registeredName+".stdout_lines") {
			return true
		}
	}
	return false
}

// TestControlplaneRoleShowsSetupScriptOutput fails when the controlplane role
// runs setup.sh without showing its output (M291, design.md D2).
func TestControlplaneRoleShowsSetupScriptOutput(testContext *testing.T) {
	testContext.Parallel()
	tasks, parseError := parseAnsibleTasks(controlplaneTasksPath, []byte(readProjectFile(testContext, controlplaneTasksPath)))
	if parseError != nil {
		testContext.Fatalf("parse: %v", parseError)
	}
	setupTask, setupTaskIndex, found := findSetupScriptTask(tasks)
	if !found {
		testContext.Fatalf("%s: no task runs %s", controlplaneTasksPath, setupScriptName)
	}
	registeredName, isString := setupTask.fields["register"].(string)
	if !isString || registeredName == "" {
		testContext.Fatalf("%s: task %q does not register its result", controlplaneTasksPath, setupTask.displayName())
	}
	for _, laterTask := range tasks[setupTaskIndex+1:] {
		if printsRegisteredOutput(laterTask, registeredName) {
			return
		}
	}
	testContext.Errorf("%s: no debug task prints %s.stdout_lines when %q ran",
		controlplaneTasksPath, registeredName, setupTask.displayName())
}
