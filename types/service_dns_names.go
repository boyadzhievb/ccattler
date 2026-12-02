// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

import (
	"slices"
	"strings"
)

// dnsLabelSeparator separates the labels of a DNS name.
const dnsLabelSeparator = "."

// ContainerHostnameIDLength is the number of instance ID characters appended
// to a service's most specific segment to form a unique container hostname.
const ContainerHostnameIDLength = 10

// ServiceDNSName returns the DNS form of a service name, its segments in
// reverse order (D9): payments/checkout → checkout.payments; web → web.
func ServiceDNSName(serviceName string) string {
	nameSegments := strings.Split(serviceName, serviceNameSeparator)
	slices.Reverse(nameSegments)
	return strings.Join(nameSegments, dnsLabelSeparator)
}

// ServiceNameFromDNSName is the inverse of ServiceDNSName: the labels of a
// query name below the cluster domain, reversed, joined by "/" (D9).
func ServiceNameFromDNSName(dnsName string) string {
	dnsLabels := strings.Split(dnsName, dnsLabelSeparator)
	slices.Reverse(dnsLabels)
	return strings.Join(dnsLabels, serviceNameSeparator)
}

// ContainerHostname returns an instance's unique container hostname (Celery
// registers workers by it): the service's DNS form with "-{ID prefix}" on its
// most specific label, payments/db → db-abc1234567.payments, web →
// web-abc1234567. Shared by the runtime and the hostname-DNS controller.
func ContainerHostname(serviceName string, instanceID string) string {
	idSuffix := instanceID
	if len(idSuffix) > ContainerHostnameIDLength {
		idSuffix = idSuffix[:ContainerHostnameIDLength]
	}
	nameSegments := strings.Split(serviceName, serviceNameSeparator)
	nameSegments[len(nameSegments)-1] += "-" + idSuffix
	return ServiceDNSName(strings.Join(nameSegments, serviceNameSeparator))
}
