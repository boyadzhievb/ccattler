// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import "testing"

// TestServiceDNSNamesRoundTrip checks the D9 DNS form of flat and nested
// names, its inverse, and the container hostname built on it.
func TestServiceDNSNamesRoundTrip(t *testing.T) {
	dnsNameByService := map[string]string{
		"web": "web", "payments/checkout": "checkout.payments", "payments/checkout/api": "api.checkout.payments",
	}
	for serviceName, wantDNSName := range dnsNameByService {
		if gotDNSName := ServiceDNSName(serviceName); gotDNSName != wantDNSName {
			t.Errorf("ServiceDNSName(%s) = %s, want %s", serviceName, gotDNSName, wantDNSName)
		}
		if gotServiceName := ServiceNameFromDNSName(wantDNSName); gotServiceName != serviceName {
			t.Errorf("ServiceNameFromDNSName(%s) = %s, want %s", wantDNSName, gotServiceName, serviceName)
		}
	}
	hostnameByService := map[string]string{"web": "web-abc1234567", "payments/db": "db-abc1234567.payments"}
	for serviceName, wantHostname := range hostnameByService {
		if gotHostname := ContainerHostname(serviceName, "abc1234567xyz"); gotHostname != wantHostname {
			t.Errorf("ContainerHostname(%s) = %s, want %s", serviceName, gotHostname, wantHostname)
		}
	}
}
