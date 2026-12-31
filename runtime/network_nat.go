// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_nat.go finds and removes the masquerade entries the bridge plugin makes for one instance, when the
// plugin's delete leaves them (M360 D10). Never a flush of a table, a shared chain or a pattern.
package runtime

import (
	"context"
	"crypto/sha512"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"slices"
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

// readNATTable returns the nat table, as the variant of iptables lists it, as rule arguments; an answer that is
// none is an error.
func (containerdRuntime *ContainerdRuntime) readNATTable(ctx context.Context, tool firewallTool) ([][]string, error) {
	output, listError := containerdRuntime.host.runFirewall(ctx, tool, "-S")
	if listError != nil {
		return nil, fmt.Errorf("read the NAT rules: %w", listError)
	}
	return parseRuleListing(output)
}

// parseRuleListing returns the lines of "iptables -S" as rule arguments; an answer that is none is an error.
func parseRuleListing(output string) ([][]string, error) {
	var lines [][]string
	for _, line := range strings.Split(output, "\n") {
		arguments := splitRuleArguments(line)
		if len(arguments) == 0 {
			continue
		}
		if len(arguments) < 2 || (arguments[0] != "-P" && arguments[0] != "-N" && arguments[0] != "-A") {
			return nil, fmt.Errorf("read the NAT rules: unreadable line %q", line)
		}
		lines = append(lines, arguments)
	}
	return lines, nil
}

// readFirewalls reads the rules of both tools. A tool that is not installed has no rules; when neither is, or
// one cannot be read, what the machine holds is unknown.
func (containerdRuntime *ContainerdRuntime) readFirewalls(ctx context.Context) ([][]string, []nftRule, error) {
	lines, tableError := containerdRuntime.readNATTable(ctx, iptablesTool)
	if tableError != nil && !errors.Is(tableError, exec.ErrNotFound) {
		return nil, nil, tableError
	}
	rules, chainError := readNftRules(ctx, containerdRuntime.host.runFirewall)
	if chainError != nil && (!errors.Is(chainError, exec.ErrNotFound) || tableError != nil) {
		return nil, nil, errors.Join(tableError, chainError)
	}
	return lines, rules, nil
}

// natEntries are the instance's own firewall entries.
type natEntries struct {
	rules   [][]string // rules are its POSTROUTING rules, without "-A".
	chain   string     // chain is its chain, "" when there is none.
	handles []int      // handles are its nftables rules.
}

// count is how many rules there are.
func (own natEntries) count() int { return len(own.rules) + len(own.handles) }

// readOwnNATEntries returns the iptables rules whose comment names the network and ID and that jump to the chain
// computed from both, that chain, and the nftables rules with the plugin's whole comment.
func (containerdRuntime *ContainerdRuntime) readOwnNATEntries(ctx context.Context, instanceID string) (natEntries, error) {
	lines, nftRules, readError := containerdRuntime.readFirewalls(ctx)
	if readError != nil {
		return natEntries{}, readError
	}
	own := containerdRuntime.ownIptablesEntries(lines, instanceID)
	for _, rule := range nftRules {
		if rule.comment == nftComment(containerdRuntime.networkName, instanceID) {
			own.handles = append(own.handles, rule.handle)
		}
	}
	return own, nil
}

// ownIptablesEntries returns, of one listed nat table, the rules whose comment names the network and ID and
// that jump to the chain computed from both, and that chain.
func (containerdRuntime *ContainerdRuntime) ownIptablesEntries(lines [][]string, instanceID string) natEntries {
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
	return own
}

// removeIptablesEntries removes the instance's rules, then its chain, with the variant of iptables.
func (containerdRuntime *ContainerdRuntime) removeIptablesEntries(ctx context.Context, tool firewallTool,
	own natEntries) error {
	var commands [][]string
	for _, rule := range own.rules {
		commands = append(commands, append([]string{"-D"}, rule...))
	}
	if own.chain != "" {
		commands = append(commands, []string{"-F", own.chain}, []string{"-X", own.chain})
	}
	for _, command := range commands {
		if _, runError := containerdRuntime.host.runFirewall(ctx, tool, command...); runError != nil {
			return runError
		}
	}
	return nil
}

// removeSurvivingNATRules removes the instance's own rules, then its chain, as the plugin's teardown does.
func (containerdRuntime *ContainerdRuntime) removeSurvivingNATRules(ctx context.Context, instanceID string) error {
	own, readError := containerdRuntime.readOwnNATEntries(ctx, instanceID)
	if readError != nil {
		return readError
	}
	if removeError := containerdRuntime.removeIptablesEntries(ctx, iptablesTool, own); removeError != nil {
		return removeError
	}
	for _, handle := range own.handles {
		if runError := containerdRuntime.deleteNftRule(ctx, handle); runError != nil {
			return runError
		}
	}
	return nil
}

// natRuleHolders returns the IDs that masquerade rules of CCattler's network name, in either tool.
func (containerdRuntime *ContainerdRuntime) natRuleHolders(ctx context.Context) ([]string, error) {
	lines, nftRules, readError := containerdRuntime.readFirewalls(ctx)
	if readError != nil {
		return nil, readError
	}
	return masqueradeHolders(containerdRuntime.networkName, lines, nftRules), nil
}

// masqueradeHolders returns, sorted, the IDs that the plugin's masquerade rules of the network name.
func masqueradeHolders(networkName string, lines [][]string, nftRules []nftRule) []string {
	commentStart := fmt.Sprintf("name: %q id: ", networkName)
	holders := make(map[string]bool)
	for _, line := range lines {
		quotedID, ofNetwork := strings.CutPrefix(argumentAfter(line, "--comment"), commentStart)
		if instanceID, unquoteError := strconv.Unquote(quotedID); ofNetwork && unquoteError == nil && line[1] == natSourceChain &&
			argumentAfter(line, "-j") == natChainName(networkName, instanceID) {
			holders[instanceID] = true
		}
	}
	for _, rule := range nftRules {
		_, instanceID, named := strings.Cut(rule.comment, ", id: ")
		if named && rule.comment == nftComment(networkName, instanceID) {
			holders[instanceID] = true
		}
	}
	return slices.Sorted(maps.Keys(holders))
}
