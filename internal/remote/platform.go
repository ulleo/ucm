package remote

import (
	"net"
	"os"
	"path/filepath"
	"strings"
)

// Desktop attaches OS network observation, DNS-SD and private-key protection.
// Tests supply isolated adapters to New instead of accessing the user's devices.
func Desktop(o Options) *Service {
	if home, err := os.UserHomeDir(); err == nil {
		o.TrialDir = filepath.Join(home, ".config", "ucm", "viewer-trial")
	}
	host, _ := os.Hostname()
	host, _, _ = strings.Cut(host, ".")
	if len(host) == 0 || len(host) > 63 {
		host = "ucm"
	}
	o.ComputerName = host
	platform(&o)
	return New(o)
}

// A remembered grant must include independent evidence of the attached
// network. In particular an interface, SSID or reused IP alone is not enough.
func interfaces(signatures map[int]string, revision uint64) []Interface {
	var networks []Interface
	nics, _ := net.Interfaces()
	for _, nic := range nics {
		if nic.Flags&net.FlagLoopback != 0 || nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagRunning == 0 {
			continue
		}
		addresses, _ := nic.Addrs()
		for _, addr := range addresses {
			ip, _, err := net.ParseCIDR(addr.String())
			if err != nil || ip.To4() == nil || !ip.IsGlobalUnicast() {
				continue
			}
			networks = append(networks, Interface{Name: nic.Name, Index: nic.Index, IP: ip.String(), Fingerprint: signatures[nic.Index], Revision: revision})
		}
	}
	return networks
}

func gatewaySignature(gateway net.IP, hardware []byte) string {
	// Reject multicast, locally administered, zero and incomplete ARP entries.
	if len(hardware) != 6 || hardware[0]&3 != 0 || string(hardware) == "\x00\x00\x00\x00\x00\x00" {
		return ""
	}
	return gateway.String() + "/" + net.HardwareAddr(hardware).String()
}
