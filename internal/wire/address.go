package wire

import (
	"errors"
	"net"
	"strconv"
	"strings"
)

// RelayAddress accepts only a DNS name or unicast IP and a TCP port.
func RelayAddress(host string, port int) (string, error) {
	host = strings.TrimSpace(host)
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		host = host[1 : len(host)-1]
	}
	bad := errors.New("enter an IP address or DNS name without a URL, and a port from 1 to 65535")
	if port < 1 || port > 65535 || host == "" || len(host) > 253 {
		return "", bad
	}
	if ip := net.ParseIP(host); ip != nil {
		if ip.IsUnspecified() || ip.IsMulticast() || ip.Equal(net.IPv4bcast) {
			return "", bad
		}
		host = ip.String()
	} else {
		if strings.Trim(host, "0123456789.") == "" {
			return "", bad
		}
		for _, part := range strings.Split(host, ".") {
			if len(part) < 1 || len(part) > 63 || part[0] == '-' || part[len(part)-1] == '-' {
				return "", bad
			}
			for _, r := range part {
				if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-') {
					return "", bad
				}
			}
		}
	}
	return net.JoinHostPort(host, strconv.Itoa(port)), nil
}
