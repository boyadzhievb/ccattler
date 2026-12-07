// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"context"
	"encoding/binary"
	"net"
	"testing"

	"github.com/boyadzhievb/ccattler/types"
)

// dnsResponseCodeNXDomain is the RCODE of an NXDOMAIN answer (RFC 1035 4.1.1).
const dnsResponseCodeNXDomain = 3

// queryDNSAnswer sends an A query for domainName and returns the response
// code and, when the response has an answer, its IPv4 address.
func queryDNSAnswer(t *testing.T, serverAddress string, transactionID uint16, domainName string) (uint16, string) {
	t.Helper()
	responsePacket, queryError := sendDNSQueryAndReadResponse(serverAddress, buildDNSARecordQuery(transactionID, domainName))
	if queryError != nil {
		t.Fatalf("query %s: %v", domainName, queryError)
	}
	responseCode := binary.BigEndian.Uint16(responsePacket[2:4]) & 0x000F
	if binary.BigEndian.Uint16(responsePacket[6:8]) == 0 {
		return responseCode, ""
	}
	return responseCode, net.IP(responsePacket[len(responsePacket)-4:]).String()
}

// TestDNSServerResolvesNestedServiceName: spec service-discovery, "A nested
// service resolves by DNS" and "A name that is not a service" (M230 D9). The
// DNS name of payments/checkout is its segments reversed under the domain.
func TestDNSServerResolvesNestedServiceName(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverAddress := startTestDNSServer(t, ctx, map[string]string{
		types.KeyNetworkVIPService("payments"):          "10.200.0.1",
		types.KeyNetworkVIPService("payments/checkout"): "10.200.0.2",
	})

	expectedAnswers := map[string]string{
		"checkout.payments.cca.local": "10.200.0.2",
		"payments.cca.local":          "10.200.0.1",
	}
	for domainName, expectedVIP := range expectedAnswers {
		if _, answeredIP := queryDNSAnswer(t, serverAddress, 0xA230, domainName); answeredIP != expectedVIP {
			t.Errorf("%s answered %q, want VIP %s", domainName, answeredIP, expectedVIP)
		}
	}
	responseCode, answeredIP := queryDNSAnswer(t, serverAddress, 0xB230, "x.checkout.payments.cca.local")
	if responseCode != dnsResponseCodeNXDomain || answeredIP != "" {
		t.Errorf("x.checkout.payments.cca.local: RCODE %d answer %q, want NXDOMAIN without an answer", responseCode, answeredIP)
	}
}

// TestDNSServerResolvesFlatServiceNamesOnly: spec service-discovery, "A flat
// service resolves" and "A multi-label name is not a service name" (M230
// D14). checkout.cca.local answers checkout's VIP; checkout.payments.cca.local
// is not mapped to the stored payments/checkout and, with no hostname record
// under that name, answers NXDOMAIN.
func TestDNSServerResolvesFlatServiceNamesOnly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverAddress := startTestDNSServer(t, ctx, map[string]string{
		types.KeyNetworkVIPService("checkout"):          "10.200.0.1",
		types.KeyNetworkVIPService("payments/checkout"): "10.200.0.2",
	})
	if _, answeredIP := queryDNSAnswer(t, serverAddress, 0xD230, "checkout.cca.local"); answeredIP != "10.200.0.1" {
		t.Errorf("checkout.cca.local answered %q, want VIP 10.200.0.1", answeredIP)
	}
	responseCode, answeredIP := queryDNSAnswer(t, serverAddress, 0xE230, "checkout.payments.cca.local")
	if responseCode != dnsResponseCodeNXDomain || answeredIP != "" {
		t.Errorf("checkout.payments.cca.local: RCODE %d answer %q, want NXDOMAIN without an answer", responseCode, answeredIP)
	}
}

// TestDNSServerResolvesNestedContainerHostname: a nested service's container
// hostname record (db-abc1234567.payments for payments/db) is answered by the
// DNS server after the VIP lookup misses (M230 4b, user decision 2026-12-02).
func TestDNSServerResolvesNestedContainerHostname(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverAddress := startTestDNSServer(t, ctx, map[string]string{
		types.KeyNetworkVIPService("payments"):                "10.200.0.1",
		types.KeyNetworkDNSHostname("db-abc1234567.payments"): "10.100.1.7",
	})
	if _, answeredIP := queryDNSAnswer(t, serverAddress, 0xC230, "db-abc1234567.payments.cca.local"); answeredIP != "10.100.1.7" {
		t.Errorf("db-abc1234567.payments.cca.local answered %q, want 10.100.1.7", answeredIP)
	}
}
