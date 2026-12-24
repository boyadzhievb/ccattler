// Copyright (C) 2026 CCattler Contributors
// SPDX-License-Identifier: GPL-3.0-only

package network

import (
	"errors"
	"net"
	"strconv"
	"syscall"
)

// sendDNSReply sends one reply without ever waiting (design.md D6). A reply the
// socket cannot take at once, e.g. because its send buffer is full, is dropped;
// the resolver asks again.
func sendDNSReply(connection *net.UDPConn, remoteAddress *net.UDPAddr, packet []byte) {
	rawConnection, rawError := connection.SyscallConn()
	localAddress, isUDP := connection.LocalAddr().(*net.UDPAddr)
	if rawError != nil || !isUDP {
		return
	}
	// A wildcard "udp" listener is an IPv6 socket that also serves IPv4.
	destination := dnsSocketAddress(remoteAddress, localAddress.IP.To4() != nil)
	// The callback reports done on every result, so Write never waits.
	_ = rawConnection.Write(func(fileDescriptor uintptr) bool {
		for {
			sendError := syscall.Sendto(int(fileDescriptor), packet, syscall.MSG_DONTWAIT, destination) //nolint:gosec // a descriptor fits
			if !errors.Is(sendError, syscall.EINTR) {
				return true
			}
		}
	})
}

// dnsSocketAddress builds the destination in the family of the sending socket;
// an IPv6 socket takes an IPv4 client in its IPv4-mapped form.
func dnsSocketAddress(remoteAddress *net.UDPAddr, ipv4Socket bool) syscall.Sockaddr {
	addressPort := remoteAddress.AddrPort()
	if ipv4Socket {
		return &syscall.SockaddrInet4{Port: remoteAddress.Port, Addr: addressPort.Addr().Unmap().As4()}
	}
	return &syscall.SockaddrInet6{
		Port:   remoteAddress.Port,
		Addr:   addressPort.Addr().As16(),
		ZoneId: dnsZoneIndex(remoteAddress.Zone),
	}
}

// dnsZoneIndex returns the interface index of a link-local address's zone,
// which is an interface name or a number; 0 when there is none.
func dnsZoneIndex(zone string) uint32 {
	if zone == "" {
		return 0
	}
	if link, linkError := net.InterfaceByName(zone); linkError == nil {
		return uint32(link.Index) //nolint:gosec // interface indexes are small
	}
	index, parseError := strconv.ParseUint(zone, 10, 32)
	if parseError != nil {
		return 0
	}
	return uint32(index)
}
