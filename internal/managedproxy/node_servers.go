package managedproxy

import (
	"errors"
	"net/netip"
	"strings"

	"golang.org/x/net/idna"
)

var errNodeHost = errors.New("服务器地址无效，请填写 IP 地址或域名")

// Check the address syntax without resolving anything on the host. DNS and
// reachability depend on the user's route, which may not be configured yet.
func normalizeNodeHost(server string) (string, error) {
	host := strings.TrimSpace(server)
	if ip, err := netip.ParseAddr(host); err == nil && ip.Zone() == "" {
		return host, nil
	}
	if strings.HasPrefix(host, "[") && strings.HasSuffix(host, "]") {
		if ip, err := netip.ParseAddr(host[1 : len(host)-1]); err == nil && ip.Is6() && ip.Zone() == "" {
			return ip.String(), nil
		}
		return "", errNodeHost
	}
	if strings.IndexFunc(host, func(r rune) bool { return r > 127 }) >= 0 {
		ascii, err := idna.Lookup.ToASCII(host)
		if err != nil {
			return "", errNodeHost
		}
		host = ascii
	}
	name := strings.TrimSuffix(strings.ToLower(host), ".")
	if !exactDNSHost(name) || strings.Count(name, ".") == 3 && strings.Trim(name, "0123456789.") == "" && !legacyIPv4(name).IsValid() {
		return "", errNodeHost
	}
	for _, label := range strings.Split(name, ".") {
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", errNodeHost
		}
	}
	return host, nil
}

// Older imports retained Mihomo's case-insensitive spelling of peer fields.
func endpointOption(p map[string]any, key string) any {
	if v, ok := p[key]; ok {
		return v
	}
	for k, v := range p {
		if strings.EqualFold(k, key) {
			return v
		}
	}
	return nil
}

func wireGuardPeers(p map[string]any) ([]map[string]any, error) {
	switch list := endpointOption(p, "peers").(type) {
	case nil:
		return nil, nil
	case []map[string]any:
		return list, nil
	case []any:
		items := make([]map[string]any, 0, len(list))
		for _, entry := range list {
			peer, ok := entry.(map[string]any)
			if !ok {
				return nil, errors.New("WireGuard 节点的 peers 项必须为对象")
			}
			items = append(items, peer)
		}
		return items, nil
	default:
		return nil, errors.New("WireGuard 节点的 peers 必须为列表")
	}
}

// Mihomo uses the peers instead of the top-level endpoint whenever peers
// is non-empty. All peers of a node share a single outbound dialer.
func dialEndpoints(p map[string]any) []map[string]any {
	if endpointOption(p, "type") == "wireguard" {
		if peers, err := wireGuardPeers(p); err != nil || len(peers) > 0 {
			return peers
		}
	}
	return []map[string]any{p}
}

func nodeServers(p map[string]any) []string {
	endpoints := dialEndpoints(p)
	servers := make([]string, 0, len(endpoints))
	for _, endpoint := range endpoints {
		host, _ := endpointOption(endpoint, "server").(string)
		if host = strings.TrimSpace(host); host != "" {
			servers = append(servers, host)
		}
	}
	return servers
}
