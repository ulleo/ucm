package remote

import (
	"context"
	"errors"
	"maps"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

const desktopService = "_ucm._tcp.local."

// Advertisements are hints for the address field only. Neither discovery
// nor automatic reconnection changes a saved route or trusts a new issuer.
func (*DesktopClient) Discover(ctx context.Context) ([]string, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	deadline, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	nics, err := net.Interfaces()
	if err != nil {
		return nil, errors.New("无法检查网络，请手动填写电脑地址")
	}
	results := make(chan []string, len(nics))
	pending := 0
	for _, nic := range nics {
		if nic.Flags&net.FlagUp == 0 || nic.Flags&net.FlagLoopback != 0 || nic.Flags&net.FlagMulticast == 0 {
			continue
		}
		pending++
		go func() { results <- discoverOn(deadline, &nic) }()
	}
	all := make(map[string]bool)
	for range pending {
		for _, address := range <-results {
			all[address] = true
		}
	}
	return slices.Sorted(maps.Keys(all)), ctx.Err()
}

func discoverOn(ctx context.Context, nic *net.Interface) []string {
	group := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	socket, err := net.ListenMulticastUDP("udp4", nic, group)
	if err != nil {
		return nil
	}
	defer socket.Close()
	stop := context.AfterFunc(ctx, func() { socket.Close() })
	defer stop()
	pc := ipv4.NewPacketConn(socket)
	if pc.SetMulticastInterface(nic) != nil || pc.SetMulticastTTL(255) != nil {
		return nil
	}
	ask := func(q dnsmessage.Question) {
		query := dnsmessage.Message{Questions: []dnsmessage.Question{q}}
		if data, err := query.Pack(); err == nil {
			_, _ = socket.WriteToUDP(data, group)
		}
	}
	ask(dnsmessage.Question{Name: dnsmessage.MustNewName(desktopService), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET})
	var entries desktopAnnouncements
	var packet [9000]byte
	for {
		n, sender, err := socket.ReadFromUDP(packet[:])
		if err != nil {
			break
		}
		var msg dnsmessage.Message
		if sender.Port == group.Port && msg.Unpack(packet[:n]) == nil && msg.Response {
			entries.add(msg, ask)
		}
	}
	return entries.addresses()
}

// Bonjour can split an instance, port and IPv4 address across replies. Keep
// the cache per interface and only request missing records for UCM services.
type desktopAnnouncements struct {
	instances map[string]dnsmessage.Name
	services  map[string]dnsmessage.SRVResource
	hosts     map[string][4]byte
	asked     map[dnsmessage.Question]bool
}

func (d *desktopAnnouncements) add(msg dnsmessage.Message, ask func(dnsmessage.Question)) {
	if d.instances == nil {
		d.instances = make(map[string]dnsmessage.Name)
		d.services = make(map[string]dnsmessage.SRVResource)
		d.hosts = make(map[string][4]byte)
		d.asked = make(map[dnsmessage.Question]bool)
	}
	for _, records := range [][]dnsmessage.Resource{msg.Answers, msg.Additionals} {
		for _, r := range records {
			if r.Header.TTL == 0 || len(d.instances)+len(d.services)+len(d.hosts) >= 512 {
				continue
			}
			name := strings.ToLower(r.Header.Name.String())
			switch body := r.Body.(type) {
			case *dnsmessage.PTRResource:
				target := strings.ToLower(body.PTR.String())
				if name == desktopService && strings.HasSuffix(target, "."+desktopService) {
					d.instances[target] = body.PTR
				}
			case *dnsmessage.SRVResource:
				if strings.HasSuffix(name, "."+desktopService) && body.Port != 0 {
					d.services[name] = *body
				}
			case *dnsmessage.AResource:
				if netip.AddrFrom4(body.A).IsGlobalUnicast() {
					d.hosts[name] = body.A
				}
			}
		}
	}
	for instance, name := range d.instances {
		q := dnsmessage.Question{Name: name, Type: dnsmessage.TypeSRV, Class: dnsmessage.ClassINET}
		if srv, ok := d.services[instance]; ok {
			if _, ok := d.hosts[strings.ToLower(srv.Target.String())]; ok {
				continue
			}
			q.Name, q.Type = srv.Target, dnsmessage.TypeA
		}
		if !d.asked[q] && len(d.asked) < 64 {
			d.asked[q] = true
			ask(q)
		}
	}
}

func (d *desktopAnnouncements) addresses() []string {
	var results []string
	for name := range d.instances {
		srv, ok := d.services[name]
		if !ok {
			continue
		}
		if ip, ok := d.hosts[strings.ToLower(srv.Target.String())]; ok {
			results = append(results, netip.AddrPortFrom(netip.AddrFrom4(ip), srv.Port).String())
		}
	}
	return results
}
