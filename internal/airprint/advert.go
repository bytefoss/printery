package airprint

import (
	"net"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/brutella/dnssd"
	"github.com/miekg/dns"

	"github.com/bytefoss/printery/internal/printers"
)

const (
	subtype    = "_universal._sub._ipp._tcp.local." // iOS lists only printers that answer to this name
	nameSuffix = " @ Printery"
	maxLabel   = 63 - len(" (99)") // dnssd may append a number after a name conflict
	topBit     = 1 << 15           // of a question's class: "answer me directly"
)

// Share is what the network needs to know about a shared printer.
type Share struct {
	ID, Name, MakeModel string
	Color, Duplex       bool
}

func shareOf(p printers.Printer) Share {
	s := Share{ID: p.ID, Name: p.Name}
	if c := p.Capabilities; c != nil {
		s.MakeModel = c.MakeModel
		s.Color = slices.Contains(c.ColorModes, "color")
		s.Duplex = slices.ContainsFunc(c.Sides, func(v string) bool { return v != "one-sided" })
	}
	return s
}

// clip cuts s to at most n bytes without splitting a character.
func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}

func instanceName(name, suffix string) string {
	return clip(name, maxLabel-len(suffix)) + suffix
}

func service(s Share, port int) (dnssd.Service, error) {
	flag := map[bool]string{true: "T", false: "F"}
	model := s.MakeModel
	if model == "" {
		model = s.Name
	}
	model = clip(model, 200) // a TXT string holds 255 bytes
	urf := "V1.4,CP1,W8,PQ3-4-5,RS300"
	if s.Color {
		urf += ",SRGB24"
	}
	if s.Duplex {
		urf += ",DM1"
	}
	return dnssd.NewService(dnssd.Config{
		Name: instanceName(s.Name, nameSuffix),
		Type: "_ipp._tcp",
		Host: "printery-" + strings.TrimPrefix(s.ID, "p_"), // not the machine's name, which avahi may own
		Port: port,
		Text: map[string]string{
			"txtvers": "1", "qtotal": "1", "priority": "0", "rp": "printers/" + s.ID,
			"ty": model, "product": "(" + model + ")", "note": "",
			"pdl": "application/pdf,image/jpeg,image/urf", "URF": urf,
			"UUID":  strings.TrimPrefix(UUID(s.ID), "urn:uuid:"),
			"Color": flag[s.Color], "Duplex": flag[s.Duplex], "Copies": "T", "Kind": "document", "PaperMax": "legal-A4",
		},
	})
}

// services builds one service per share and numbers those whose names would collide.
func services(shares []Share, port int) ([]dnssd.Service, error) {
	var out []dnssd.Service
	used := map[string]bool{}
	for _, sh := range shares {
		s, err := service(sh, port)
		if err != nil {
			return nil, err
		}
		for n := 2; used[strings.ToLower(s.Name)]; n++ {
			s.Name = instanceName(sh.Name, " "+strconv.Itoa(n)+nameSuffix)
		}
		used[strings.ToLower(s.Name)] = true
		out = append(out, s)
	}
	return out, nil
}

// subtypeReply answers the questions dnssd can't: the AirPrint subtype, and instance names with
// non-ASCII letters, which dnssd doesn't recognise once DNS has escaped them. It returns nil
// when q holds no such question.
func subtypeReply(q *dns.Msg, svcs []dnssd.Service, iface *net.Interface) *dns.Msg {
	if q.Response {
		return nil
	}
	r := new(dns.Msg)
	for _, question := range q.Question {
		if class := question.Qclass &^ topBit; class != dns.ClassINET && class != dns.ClassANY {
			continue
		}
		for _, s := range svcs {
			srv, txt := dnssd.SRV(s), dnssd.TXT(s)
			switch {
			case question.Qtype == dns.TypePTR && strings.EqualFold(question.Name, subtype):
				r.Answer = append(r.Answer, subtypePTR(s))
				r.Extra = append(r.Extra, srv, txt)
			case (question.Qtype == dns.TypeSRV || question.Qtype == dns.TypeTXT || question.Qtype == dns.TypeANY) &&
				!ascii(s.Name) && strings.EqualFold(question.Name, escaped(s.EscapedServiceInstanceName())):
				r.Answer = append(r.Answer, srv, txt)
			default:
				continue
			}
			for _, a := range dnssd.A(s, iface) {
				r.Extra = append(r.Extra, a)
			}
			for _, a := range dnssd.AAAA(s, iface) {
				r.Extra = append(r.Extra, a)
			}
		}
	}
	if len(r.Answer) == 0 {
		return nil
	}
	answer, extra := r.Answer, r.Extra
	r.SetReply(q)
	r.Answer, r.Extra, r.Authoritative, r.Compress = answer, extra, true, true
	return r
}

func subtypePTR(s dnssd.Service) *dns.PTR {
	ptr := dnssd.PTR(s)
	ptr.Hdr.Name = subtype
	return ptr
}

func ascii(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf })
}

// escaped is name the way it looks after a trip over the wire.
func escaped(name string) string {
	buf := make([]byte, 256)
	end, err := dns.PackDomainName(name, buf, 0, nil, false)
	if err != nil {
		return name
	}
	out, _, err := dns.UnpackDomainName(buf[:end], 0)
	if err != nil {
		return name
	}
	return out
}

// address says where reply r to question q goes, and strips what a multicast DNS reply must not carry.
func address(q, r *dns.Msg, from *net.UDPAddr) *net.UDPAddr {
	if from.Port != mdnsGroup.Port {
		return from // a plain DNS resolver: it needs the ID and the question back
	}
	r.Id, r.Question = 0, nil
	if len(q.Question) > 0 && q.Question[0].Qclass&topBit != 0 {
		return from
	}
	return mdnsGroup
}
