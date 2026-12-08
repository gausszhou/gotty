package api

import (
	"errors"
	"net"
	"strings"
)

// Address keywords accepted by --address (docs/feat/0009 §3).
const (
	// AddressLocalhost always means IPv4 loopback; it does not depend on the
	// host's resolver or on ::1 being available.
	AddressLocalhost = "localhost"
	// AddressLAN means the host's primary non-loopback unicast address (the
	// one a LAN client would reach), resolved once at startup.
	AddressLAN = "lan"
	// AddressAll is a readable alias for the IPv4 wildcard.
	AddressAll = "all"
)

// resolveListenAddress expands the --address keywords. Everything else (IPs,
// hostnames, the empty string) is returned unchanged so net.Listen keeps its
// existing behavior.
func resolveListenAddress(value string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case AddressLocalhost:
		return "127.0.0.1", nil
	case AddressLAN:
		return lanAddress()
	case AddressAll:
		return "0.0.0.0", nil
	default:
		return value, nil
	}
}

// lanAddress picks the address a LAN client would reach: the source address
// of the default route when there is one, otherwise the first non-loopback
// global-unicast IPv4 address. The UDP "dial" only performs a route lookup;
// no packet is sent.
func lanAddress() (string, error) {
	if conn, err := net.Dial("udp4", "203.0.113.1:9"); err == nil {
		defer conn.Close()
		if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
			if ip := addr.IP; ip != nil && !ip.IsLoopback() && ip.IsGlobalUnicast() {
				return ip.String(), nil
			}
		}
	}

	ifaces, err := net.Interfaces()
	if err != nil {
		return "", err
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&net.FlagLoopback != 0 {
			continue
		}
		addrs, err := iface.Addrs()
		if err != nil {
			continue
		}
		for _, addr := range addrs {
			ipnet, ok := addr.(*net.IPNet)
			if !ok {
				continue
			}
			ip := ipnet.IP
			if ip.IsLoopback() || !ip.IsGlobalUnicast() {
				continue
			}
			if ip4 := ip.To4(); ip4 != nil {
				return ip4.String(), nil
			}
		}
	}
	return "", errors.New("no non-loopback IPv4 address found")
}
