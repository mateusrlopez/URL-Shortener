package links

import (
	"errors"
	"net/netip"
	"strconv"
	"strings"

	"golang.org/x/net/idna"
)

// errHost means that a host cannot be put in the form it is compared in.
var errHost = errors.New("host cannot be compared")

// browserProfile converts a domain as the URL standard tells a browser to
// (ADR 0013): UTS #46 without transitional mapping, which keeps ß apart from
// ss, and without the rules that only registration asks for.
var browserProfile = idna.New(
	idna.MapForLookup(),
	idna.Transitional(false),
	idna.BidiRule(),
	idna.CheckHyphens(false),
	idna.StrictDomainName(false),
)

// forbidden are the ASCII characters that no browser accepts in a domain, on
// top of the space and the control characters.
const forbidden = "#%/:<>?@[\\]^|"

// comparableHost returns the form in which a domain name or an IPv4 address is
// compared: ASCII, in lowercase, without a final dot, and an IPv4 address as
// four decimal numbers, however it was written. The result is only compared,
// never stored.
//
// A host that fails here is one that a browser does not open, or that cannot be
// told apart from a listed one. Both are refused: a host that cannot be
// compared must not pass unchecked.
func comparableHost(host string) (string, error) {
	ascii, err := browserProfile.ToASCII(host)
	if err != nil {
		return "", errHost
	}
	// The conversion turns some characters outside ASCII, such as a wide
	// solidus, into characters that end or change a host.
	for _, c := range []byte(ascii) {
		if c <= ' ' || c >= 0x7f || strings.IndexByte(forbidden, c) >= 0 {
			return "", errHost
		}
	}
	ascii = strings.TrimRight(strings.ToLower(ascii), ".")
	if ascii == "" {
		return "", errHost
	}
	last := ascii[strings.LastIndexByte(ascii, '.')+1:]
	// A browser reads a host that ends in a number as an IPv4 address.
	if isDecimal(last) {
		return ipv4(ascii)
	}
	if _, ok := ipv4Number(last); ok {
		return ipv4(ascii)
	}
	return ascii, nil
}

// comparableIPv6 returns the form in which the IPv6 address between brackets is
// compared, brackets included. Browsers take no zone.
func comparableIPv6(address string) (string, error) {
	ip, err := netip.ParseAddr(address)
	if err != nil || !ip.Is6() || ip.Zone() != "" {
		return "", errHost
	}
	return "[" + ip.String() + "]", nil
}

// ipv4 reads an address as the URL standard does: up to four numbers, each
// decimal, octal (leading 0) or hexadecimal (leading 0x), the last one filling
// all the bytes left.
func ipv4(host string) (string, error) {
	parts := strings.Split(host, ".")
	if len(parts) > 4 {
		return "", errHost
	}
	var address uint64
	for i, part := range parts {
		n, ok := ipv4Number(part)
		if !ok {
			return "", errHost
		}
		if i < len(parts)-1 {
			if n > 255 {
				return "", errHost
			}
			address |= n << (8 * (3 - i))
			continue
		}
		if n >= 1<<(8*(4-i)) {
			return "", errHost
		}
		address |= n
	}
	return netip.AddrFrom4([4]byte{
		byte(address >> 24), byte(address >> 16), byte(address >> 8), byte(address),
	}).String(), nil
}

func ipv4Number(part string) (uint64, bool) {
	base := 10
	switch {
	case part == "":
		return 0, false
	case strings.HasPrefix(part, "0x"):
		part, base = part[2:], 16
		if part == "" {
			return 0, true
		}
	case len(part) > 1 && part[0] == '0':
		part, base = part[1:], 8
	}
	n, err := strconv.ParseUint(part, base, 64)
	return n, err == nil
}

func isDecimal(label string) bool {
	for _, c := range []byte(label) {
		if c < '0' || c > '9' {
			return false
		}
	}
	return label != ""
}

// domains is a set of hosts in their compared form.
type domains map[string]bool

// covers reports whether host, in its compared form, is one of the set or a
// subdomain of one. An address has no subdomains, and none of the set is the
// suffix of one after a dot.
func (d domains) covers(host string) bool {
	for {
		if d[host] {
			return true
		}
		_, parent, ok := strings.Cut(host, ".")
		if !ok {
			return false
		}
		host = parent
	}
}
