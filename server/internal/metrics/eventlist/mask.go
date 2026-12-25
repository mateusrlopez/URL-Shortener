package eventlist

import (
	"fmt"
	"net/netip"
	"strings"
)

// hidden stands for what a masked IP does not say.
const hidden = "x"

// maskedIP writes the IP of a visit as the API shows it (AC-DSH-05), from the
// address of its network, which the query returns: "203.0.113.x" for IPv4, and
// the first 48 bits followed by "::x" for IPv6, as in "2001:db8:4f::x". A visit
// without an IP is "x" alone, as everything is hidden.
//
// The IPv6 form is that of RFC 5952 for the network, whose last 80 bits are
// zero: its longest run of zeros is therefore always at the end, where x goes.
//
// Its error never holds the value.
func maskedIP(network string) (string, error) {
	if network == "" {
		return hidden, nil
	}
	address, err := netip.ParseAddr(network)
	if err != nil {
		return "", fmt.Errorf("parse the network of a visit: error of type %T", err)
	}
	// An IPv4 written inside IPv6.
	address = address.Unmap()
	if address.Is4() {
		text := address.String()
		return text[:strings.LastIndexByte(text, '.')+1] + hidden, nil
	}
	// Cut here too, so that no more than 48 bits can ever be written.
	prefix, err := address.Prefix(48)
	if err != nil {
		return "", fmt.Errorf("mask the network of a visit: error of type %T", err)
	}
	return prefix.Addr().String() + hidden, nil
}
