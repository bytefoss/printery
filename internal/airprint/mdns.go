package airprint

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"sync"
	"time"

	"github.com/brutella/dnssd"
	"github.com/miekg/dns"
	"golang.org/x/net/ipv4"
)

var mdnsGroup = &net.UDPAddr{IP: dnssd.IPv4LinkLocalMulticast, Port: 5353}

type Advertiser interface {
	// Advertise announces shares until ctx ends, then says goodbye. It returns when done.
	Advertise(ctx context.Context, shares []Share, port int) error
}

// MDNS announces on the real network: dnssd does the standard records, and a second socket
// answers what dnssd can't (see subtypeReply).
// shortcut: the second socket is IPv4 only, add ff02::fb when a network without IPv4 needs AirPrint.
type MDNS struct{}

func (MDNS) Advertise(parent context.Context, shares []Share, port int) error {
	svcs, err := services(shares, port)
	if err != nil {
		return err
	}
	// Opened before dnssd's socket: Linux gives unicast packets for a shared port to the newest one.
	sub, err := listenSubtype()
	if err != nil {
		return err
	}
	defer sub.Close()
	resp, err := dnssd.NewResponder()
	if err != nil {
		return err
	}
	var handles []dnssd.ServiceHandle
	for _, s := range svcs {
		h, err := resp.Add(s)
		if err != nil {
			return err
		}
		handles = append(handles, h)
	}
	current := func() (out []dnssd.Service) { // dnssd may have renamed one after a conflict
		for _, h := range handles {
			out = append(out, h.Service())
		}
		return out
	}

	// dnssd's readers only exit on context.Canceled (see discovery.go), so never pass on a deadline.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	defer context.AfterFunc(parent, cancel)()

	var wg sync.WaitGroup
	wg.Go(func() { answerSubtype(ctx, sub, current) })
	wg.Go(func() {
		// dnssd first checks each name for about a second; announce the names it settled on.
		wait := time.Duration(len(shares)+1) * time.Second
		for range 2 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			announceSubtype(sub, current(), false)
			wait = time.Second
		}
	})
	wg.Go(func() {
		// Joining again is an error we ignore. A network that comes up later is picked up here.
		for tick := time.NewTicker(30 * time.Second); ; {
			select {
			case <-ctx.Done():
				tick.Stop()
				return
			case <-tick.C:
				join(sub)
			}
		}
	})

	err = resp.Respond(ctx)
	cancel()
	announceSubtype(sub, current(), true)
	sub.Close()
	wg.Wait()
	if errors.Is(err, context.Canceled) {
		return nil
	}
	return err
}

func listenSubtype() (*ipv4.PacketConn, error) {
	conn, err := net.ListenUDP("udp4", mdnsGroup)
	if err != nil {
		return nil, err
	}
	c := ipv4.NewPacketConn(conn)
	_ = c.SetControlMessage(ipv4.FlagInterface, true) // not implemented on Windows
	for _, err := range []error{c.SetTTL(255), c.SetMulticastTTL(255), c.SetMulticastLoopback(true)} {
		if err != nil {
			slog.Warn("airprint: multicast socket option", "err", err)
		}
	}
	join(c)
	return c, nil
}

func join(c *ipv4.PacketConn) {
	for _, iface := range dnssd.MulticastInterfaces() {
		_ = c.JoinGroup(iface, &net.UDPAddr{IP: mdnsGroup.IP})
	}
}

func answerSubtype(ctx context.Context, c *ipv4.PacketConn, current func() []dnssd.Service) {
	buf := make([]byte, 65536)
	for {
		n, cm, from, err := c.ReadFrom(buf)
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, net.ErrClosed) {
				return
			}
			time.Sleep(100 * time.Millisecond) // don't spin on a broken socket
			continue
		}
		q, src := new(dns.Msg), from.(*net.UDPAddr)
		if q.Unpack(buf[:n]) != nil || cm == nil {
			continue
		}
		iface, err := net.InterfaceByIndex(cm.IfIndex)
		if err != nil {
			continue
		}
		if r := subtypeReply(q, current(), iface); r != nil {
			sendMDNS(c, r, iface, address(q, r, src))
		}
	}
}

func announceSubtype(c *ipv4.PacketConn, svcs []dnssd.Service, goodbye bool) {
	for _, iface := range dnssd.MulticastInterfaces() {
		q := new(dns.Msg)
		q.SetQuestion(subtype, dns.TypePTR)
		r := subtypeReply(q, svcs, iface)
		if r == nil {
			return
		}
		if goodbye {
			r.Extra = nil
			for _, rr := range r.Answer {
				rr.Header().Ttl = 0
			}
		}
		sendMDNS(c, r, iface, address(q, r, mdnsGroup))
	}
}

func sendMDNS(c *ipv4.PacketConn, m *dns.Msg, iface *net.Interface, to *net.UDPAddr) {
	b, err := m.Pack()
	if err == nil {
		_ = c.SetWriteDeadline(time.Now().Add(time.Second))
		_, err = c.WriteTo(b, &ipv4.ControlMessage{IfIndex: iface.Index}, to)
	}
	if err != nil {
		slog.Debug("airprint: mDNS send", "interface", iface.Name, "err", err)
	}
}
