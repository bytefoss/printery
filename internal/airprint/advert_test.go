package airprint

import (
	"context"
	"net"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/brutella/dnssd"
	"github.com/miekg/dns"
	"github.com/stretchr/testify/require"

	"github.com/bytefoss/printery/internal/ipp"
	"github.com/bytefoss/printery/internal/printers"
)

func TestServiceRecords(t *testing.T) {
	s, err := service(Share{ID: "p_ab12cd34", Name: "Office", MakeModel: "Acme 5", Color: true, Duplex: true}, 631)
	require.NoError(t, err)
	require.Equal(t, "Office @ Printery", s.Name)
	require.Equal(t, "_ipp._tcp", s.Type)
	require.Equal(t, "printery-ab12cd34", s.Host)
	require.Equal(t, 631, s.Port)
	require.Equal(t, map[string]string{
		"txtvers": "1", "qtotal": "1", "priority": "0", "rp": "printers/p_ab12cd34",
		"ty": "Acme 5", "product": "(Acme 5)", "note": "",
		"pdl":   "application/pdf,image/jpeg,image/urf",
		"URF":   "V1.4,CP1,W8,PQ3-4-5,RS300,SRGB24,DM1",
		"UUID":  strings.TrimPrefix(UUID("p_ab12cd34"), "urn:uuid:"),
		"Color": "T", "Duplex": "T", "Copies": "T", "Kind": "document", "PaperMax": "legal-A4",
	}, s.Text)
}

func TestServiceMono(t *testing.T) {
	s, err := service(Share{ID: "p_ab12cd34", Name: "Office"}, 631)
	require.NoError(t, err)
	require.Equal(t, "V1.4,CP1,W8,PQ3-4-5,RS300", s.Text["URF"])
	require.Equal(t, "F", s.Text["Color"])
	require.Equal(t, "F", s.Text["Duplex"])
	require.Equal(t, "Office", s.Text["ty"])
}

func TestShareOf(t *testing.T) {
	p := printers.Printer{ID: "p_ab12cd34", Name: "Office"}
	require.Equal(t, Share{ID: "p_ab12cd34", Name: "Office"}, shareOf(p))
	p.Capabilities = &ipp.Capabilities{MakeModel: "Acme", ColorModes: []string{"monochrome"}, Sides: []string{"one-sided"}}
	require.Equal(t, Share{ID: "p_ab12cd34", Name: "Office", MakeModel: "Acme"}, shareOf(p))
	p.Capabilities = &ipp.Capabilities{ColorModes: []string{"auto", "color"}, Sides: []string{"one-sided", "two-sided-long-edge"}}
	require.Equal(t, Share{ID: "p_ab12cd34", Name: "Office", Color: true, Duplex: true}, shareOf(p))
}

func TestServiceLongName(t *testing.T) {
	s, err := service(Share{ID: "p_ab12cd34", Name: strings.Repeat("ü", 64), MakeModel: strings.Repeat("m", 400)}, 631)
	require.NoError(t, err)
	require.LessOrEqual(t, len(s.Name), 63)
	require.True(t, utf8.ValidString(s.Name))
	require.True(t, strings.HasSuffix(s.Name, " @ Printery"))
	_, err = subtypeReply(question(subtype, dns.TypePTR), []dnssd.Service{s}, nil).Pack()
	require.NoError(t, err) // a TXT string holds at most 255 bytes
}

// Printer names are not unique in the app, but instance names must be on one responder.
func TestServicesWithSameName(t *testing.T) {
	long := strings.Repeat("x", 64)
	svcs, err := services([]Share{{ID: "p_ab12cd34", Name: "Office"}, {ID: "p_ab12cd35", Name: "office"},
		{ID: "p_ab12cd36", Name: long}, {ID: "p_ab12cd37", Name: long}}, 631)
	require.NoError(t, err)
	seen := map[string]bool{}
	for _, s := range svcs {
		require.LessOrEqual(t, len(s.Name), 63)
		require.False(t, seen[strings.ToLower(s.Name)], s.Name)
		seen[strings.ToLower(s.Name)] = true
	}
}

func question(name string, typ uint16) *dns.Msg {
	q := new(dns.Msg)
	q.SetQuestion(name, typ)
	return q
}

func TestSubtypeReply(t *testing.T) {
	a, _ := service(Share{ID: "p_ab12cd34", Name: "Office"}, 631)
	b, _ := service(Share{ID: "p_ab12cd35", Name: "Lab"}, 631)
	svcs := []dnssd.Service{a, b}
	r := subtypeReply(question("_Universal._sub._IPP._tcp.local.", dns.TypePTR), svcs, nil)
	require.NotNil(t, r)
	require.True(t, r.Response)
	require.Len(t, r.Answer, 2)
	for i, s := range svcs {
		ptr := r.Answer[i].(*dns.PTR)
		require.Equal(t, "_universal._sub._ipp._tcp.local.", ptr.Hdr.Name)
		require.Equal(t, s.EscapedServiceInstanceName(), ptr.Ptr)
	}
	types := map[uint16]int{}
	for _, rr := range r.Extra {
		types[rr.Header().Rrtype]++
	}
	require.Equal(t, 2, types[dns.TypeSRV])
	require.Equal(t, 2, types[dns.TypeTXT])

	resp := question(subtype, dns.TypePTR)
	resp.Response = true
	require.Nil(t, subtypeReply(question("_ipp._tcp.local.", dns.TypePTR), svcs, nil))
	require.Nil(t, subtypeReply(question(subtype, dns.TypeA), svcs, nil))
	require.Nil(t, subtypeReply(resp, svcs, nil))
	require.Nil(t, subtypeReply(question(subtype, dns.TypePTR), nil, nil))
}

// dnssd compares names as text, so it never recognises a question for a non-ASCII instance
// name, which arrives with its bytes escaped.
func TestSubtypeReplyNonASCIIInstance(t *testing.T) {
	s, _ := service(Share{ID: "p_ab12cd34", Name: "Büro"}, 631)
	plain, _ := service(Share{ID: "p_ab12cd35", Name: "Office"}, 631)
	svcs := []dnssd.Service{plain, s}
	wire, err := question(s.EscapedServiceInstanceName(), dns.TypeSRV).Pack()
	require.NoError(t, err)
	q := new(dns.Msg)
	require.NoError(t, q.Unpack(wire))
	r := subtypeReply(q, svcs, nil)
	require.NotNil(t, r)
	require.Len(t, r.Answer, 2)
	require.Equal(t, "printery-ab12cd34.local.", r.Answer[0].(*dns.SRV).Target)
	require.Nil(t, subtypeReply(question(plain.EscapedServiceInstanceName(), dns.TypeSRV), svcs, nil)) // dnssd answers this one
}

func TestReplyAddress(t *testing.T) {
	s, _ := service(Share{ID: "p_ab12cd34", Name: "Office"}, 631)
	phone := &net.UDPAddr{IP: net.IPv4(192, 168, 1, 20), Port: 5353}
	legacy := &net.UDPAddr{IP: phone.IP, Port: 40000}

	q := question(subtype, dns.TypePTR)
	r := subtypeReply(q, []dnssd.Service{s}, nil)
	require.Equal(t, dnssd.IPv4LinkLocalMulticast.String(), address(q, r, phone).IP.String())
	require.Empty(t, r.Question)
	require.Zero(t, r.Id)

	q.Question[0].Qclass |= 1 << 15 // unicast answer wanted
	r = subtypeReply(q, []dnssd.Service{s}, nil)
	require.NotNil(t, r)
	require.Equal(t, phone, address(q, r, phone))

	q = question(subtype, dns.TypePTR)
	r = subtypeReply(q, []dnssd.Service{s}, nil)
	require.Equal(t, legacy, address(q, r, legacy))
	require.Equal(t, q.Id, r.Id)
	require.Equal(t, q.Question, r.Question)
}

func TestAdvertiseSmoke(t *testing.T) {
	if os.Getenv("PRINTERY_MDNS_TESTS") != "1" {
		t.Skip("set PRINTERY_MDNS_TESTS=1 to use the real network")
	}
	ctx, cancel := context.WithCancel(context.Background())
	time.AfterFunc(5*time.Second, cancel)
	require.NoError(t, MDNS{}.Advertise(ctx, []Share{{ID: "p_ab12cd34", Name: "Smoke"}}, 631))
}
