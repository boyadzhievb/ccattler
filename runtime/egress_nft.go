// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

// egress_nft.go is the node's egress rule in nftables (M376 D1), for a node without iptables: the table
// "ip cca_egress" with one nat chain and one rule for each subnet.
package runtime

import (
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"math"
	"net/netip"
	"slices"
	"strings"

	"github.com/boyadzhievb/ccattler/logging"
)

const (
	// egressNftFamily and egressNftTable name the table of ours.
	egressNftFamily = "ip"
	egressNftTable  = "cca_egress"

	// egressNftChain is its one chain, hooked after routing at the priority of source translation.
	egressNftChain    = "postrouting"
	egressNftPriority = 100
)

// addressRange is a range of IPv4 addresses, both ends included.
type addressRange struct {
	first uint32 // first is the lowest address.
	last  uint32 // last is the highest address.
}

// prefixRange returns the addresses of the prefix.
func prefixRange(prefix netip.Prefix) addressRange {
	address := prefix.Addr().As4()
	first := binary.BigEndian.Uint32(address[:])
	return addressRange{first: first, last: first | uint32(math.MaxUint32)>>prefix.Bits()}
}

// mergeRanges sorts the ranges and joins those that touch, as nft does with the elements of a set.
func mergeRanges(ranges []addressRange) []addressRange {
	slices.SortFunc(ranges, func(left, right addressRange) int { return cmp.Compare(left.first, right.first) })
	var merged []addressRange
	for _, next := range ranges {
		if last := len(merged) - 1; last >= 0 && uint64(next.first) <= uint64(merged[last].last)+1 {
			merged[last].last = max(merged[last].last, next.last)
			continue
		}
		merged = append(merged, next)
	}
	return merged
}

// nftAddresses reads the right side of a match: an address, a prefix, a range or a set of these.
func nftAddresses(value json.RawMessage) ([]addressRange, error) {
	var text string
	if json.Unmarshal(value, &text) == nil {
		address, parseError := netip.ParseAddr(text)
		if parseError != nil || !address.Is4() {
			return nil, errors.New("not an IPv4 address: " + text)
		}
		return []addressRange{prefixRange(netip.PrefixFrom(address, address.BitLen()))}, nil
	}
	var shaped struct {
		Prefix *struct {
			Address string `json:"addr"` // Address is the first address.
			Length  int    `json:"len"`  // Length is the number of fixed bits.
		} `json:"prefix"` // Prefix is set for a subnet.
		Range []json.RawMessage `json:"range"` // Range is set for a first and a last address.
		Set   []json.RawMessage `json:"set"`   // Set is set for several of these.
	}
	if decodeError := json.Unmarshal(value, &shaped); decodeError != nil {
		return nil, decodeError
	}
	switch {
	case shaped.Prefix != nil:
		address, parseError := netip.ParseAddr(shaped.Prefix.Address)
		if parseError != nil || !address.Is4() {
			return nil, errors.New("not an IPv4 prefix: " + shaped.Prefix.Address)
		}
		return []addressRange{prefixRange(netip.PrefixFrom(address, shaped.Prefix.Length))}, nil
	case len(shaped.Range) == 2:
		first, firstError := nftAddresses(shaped.Range[0])
		last, lastError := nftAddresses(shaped.Range[1])
		if firstError != nil || lastError != nil {
			return nil, errors.Join(firstError, lastError)
		}
		return []addressRange{{first: first[0].first, last: last[0].last}}, nil
	}
	var ranges []addressRange
	for _, element := range shaped.Set {
		elementRanges, elementError := nftAddresses(element)
		if elementError != nil {
			return nil, elementError
		}
		ranges = append(ranges, elementRanges...)
	}
	return ranges, nil
}

// nftMatch is one "match" of a rule as nft prints it.
type nftMatch struct {
	Match *struct {
		Operator string `json:"op"` // Operator is "==" or "!=".
		Left     struct {
			Payload struct {
				Protocol string `json:"protocol"` // Protocol is "ip".
				Field    string `json:"field"`    // Field is "saddr" or "daddr".
			} `json:"payload"` // Payload is the matched header field.
		} `json:"left"` // Left is what is matched.
		Right json.RawMessage `json:"right"` // Right is what it is matched against.
	} `json:"match"` // Match is nil for another kind of statement.
}

// readMatch returns the addresses of the expression when it is "ip <field> <operator> ...".
func readMatch(expression json.RawMessage, operator string, field string) []addressRange {
	var statement nftMatch
	if json.Unmarshal(expression, &statement) != nil || statement.Match == nil || statement.Match.Operator != operator ||
		statement.Match.Left.Payload.Protocol != egressNftFamily || statement.Match.Left.Payload.Field != field {
		return nil
	}
	ranges, readError := nftAddresses(statement.Match.Right)
	if readError != nil {
		return nil
	}
	return mergeRanges(ranges)
}

// nftRuleSubnet returns the subnet whose traffic the rule masquerades when the rule is exactly one of ours.
func (keeper *EgressKeeper) nftRuleSubnet(expressions []json.RawMessage) (netip.Prefix, bool) {
	if len(expressions) != 3 || strings.ReplaceAll(string(expressions[2]), " ", "") != `{"masquerade":null}` {
		return netip.Prefix{}, false
	}
	excluded := []addressRange{prefixRange(netip.MustParsePrefix(egressMulticast))}
	for _, subnet := range keeper.subnets {
		excluded = append(excluded, prefixRange(subnet))
	}
	if !slices.Equal(readMatch(expressions[1], "!=", "daddr"), mergeRanges(excluded)) {
		return netip.Prefix{}, false
	}
	source := readMatch(expressions[0], "==", "saddr")
	for _, subnet := range keeper.subnets {
		if slices.Equal(source, []addressRange{prefixRange(subnet)}) {
			return subnet, true
		}
	}
	return netip.Prefix{}, false
}

// nftListingIsRight reports whether the listing of our table is exactly the wanted one: not dormant, the one
// chain with its hook, and one rule for each subnet.
func (keeper *EgressKeeper) nftListingIsRight(listing nftListing) bool {
	chains := 0
	ruled := make(map[netip.Prefix]bool)
	rules := 0
	for _, entry := range listing.Entries {
		switch {
		case entry.Table != nil && len(entry.Table.Flags) > 0:
			return false
		case entry.Chain != nil:
			chain := entry.Chain
			if chain.Name != egressNftChain || chain.Type != "nat" || chain.Hook != egressNftChain ||
				chain.Prio != egressNftPriority || chain.Policy != "accept" {
				return false
			}
			chains++
		case entry.Rule != nil:
			subnet, ours := keeper.nftRuleSubnet(entry.Rule.Expr)
			if !ours || entry.Rule.Chain != egressNftChain {
				return false
			}
			ruled[subnet] = true
			rules++
		}
	}
	return chains == 1 && rules == len(keeper.subnets) && len(ruled) == len(keeper.subnets)
}

// nftRuleIsRight reads our table; a missing one is not right, one that cannot be read is an error.
func (keeper *EgressKeeper) nftRuleIsRight(ctx context.Context) (bool, error) {
	listed, listError := nftTableListed(ctx, runFirewallTool, egressNftFamily, egressNftTable)
	if listError != nil || !listed {
		return false, listError
	}
	listing, listError := listNft(ctx, runFirewallTool, "table", egressNftFamily, egressNftTable)
	if listError != nil {
		return false, listError
	}
	return keeper.nftListingIsRight(listing), nil
}

// nftTransaction creates the table anew, whatever was there, in one transaction.
func (keeper *EgressKeeper) nftTransaction() string {
	table := egressNftFamily + " " + egressNftTable
	var excluded []string
	for _, subnet := range keeper.subnets {
		excluded = append(excluded, subnet.String())
	}
	excluded = append(excluded, egressMulticast)
	var rules strings.Builder
	for _, subnet := range keeper.subnets {
		rules.WriteString("\t\tip saddr " + subnet.String() + " ip daddr != { " + strings.Join(excluded, ", ") +
			" } masquerade\n")
	}
	return "add table " + table + "\ndelete table " + table + "\ntable " + table + " {\n\tchain " + egressNftChain +
		" {\n\t\ttype nat hook postrouting priority srcnat; policy accept;\n" + rules.String() + "\t}\n}\n"
}

// writeNftRule replaces our table in one transaction.
func (keeper *EgressKeeper) writeNftRule(ctx context.Context) error {
	_, writeError := runFirewallProgram(ctx, keeper.nftTransaction(), nftablesTool, "-f", "-")
	return writeError
}

// removeNftRule deletes our table when it is there.
func removeNftRule(ctx context.Context) error {
	listed, listError := nftTableListed(ctx, runFirewallTool, egressNftFamily, egressNftTable)
	if listError != nil || !listed {
		return listError
	}
	_, removeError := runFirewallTool(ctx, nftablesTool, "delete", "table", egressNftFamily, egressNftTable)
	return removeError
}

// logEgressCleanup notes a failed removal from a place that is not used.
func logEgressCleanup(removeError error) {
	logging.Default().Debug("an egress rule in an unused firewall interface is still there", "error", removeError.Error())
}
