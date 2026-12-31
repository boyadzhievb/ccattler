// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// network_nft.go reads and removes the masquerade rules the bridge plugin makes in nftables, which it does on a
// machine without iptables (M360 D10). Exactly the rules with the instance's whole comment, by handle.
package runtime

import (
	"context"
	"crypto/sha512"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

const (
	// nftFamily and nftTable name the plugins' masquerade table.
	nftFamily = "inet"
	nftTable  = "cni_plugins_masquerade"

	// nftChain holds one rule per address.
	nftChain = "masq_checks"

	// nftCommentLength is where the plugin's nftables library cuts a comment (knftables.CommentLengthMax).
	nftCommentLength = 128

	// nftHashLength is the length of each hash in the comment.
	nftHashLength = 16
)

// nftRule is one rule of the plugins' chain.
type nftRule struct {
	handle  int    // handle deletes it.
	comment string // comment names its owner.
}

// firewallRunner runs a firewall tool and returns its output.
type firewallRunner func(ctx context.Context, tool firewallTool, args ...string) (string, error)

// nftListing is what "nft -j list" prints.
type nftListing struct {
	Entries []struct {
		Table *struct {
			Family string          `json:"family"` // Family is the table's address family.
			Name   string          `json:"name"`   // Name is the table's name.
			Flags  json.RawMessage `json:"flags"`  // Flags are set for a dormant table.
		} `json:"table"` // Table is set for a table.
		Chain *struct {
			Name   string `json:"name"`   // Name is the chain's name.
			Type   string `json:"type"`   // Type is the chain's type.
			Hook   string `json:"hook"`   // Hook is where the chain is called.
			Prio   int    `json:"prio"`   // Prio is its priority there.
			Policy string `json:"policy"` // Policy is what a packet without a verdict gets.
		} `json:"chain"` // Chain is set for a chain.
		Rule *struct {
			Chain   string            `json:"chain"`   // Chain holds the rule.
			Handle  int               `json:"handle"`  // Handle is the rule's number.
			Comment string            `json:"comment"` // Comment is the rule's comment.
			Expr    []json.RawMessage `json:"expr"`    // Expr are the rule's matches and verdict.
		} `json:"rule"` // Rule is set for a rule.
	} `json:"nftables"` // Entries are the listed objects.
}

// nftHash is the plugin's utils.MustFormatHashWithPrefix without a prefix.
func nftHash(text string) string {
	return fmt.Sprintf("%x", sha512.Sum512([]byte(text)))[:nftHashLength]
}

// nftComment is the comment the plugin puts on the rule of the network's instance.
func nftComment(network string, instanceID string) string {
	comment := fmt.Sprintf("%s-%s, net: %s, if: %s, id: %s", nftHash(network),
		nftHash(cniInterfaceName+":"+instanceID), network, cniInterfaceName, instanceID)
	comment = strings.ReplaceAll(comment, `"`, "")
	return comment[:min(len(comment), nftCommentLength)]
}

// listNft runs "nft -j list" for the arguments and decodes the answer; an answer without a listing is an error.
func listNft(ctx context.Context, run firewallRunner, what ...string) (nftListing, error) {
	var listing nftListing
	output, listError := run(ctx, nftablesTool, append([]string{"-j", "list"}, what...)...)
	if listError != nil {
		return listing, listError
	}
	if decodeError := json.Unmarshal([]byte(output), &listing); decodeError != nil || listing.Entries == nil {
		return listing, errors.Join(errors.New("the answer of nft cannot be read"), decodeError)
	}
	return listing, nil
}

// nftTableListed reports whether "nft list tables" names the table.
func nftTableListed(ctx context.Context, run firewallRunner, family string, table string) (bool, error) {
	tables, listError := listNft(ctx, run, "tables")
	if listError != nil {
		return false, listError
	}
	for _, entry := range tables.Entries {
		if entry.Table != nil && entry.Table.Family == family && entry.Table.Name == table {
			return true, nil
		}
	}
	return false, nil
}

// readNftRules returns the rules of the plugins' chain; none when the listed tables do not include theirs.
func readNftRules(ctx context.Context, run firewallRunner) ([]nftRule, error) {
	found, listError := nftTableListed(ctx, run, nftFamily, nftTable)
	if listError != nil {
		return nil, fmt.Errorf("read the nftables rules: %w", listError)
	}
	if !found {
		return nil, nil
	}
	listing, listError := listNft(ctx, run, "table", nftFamily, nftTable)
	if listError != nil {
		return nil, fmt.Errorf("read the nftables rules: %w", listError)
	}
	var rules []nftRule
	for _, entry := range listing.Entries {
		if entry.Rule != nil && entry.Rule.Chain == nftChain {
			rules = append(rules, nftRule{handle: entry.Rule.Handle, comment: entry.Rule.Comment})
		}
	}
	return rules, nil
}

// deleteNftRule removes one rule of the plugins' chain.
func (containerdRuntime *ContainerdRuntime) deleteNftRule(ctx context.Context, handle int) error {
	_, runError := containerdRuntime.host.runFirewall(ctx, nftablesTool,
		"delete", "rule", nftFamily, nftTable, nftChain, "handle", strconv.Itoa(handle))
	return runError
}
