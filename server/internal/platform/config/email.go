package config

import (
	"net"
	"net/mail"
	"net/url"
	"strconv"
	"strings"
)

// Mail is how to send email.
type Mail struct {
	// SMTPAddr is the host:port of the SMTP server.
	SMTPAddr string
	// From is the sender address of every message.
	From string
}

// parseAppURL returns the public address of the web application without a
// trailing slash and with its host in lowercase. Links in email start with it,
// and the API answers on its host name only.
func parseAppURL(value string) (string, bool) {
	u, err := url.Parse(value)
	if err != nil {
		return "", false
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.User != nil || u.Opaque != "" ||
		(u.Path != "" && u.Path != "/") || strings.ContainsAny(value, "?#") {
		return "", false
	}
	if !isHostName(u.Hostname()) {
		return "", false
	}
	if port := u.Port(); port != "" && !isPort(port) {
		return "", false
	}
	if strings.HasSuffix(u.Host, ":") {
		return "", false
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), true
}

// isHostName reports whether host is a name or an IPv4 address. It also keeps
// out of the route patterns whatever http.ServeMux would read as more than a
// host.
func isHostName(host string) bool {
	if host == "" {
		return false
	}
	for _, c := range host {
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		if !letter && (c < '0' || c > '9') && c != '.' && c != '-' {
			return false
		}
	}
	return true
}

func isPort(port string) bool {
	n, err := strconv.ParseUint(port, 10, 16)
	return err == nil && n > 0
}

func isHostPort(value string) bool {
	host, port, err := net.SplitHostPort(value)
	return err == nil && host != "" && !strings.ContainsAny(host, " \r\n") && isPort(port)
}

// isBareAddress reports whether value is an email address alone, without a
// display name, angle brackets or line breaks.
func isBareAddress(value string) bool {
	parsed, err := mail.ParseAddress(value)
	if err != nil || parsed.Address != value {
		return false
	}
	for _, c := range value {
		if c <= ' ' || c > '~' {
			return false
		}
	}
	return true
}
