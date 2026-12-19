//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package netinfo

import (
	"fmt"
	"net"
	"strconv"
	"strings"
)

func parseNetstatConnections(output string) ([]ConnInfo, error) {
	var result []ConnInfo
	states := strings.NewReplacer("FIN_WAIT_", "FIN_WAIT", "SYN_RECEIVED", "SYN_RECV", "CLOSED", "CLOSE")
	for line := range strings.Lines(output) {
		f := strings.Fields(line)
		if len(f) < 5 {
			continue
		}
		proto := f[0]
		switch proto {
		case "tcp", "tcp4", "tcp6", "tcp46", "tcp64", "udp", "udp4", "udp6", "udp46", "udp64":
		default:
			continue
		}
		v6 := strings.HasSuffix(proto, "6")
		ip, port, ok := netstatEndpoint(f[3], v6)
		if !ok {
			return nil, fmt.Errorf("netinfo: malformed local %s endpoint %q", proto, f[3])
		}
		remote, rport, ok := netstatEndpoint(f[4], v6)
		if !ok {
			return nil, fmt.Errorf("netinfo: malformed remote %s endpoint %q", proto, f[4])
		}
		c := ConnInfo{Proto: proto[:3], LocalIP: ip, LocalPort: port, RemoteIP: remote, RemotePort: rport}
		if c.Proto == "tcp" && len(f) > 5 {
			c.State = states.Replace(f[5])
		}
		result = append(result, c)
	}
	return result, nil
}

func netstatEndpoint(s string, v6 bool) (net.IP, uint16, bool) {
	i := strings.LastIndexByte(s, '.')
	if i < 0 {
		return nil, 0, false
	}
	host, port := s[:i], s[i+1:]
	host, _, _ = strings.Cut(host, "%")
	var ip net.IP
	if host == "*" {
		ip = net.IPv4zero
		if v6 {
			ip = net.IPv6zero
		}
	} else {
		ip = net.ParseIP(host)
	}
	if port == "*" {
		port = "0"
	}
	number, err := strconv.ParseUint(port, 10, 16)
	return ip, uint16(number), ip != nil && err == nil
}

func parseNetstatCounters(output string) map[string]uint64 {
	// Match complete leading phrases, including the singular form used for
	// a count of one. Ignore subcounters instead of adding them twice.
	sections := map[string]map[string]string{
		"ip": {
			"total packets received":      "InReceives",
			"packets delivered":           "InDelivers",
			"packets for this host":       "InDelivers",
			"packets forwarded":           "ForwDatagrams",
			"packets sent from this host": "OutRequests",
			"fragments received":          "ReasmReqds",
			"packets reassembled ok":      "ReasmOKs",
			"packets fragmented":          "FragOKs",
			"fragments created":           "FragCreates",
		},
		"tcp": {
			"connection requests":   "ActiveOpens",
			"connection accepts":    "PassiveOpens",
			"packets sent":          "OutSegs",
			"packets received":      "InSegs",
			"packets retransmitted": "RetransSegs",
		},
		"udp": {
			"datagrams received":                   "InDatagrams",
			"datagrams output":                     "OutDatagrams",
			"datagrams sent":                       "OutDatagrams",
			"dropped due to no socket":             "NoPorts",
			"dropped due to no socket for unicast": "NoPorts",
		},
	}
	names := map[string]string{"ip": "Ip", "tcp": "Tcp", "udp": "Udp"}
	plural := strings.NewReplacer(
		"packet ", "packets ",
		"datagram ", "datagrams ",
		"fragment ", "fragments ",
		"connection request ", "connection requests ",
		"connection accept ", "connection accepts ",
	)
	out := make(map[string]uint64)
	var section string
	for line := range strings.Lines(output) {
		s := strings.TrimSpace(line)
		if strings.HasSuffix(s, ":") && len(s) > 0 && s[0] >= 'a' && s[0] <= 'z' {
			section = strings.TrimSuffix(s, ":")
			continue
		}
		fields := sections[section]
		if fields == nil {
			continue
		}
		value, desc, ok := strings.Cut(s, " ")
		if !ok {
			continue
		}
		count, err := strconv.ParseUint(value, 10, 64)
		if err != nil {
			continue
		}
		desc, _, _ = strings.Cut(strings.TrimSpace(desc), " (")
		desc = strings.TrimSpace(plural.Replace(desc + " "))
		if key := fields[desc]; key != "" {
			out[names[section]+"."+key] = count
		}
	}
	return out
}
