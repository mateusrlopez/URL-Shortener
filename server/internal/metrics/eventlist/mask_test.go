package eventlist

import (
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/eventlist/internal/db"
	"github.com/mateusrlopez/URL-Shortener/server/internal/metrics/store"
)

// maskCases are addresses and what the API shows of them.
var maskCases = []struct{ ip, want string }{
	{"203.0.113.7", "203.0.113.x"},
	{"198.51.100.255", "198.51.100.x"},
	{"10.0.0.1", "10.0.0.x"},
	{"127.0.0.1", "127.0.0.x"},
	{"0.0.0.9", "0.0.0.x"},
	{"2001:db8:4f:1234:5678:9abc:def0:1234", "2001:db8:4f::x"},
	{"2001:0DB8:004F:0000:0000:0000:0000:0001", "2001:db8:4f::x"},
	{"2001:db8:4f::1", "2001:db8:4f::x"},
	{"2001:db8::7334", "2001:db8::x"},
	{"2001::4f:7334:1", "2001::x"},
	{"2001:0:4f:aaaa::1", "2001:0:4f::x"},
	{"::1", "::x"},
	{"::", "::x"},
	{"::5:6:7:8", "::x"},
	{"0:0:1::9", "0:0:1::x"},
	{"0:db8:0:7777::2", "0:db8::x"},
	{"::203.0.113.8", "::x"},
	{"::ffff:203.0.113.77", "203.0.113.x"},
	{"::ffff:192.0.2.200", "192.0.2.x"},
	{"ffff:ffff:ffff:ffff:ffff:ffff:ffff:ffff", "ffff:ffff:ffff::x"},
}

// AC-DSH-05: an answer has the masked IP and no full one, in no header either,
// for every form of address, also one stored as written inside IPv6.
func TestMaskedIPs(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Masked1")
	events := make([]store.Event, len(maskCases)+1)
	for i, test := range maskCases {
		events[i] = store.Event{At: start.Add(-time.Duration(i) * time.Second), IP: netip.MustParseAddr(test.ip)}
	}
	events[len(maskCases)] = store.Event{At: start.Add(-time.Hour)}
	f.insert(t, id, events...)
	// The store writes an IPv4 inside IPv6 as IPv4. Keep one as it came.
	if _, err := f.db.Pool.Exec(t.Context(),
		"UPDATE access_events SET ip = '::ffff:192.0.2.200' WHERE ip = '192.0.2.200'"); err != nil {
		t.Fatal(err)
	}

	rec := f.send(t, owner, id+"/metrics/events?limit=100")
	page := f.page(t, owner, id, "?limit=100")
	if len(page.Items) != len(events) {
		t.Fatalf("%d items, want %d: %s", len(page.Items), len(events), rec.Body)
	}
	for i, test := range maskCases {
		if got := page.Items[i].MaskedIp; got != test.want {
			t.Errorf("%s = %q, want %q", test.ip, got, test.want)
		}
	}
	if got := page.Items[len(maskCases)].MaskedIp; got != "x" {
		t.Errorf("no IP = %q, want x", got)
	}

	var answer strings.Builder
	answer.WriteString(rec.Body.String())
	for name, values := range rec.Header() {
		answer.WriteString(name + " " + strings.Join(values, " ") + "\n")
	}
	text := strings.ToLower(answer.String() + f.log.String())
	for _, test := range maskCases {
		address := netip.MustParseAddr(test.ip)
		// "::" is part of every masked IPv6.
		if address == netip.IPv6Unspecified() {
			continue
		}
		for _, form := range []string{test.ip, address.String(), address.Unmap().String(), address.StringExpanded()} {
			if strings.Contains(text, strings.ToLower(form)) {
				t.Errorf("the answer or the log has %s", form)
			}
		}
	}
}

// AC-DSH-05: the full IP does not leave the database: the query returns the
// address of its network, without the hidden bits.
func TestQueryReturnsNoFullIP(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	id := f.link(t, owner, "Query01")
	f.insert(t, id,
		store.Event{At: start, IP: netip.MustParseAddr("203.0.113.7")},
		store.Event{At: start.Add(-time.Second), IP: netip.MustParseAddr("2001:db8:4f:1234:5678:9abc:def0:1234")},
		store.Event{At: start.Add(-2 * time.Second), IP: netip.MustParseAddr("198.51.100.9")},
		store.Event{At: start.Add(-3 * time.Second)})
	if _, err := f.db.Pool.Exec(t.Context(),
		"UPDATE access_events SET ip = '::ffff:198.51.100.9' WHERE ip = '198.51.100.9'"); err != nil {
		t.Fatal(err)
	}
	var link pgtype.UUID
	if err := link.Scan(id); err != nil {
		t.Fatal(err)
	}
	rows, err := db.New(f.db.Pool).ListVisits(t.Context(), db.ListVisitsParams{
		LinkID: link, BeforeAt: firstPage.at, BeforeID: pgtype.UUID{Bytes: firstPage.id, Valid: true}, MaxRows: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, row := range rows {
		got = append(got, row.MaskedNetwork)
	}
	want := []string{"203.0.113.0", "2001:db8:4f::", "::ffff:198.51.100.0", ""}
	if !slices.Equal(got, want) {
		t.Errorf("networks = %q, want %q", got, want)
	}
}

// AC-DSH-05: the writing of a network never takes more than what may be shown,
// whatever it is given, and its error does not quote it.
func TestMaskedIPOfAnAddress(t *testing.T) {
	t.Parallel()
	for network, want := range map[string]string{
		"": "x", "203.0.113.7": "203.0.113.x", "::ffff:203.0.113.7": "203.0.113.x",
		"2001:db8:4f:1::9": "2001:db8:4f::x",
	} {
		if got, err := maskedIP(network); err != nil || got != want {
			t.Errorf("%q = %q, %v, want %q", network, got, err, want)
		}
	}
	if _, err := maskedIP("203.0.113.999"); err == nil || strings.Contains(err.Error(), "203") {
		t.Errorf("error = %v", err)
	}
}
