package mdns

import (
	"net"
	"testing"
	"time"

	"golang.org/x/net/dns/dnsmessage"
)

// TestAnnouncementRoundTrip packs an advertisement the way a peer would,
// then parses it back through the browse path — the two halves that must
// agree on the wire. It bypasses the socket (no real multicast in CI):
// buildAnnouncement → Unpack → handleResponse.
func TestAnnouncementRoundTrip(t *testing.T) {
	adv := &ServiceInfo{
		Instance: "peerbox",
		Port:     22,
		Text:     []string{"wash=1", "v=0.9.0"},
		IPv4:     []net.IP{net.IPv4(192, 168, 1, 50)},
	}
	pktSrv := &Server{advertise: adv}
	pkt, err := pktSrv.buildAnnouncement()
	if err != nil {
		t.Fatalf("buildAnnouncement: %v", err)
	}

	var msg dnsmessage.Message
	if err := msg.Unpack(pkt); err != nil {
		t.Fatalf("unpack: %v", err)
	}
	if !msg.Header.Response {
		t.Fatalf("announcement is not a response")
	}

	var got []Entry
	rxSrv := &Server{opts: Options{OnEntry: func(e Entry) { got = append(got, e) }}}
	rxSrv.handleResponse(&msg)

	if len(got) != 1 {
		t.Fatalf("want 1 entry, got %d: %+v", len(got), got)
	}
	e := got[0]
	if e.Instance != "peerbox" {
		t.Errorf("instance = %q, want peerbox", e.Instance)
	}
	if e.Host != "peerbox.local" {
		t.Errorf("host = %q, want peerbox.local", e.Host)
	}
	if e.Port != 22 {
		t.Errorf("port = %d, want 22", e.Port)
	}
	if len(e.Addrs) != 1 || e.Addrs[0].String() != "192.168.1.50" {
		t.Errorf("addrs = %v, want [192.168.1.50]", e.Addrs)
	}
	if len(e.Text) != 2 || e.Text[0] != "wash=1" {
		t.Errorf("text = %v, want [wash=1 v=0.9.0]", e.Text)
	}
}

// TestQueryIsValidPTR confirms the browse query packs as a PTR question
// for the wash service and is a query (not a response).
func TestQueryIsValidPTR(t *testing.T) {
	q := dnsmessage.Message{
		Questions: []dnsmessage.Question{{
			Name:  dnsmessage.MustNewName(fqService()),
			Type:  dnsmessage.TypePTR,
			Class: dnsmessage.ClassINET,
		}},
	}
	pkt, err := q.Pack()
	if err != nil {
		t.Fatalf("pack query: %v", err)
	}
	var msg dnsmessage.Message
	if err := msg.Unpack(pkt); err != nil {
		t.Fatalf("unpack query: %v", err)
	}
	if msg.Header.Response {
		t.Fatalf("query packed as a response")
	}
	if len(msg.Questions) != 1 || msg.Questions[0].Type != dnsmessage.TypePTR {
		t.Fatalf("want one PTR question, got %+v", msg.Questions)
	}
	if msg.Questions[0].Name.String() != "_wash._tcp.local." {
		t.Errorf("question name = %q", msg.Questions[0].Name.String())
	}
}

// TestForeignServiceIgnored proves a non-wash announcement sharing the
// multicast group (a printer, a Spotify device) does NOT leak into Entries
// — regression for the live-LAN bug where the fallback loop emitted any
// SRV-bearing instance regardless of service type.
func TestForeignServiceIgnored(t *testing.T) {
	mkName := dnsmessage.MustNewName
	msg := dnsmessage.Message{
		Header: dnsmessage.Header{Response: true, Authoritative: true},
		Answers: []dnsmessage.Resource{
			// A foreign service: SRV + A, no _wash PTR.
			{
				Header: dnsmessage.ResourceHeader{Name: mkName("printer._http._tcp.local."), Type: dnsmessage.TypeSRV, Class: dnsmessage.ClassINET, TTL: 120},
				Body:   &dnsmessage.SRVResource{Port: 80, Target: mkName("printer.local.")},
			},
			{
				Header: dnsmessage.ResourceHeader{Name: mkName("printer.local."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 120},
				Body:   &dnsmessage.AResource{A: [4]byte{172, 16, 16, 142}},
			},
			// A real wash peer in the same packet.
			{
				Header: dnsmessage.ResourceHeader{Name: mkName(fqService()), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET, TTL: 120},
				Body:   &dnsmessage.PTRResource{PTR: mkName("realbox._wash._tcp.local.")},
			},
			{
				Header: dnsmessage.ResourceHeader{Name: mkName("realbox._wash._tcp.local."), Type: dnsmessage.TypeSRV, Class: dnsmessage.ClassINET, TTL: 120},
				Body:   &dnsmessage.SRVResource{Port: 22, Target: mkName("realbox.local.")},
			},
			{
				Header: dnsmessage.ResourceHeader{Name: mkName("realbox.local."), Type: dnsmessage.TypeA, Class: dnsmessage.ClassINET, TTL: 120},
				Body:   &dnsmessage.AResource{A: [4]byte{172, 16, 17, 5}},
			},
		},
	}
	var got []Entry
	srv := &Server{opts: Options{OnEntry: func(e Entry) { got = append(got, e) }}}
	srv.handleResponse(&msg)

	if len(got) != 1 {
		t.Fatalf("want only the wash peer, got %d: %+v", len(got), got)
	}
	if got[0].Instance != "realbox" {
		t.Errorf("emitted wrong instance %q (foreign service leaked?)", got[0].Instance)
	}
}

// replyServer is an advertising Server on two fake interfaces that records
// which interface each write went out of, instead of touching a socket.
func replyServer(sent *[]int) *Server {
	return &Server{
		ifaces:    []net.Interface{{Index: 2, Name: "eth0"}, {Index: 3, Name: "eth1"}},
		advertise: &ServiceInfo{Instance: "carrier", Port: 22, IPv4: []net.IP{net.IPv4(10, 0, 0, 2)}},
		write: func(ifi *net.Interface, _ []byte) error {
			*sent = append(*sent, ifi.Index)
			return nil
		},
	}
}

func washQuery(known ...dnsmessage.Resource) *dnsmessage.Message {
	return &dnsmessage.Message{
		Questions: []dnsmessage.Question{{Name: dnsmessage.MustNewName(fqService()), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET}},
		Answers:   known,
	}
}

// TestQueryAnsweredOnArrivalInterface: a query is answered only on the
// interface it came in on, not multicast out of every joined interface
// (where an mDNS reflector would copy it into every other subnet again).
func TestQueryAnsweredOnArrivalInterface(t *testing.T) {
	var sent []int
	s := replyServer(&sent)
	s.handleQuery(washQuery(), 3)
	if len(sent) != 1 || sent[0] != 3 {
		t.Fatalf("sent on %v, want [3]", sent)
	}
	// Unknown arrival interface (no control message): answer everywhere.
	sent = nil
	s.lastAnnounce = nil
	s.handleQuery(washQuery(), 0)
	if len(sent) != 2 {
		t.Fatalf("unknown iface: sent on %v, want both", sent)
	}
}

// TestAnnounceRateLimitedPerInterface: a burst of queries (a reflector
// hands us one copy per subnet it bridges) draws at most one response per
// interface per second (RFC 6762 §6).
func TestAnnounceRateLimitedPerInterface(t *testing.T) {
	var sent []int
	s := replyServer(&sent)
	pkt, err := s.buildAnnouncement()
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Now()
	s.sendAnnouncement(pkt, 2, t0)
	s.sendAnnouncement(pkt, 2, t0.Add(300*time.Millisecond)) // limited
	s.sendAnnouncement(pkt, 3, t0.Add(300*time.Millisecond)) // other iface: fine
	s.sendAnnouncement(pkt, 0, t0.Add(600*time.Millisecond)) // both limited
	s.sendAnnouncement(pkt, 2, t0.Add(minAnnounceGap))       // gap elapsed
	want := []int{2, 3, 2}
	if len(sent) != len(want) {
		t.Fatalf("sent on %v, want %v", sent, want)
	}
	for i := range want {
		if sent[i] != want[i] {
			t.Fatalf("sent on %v, want %v", sent, want)
		}
	}
}

// TestKnownAnswerSuppression: a querier that already lists our PTR with
// at least half its TTL left gets no reply (RFC 6762 §7.1); a stale one,
// or another instance's PTR, still does.
func TestKnownAnswerSuppression(t *testing.T) {
	ptr := func(inst string, ttl uint32) dnsmessage.Resource {
		return dnsmessage.Resource{
			Header: dnsmessage.ResourceHeader{Name: dnsmessage.MustNewName(fqService()), Type: dnsmessage.TypePTR, Class: dnsmessage.ClassINET, TTL: ttl},
			Body:   &dnsmessage.PTRResource{PTR: dnsmessage.MustNewName(inst + "." + fqService())},
		}
	}
	cases := []struct {
		name  string
		known dnsmessage.Resource
		reply bool
	}{
		{"fresh own PTR", ptr("Carrier", recordTTL), false},
		{"stale own PTR", ptr("carrier", recordTTL/2-1), true},
		{"other instance", ptr("otherbox", recordTTL), true},
	}
	for _, c := range cases {
		var sent []int
		s := replyServer(&sent)
		s.handleQuery(washQuery(c.known), 2)
		if got := len(sent) > 0; got != c.reply {
			t.Errorf("%s: replied=%v, want %v", c.name, got, c.reply)
		}
	}
}

func TestTrimService(t *testing.T) {
	cases := map[string]string{
		"peerbox._wash._tcp.local.": "peerbox",
		"PeerBox._wash._tcp.local.": "peerbox", // lowercased
		"bare.":                     "bare",
	}
	for in, want := range cases {
		if got := trimService(in); got != want {
			t.Errorf("trimService(%q) = %q, want %q", in, got, want)
		}
	}
}
