package remote

import (
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/dns/dnsmessage"
	"golang.org/x/net/ipv4"
)

// Join and send to mDNS only on the approved adapter. Publish no TXT data
// beyond the DNS-SD mandatory empty record.
func publish(nic Interface, name string, port int) (func(), error) {
	ifc, err := net.InterfaceByIndex(nic.Index)
	if err != nil {
		return nil, err
	}
	group := &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}
	udp, err := net.ListenMulticastUDP("udp4", ifc, group)
	if err != nil {
		return nil, err
	}
	if err := ipv4.NewPacketConn(udp).SetMulticastTTL(255); err != nil {
		udp.Close()
		return nil, err
	}
	service := dnsmessage.MustNewName("_ucm._tcp.local.")
	instance := dnsmessage.MustNewName(name + "." + service.String())
	host := dnsmessage.MustNewName(name + ".local.")
	packet := func(ttl uint32) ([]byte, error) {
		unique := func(n dnsmessage.Name) dnsmessage.ResourceHeader {
			return dnsmessage.ResourceHeader{Name: n, Class: 0x8001, TTL: ttl}
		}
		response := dnsmessage.Message{
			Header: dnsmessage.Header{Response: true, Authoritative: true},
			Answers: []dnsmessage.Resource{
				{Header: dnsmessage.ResourceHeader{Name: service, Class: dnsmessage.ClassINET, TTL: ttl}, Body: &dnsmessage.PTRResource{PTR: instance}},
				{Header: unique(instance), Body: &dnsmessage.SRVResource{Target: host, Port: uint16(port)}},
				{Header: unique(instance), Body: &dnsmessage.TXTResource{TXT: []string{""}}},
				{Header: unique(host), Body: &dnsmessage.AResource{A: [4]byte(net.ParseIP(nic.IP).To4())}},
			},
		}
		return response.Pack()
	}
	announcement, err := packet(120)
	if err == nil {
		_, err = udp.WriteToUDP(announcement, group)
	}
	if err != nil {
		udp.Close()
		return nil, err
	}
	var mu sync.Mutex
	go func() {
		var buf [4096]byte
		var last time.Time
		for {
			n, _, err := udp.ReadFromUDP(buf[:])
			if err != nil {
				return
			}
			var q dnsmessage.Message
			if time.Since(last) < 250*time.Millisecond || q.Unpack(buf[:n]) != nil || q.Response {
				continue
			}
			for _, question := range q.Questions {
				label := question.Name.String()
				if strings.EqualFold(label, service.String()) || strings.EqualFold(label, instance.String()) || strings.EqualFold(label, host.String()) {
					mu.Lock()
					udp.WriteToUDP(announcement, group)
					mu.Unlock()
					last = time.Now()
					break
				}
			}
		}
	}()
	return func() {
		mu.Lock()
		defer mu.Unlock()
		goodbye, _ := packet(0)
		udp.WriteToUDP(goodbye, group)
		udp.Close()
	}, nil
}
