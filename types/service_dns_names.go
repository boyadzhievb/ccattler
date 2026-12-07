// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package types

// ContainerHostnameIDLength is the number of instance ID characters appended
// to a service name to form a unique container hostname.
const ContainerHostnameIDLength = 10

// ContainerHostname returns an instance's unique container hostname (Celery
// registers workers by it): the service name with "-{ID prefix}", web →
// web-abc1234567. Shared by the runtime and the hostname-DNS controller.
func ContainerHostname(serviceName string, instanceID string) string {
	idSuffix := instanceID
	if len(idSuffix) > ContainerHostnameIDLength {
		idSuffix = idSuffix[:ContainerHostnameIDLength]
	}
	return serviceName + "-" + idSuffix
}
