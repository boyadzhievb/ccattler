// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_nat.go finds and removes the masquerade entries the bridge plugin makes for one instance, when the
// plugin's delete leaves them (M360 D10). Never a flush of a table, a shared chain or a pattern.
package runtime

import (
	"context"
	"crypto/sha512"
	"fmt"
	"strconv"
	"strings"
)

const (
	// natChainPrefix starts the name of every chain of the CNI plugins.
	natChainPrefix = "CNI-"

	// natChainNameLength is the length of such a name.
	natChainNameLength = 28

	// natSourceChain holds the rule that jumps to an instance's chain.
	natSourceChain = "POSTROUTING"
)

// natChainName is the chain the plugin makes for the network and ID (its utils.FormatChainName).
func natChainName(network string, instanceID string) string {
	return fmt.Sprintf("%s%x", natChainPrefix, sha512.Sum512([]byte(network+instanceID)))[:natChainNameLength]
}

// natComment is the comment the plugin puts on the rule (its utils.FormatComment).
func natComment(network string, instanceID string) string {
	return fmt.Sprintf("name: %q id: %q", network, instanceID)
}

// splitRuleArguments splits one line of "iptables -S" into its arguments, undoing the quoting.
func splitRuleArguments(line string) []string {
	var arguments []string
	var current strings.Builder
	quoted, escaped, started := false, false, false
	for _, character := range line {
		switch {
		case escaped:
			current.WriteRune(character)
			escaped = false
		case character == '\\':
			escaped, started = true, true
		case character == '"':
			quoted, started = !quoted, true
		case character == ' ' && !quoted:
			if started {
				arguments = append(arguments, current.String())
			}
			current.Reset()
			started = false
		default:
			current.WriteRune(character)
			started = true
		}
	}
	if started {
		arguments = append(arguments, current.String())
	}
	return arguments
}

// argumentAfter returns the argument that follows the option, "" without it.
func argumentAfter(arguments []string, option string) string {
	for index := 0; index+1 < len(arguments); index++ {
		if arguments[index] == option {
			return arguments[index+1]
		}
	}
	return ""
}

// readNATTable returns the nat table as rule arguments.
func (containerdRuntime *ContainerdRuntime) readNATTable(ctx context.Context) ([][]string, error) {
	output, listError := containerdRuntime.host.runNAT(ctx, "-S")
	if listError != nil {
		return nil, fmt.Errorf("read the NAT rules: %w", listError)
	}
	var lines [][]string
	for _, line := range strings.Split(output, "\n") {
		if arguments := splitRuleArguments(line); len(arguments) > 1 {
			lines = append(lines, arguments)
		}
	}
	return lines, nil
}

// natEntries are the instance's own entries of the nat table.
type natEntries struct {
	rules [][]string // rules are its POSTROUTING rules, without "-A".
	chain string     // chain is its chain, "" when there is none.
}

// readOwnNATEntries returns the rules whose comment names the network and ID and that jump to the chain
// computed from both, and that chain.
func (containerdRuntime *ContainerdRuntime) readOwnNATEntries(ctx context.Context, instanceID string) (natEntries, error) {
	lines, readError := containerdRuntime.readNATTable(ctx)
	if readError != nil {
		return natEntries{}, readError
	}
	chain := natChainName(containerdRuntime.networkName, instanceID)
	comment := natComment(containerdRuntime.networkName, instanceID)
	var own natEntries
	for _, line := range lines {
		switch {
		case line[0] == "-N" && line[1] == chain:
			own.chain = chain
		case line[0] == "-A" && line[1] == natSourceChain && argumentAfter(line, "--comment") == comment &&
			argumentAfter(line, "-j") == chain:
			own.rules = append(own.rules, line[1:])
		}
	}
	return own, nil
}

// removeSurvivingNATRules removes the instance's own rules, then its chain, as the plugin's teardown does.
func (containerdRuntime *ContainerdRuntime) removeSurvivingNATRules(ctx context.Context, instanceID string) error {
	own, readError := containerdRuntime.readOwnNATEntries(ctx, instanceID)
	if readError != nil {
		return readError
	}
	var commands [][]string
	for _, rule := range own.rules {
		commands = append(commands, append([]string{"-D"}, rule...))
	}
	if own.chain != "" {
		commands = append(commands, []string{"-F", own.chain}, []string{"-X", own.chain})
	}
	for _, command := range commands {
		if _, runError := containerdRuntime.host.runNAT(ctx, command...); runError != nil {
			return runError
		}
	}
	return nil
}

// natRuleHolders returns the IDs that POSTROUTING rules of CCattler's network name, in table order.
func (containerdRuntime *ContainerdRuntime) natRuleHolders(ctx context.Context) ([]string, error) {
	lines, readError := containerdRuntime.readNATTable(ctx)
	if readError != nil {
		return nil, readError
	}
	commentStart := fmt.Sprintf("name: %q id: ", containerdRuntime.networkName)
	var holders []string
	for _, line := range lines {
		quotedID, ofNetwork := strings.CutPrefix(argumentAfter(line, "--comment"), commentStart)
		if instanceID, unquoteError := strconv.Unquote(quotedID); ofNetwork && unquoteError == nil && line[1] == natSourceChain {
			holders = append(holders, instanceID)
		}
	}
	return holders, nil
}
