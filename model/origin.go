package model

import (
	"errors"
	"net"
	"strconv"
	"strings"
)

// Origin is where a zone's origin is reached: scheme, host (an IPv6 address without brackets) and
// port (0: the scheme's own).
type Origin struct {
	Scheme string
	Host   string
	Port   int
}

// ParseOrigin reads a zone's origin settings the one way both the origin check in management and the
// compiled rule-set read them (ADR-0056): the protocol field, else a scheme typed into the address,
// else http; the port field, else a port typed into the address. A path typed after the address is
// dropped, as people paste URLs there.
func ParseOrigin(address, protocol string, port int) (Origin, error) {
	addr := strings.TrimSpace(address)
	scheme := strings.ToLower(strings.TrimSpace(protocol))
	if i := strings.Index(addr, "://"); i >= 0 {
		if scheme == "" {
			scheme = strings.ToLower(addr[:i])
		}
		addr = addr[i+3:]
	}
	if i := strings.IndexAny(addr, "/?#"); i >= 0 {
		addr = addr[:i]
	}
	if scheme == "" {
		scheme = OriginHTTP
	}
	if scheme != OriginHTTP && scheme != OriginHTTPS {
		return Origin{}, errors.New("the origin protocol must be http or https")
	}
	if addr == "" {
		return Origin{}, errors.New("enter the origin's address")
	}
	host, typedPort := addr, ""
	if h, p, err := net.SplitHostPort(addr); err == nil {
		host, typedPort = h, p
	}
	if port == 0 && typedPort != "" {
		var err error
		if port, err = strconv.Atoi(typedPort); err != nil {
			return Origin{}, errors.New("the origin port must be a number")
		}
	}
	if port < 0 || port > 65535 {
		return Origin{}, errors.New("the origin port must be between 1 and 65535")
	}
	host = strings.Trim(host, "[]")
	if host == "" {
		return Origin{}, errors.New("enter the origin's address")
	}
	return Origin{
		Scheme: scheme,
		Host:   host,
		Port:   port,
	}, nil
}

// URL is the origin as "scheme://host[:port]/".
func (o Origin) URL() string {
	host := o.Host
	if o.Port != 0 {
		host = net.JoinHostPort(host, strconv.Itoa(o.Port))
	} else if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	return o.Scheme + "://" + host + "/"
}
