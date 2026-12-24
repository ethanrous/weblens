package netwrk

import (
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// clientAddressHeaders are the headers proxies use to list the addresses a request passed through.
var clientAddressHeaders = []string{"X-Forwarded-For", "X-Real-IP", "True-Client-IP", "CF-Connecting-IP"}

// IsFromPrivateNetwork reports whether the socket peer and every client address reported by proxies are private.
// Addresses that cannot be parsed are not private.
func IsFromPrivateNetwork(r *http.Request) bool {
	return isPrivateAddress(r.RemoteAddr) && !slices.ContainsFunc(forwardedAddresses(r.Header), func(address string) bool {
		return !isPrivateAddress(address)
	})
}

func forwardedAddresses(header http.Header) []string {
	var addresses []string

	for _, name := range clientAddressHeaders {
		for _, value := range header.Values(name) {
			addresses = append(addresses, strings.Split(value, ",")...)
		}
	}

	// Quotes are ignored when splitting, so an unclosed quote cannot hide the entries after it.
	for _, value := range header.Values("Forwarded") {
		for pair := range strings.FieldsFuncSeq(value, func(c rune) bool { return c == ',' || c == ';' }) {
			key, address, _ := strings.Cut(pair, "=")
			if strings.EqualFold(strings.TrimSpace(key), "for") {
				addresses = append(addresses, strings.Trim(address, `" `))
			}
		}
	}

	return addresses
}

// isPrivateAddress accepts an IP address with or without a port or IPv6 brackets.
func isPrivateAddress(address string) bool {
	address = strings.TrimSpace(address)

	addrPort, err := netip.ParseAddrPort(address)
	ip := addrPort.Addr()

	if err != nil {
		ip, err = netip.ParseAddr(strings.Trim(address, "[]"))
		if err != nil {
			return false
		}
	}

	ip = ip.Unmap()

	return ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast()
}
