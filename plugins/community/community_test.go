package community

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/cstroie/omni/internal/bottest"
)

const pos = ">APRS:=4539.12N/02535.65E-"

func TestStoreAndForward(t *testing.T) {
	b := bottest.New(t, "[bot]\nowner = YO6OWN\n", http.NotFoundHandler())
	out := bottest.Capture(b)
	var watched []string
	b.OnWatch = func(c string) { watched = append(watched, c) }

	if got := bottest.Ask(b, "YO6AAA", "msg yo6bbb-7 see you on 2m tonight"); !strings.Contains(got, "Stored for YO6BBB-7") {
		t.Fatal(got)
	}
	if len(watched) != 1 || watched[0] != "YO6BBB-7" {
		t.Errorf("watched %v", watched)
	}
	if got := bottest.Ask(b, "YO6AAA", "msg yo6aaa x"); !strings.Contains(got, "that is you") {
		t.Error(got)
	}
	for i := 0; i < 4; i++ {
		bottest.Ask(b, "YO6AAA", "msg YO6BBB-7 n")
	}
	if got := bottest.Ask(b, "YO6AAA", "msg YO6BBB-7 sixth"); !strings.Contains(got, "already has 5") {
		t.Error(got)
	}
	// Another SSID is a different recipient: nothing delivered.
	bottest.Heard(t, b, "YO6BBB-9"+pos)
	if m, _ := out.Take(); len(m) != 0 {
		t.Errorf("delivered to wrong ssid: %v", m)
	}
	// Recipient heard: 5 messages plus 5 notices.
	bottest.Heard(t, b, "YO6BBB-7"+pos)
	m := out.Wait(10)
	if len(m) != 10 || !strings.HasPrefix(m[0], "YO6BBB-7: YO6AAA <1m ago: see you on 2m tonight") ||
		!strings.HasPrefix(m[1], "YO6AAA: Delivered to YO6BBB-7: see you on 2m tonight") {
		t.Errorf("%q", m)
	}
	out.Take()
	bottest.Heard(t, b, "YO6BBB-7"+pos)
	if m := out.Wait(1); len(m) != 0 {
		t.Errorf("redelivered %v", m)
	}
	// Recently heard recipient: sent at once.
	if got := bottest.Ask(b, "YO6AAA", "tell YO6BBB-7 hi"); !strings.Contains(got, "sending now") {
		t.Error(got)
	}
	out.Wait(2)
	out.Take()
	// Expiry.
	bottest.Ask(b, "YO6AAA", "msg YO6CCC old")
	expire(b, time.Now().Add(8*24*time.Hour))
	if w := Waiting(b); len(w) != 0 {
		t.Errorf("not expired: %v", w)
	}
	// seen
	if got := bottest.Ask(b, "YO6AAA", "seen yo6bbb-7"); !strings.Contains(got, "YO6BBB-7 seen <1m ago at KN25tp (heard)") {
		t.Error(got)
	}
}

func TestGroupsAndBulletins(t *testing.T) {
	b := bottest.New(t, "[bot]\nowner = YO6OWN\n", http.NotFoundHandler())
	out := bottest.Capture(b)
	for _, c := range []string{"YO6AAA", "YO6BBB-9", "YO6CCC"} {
		if got := bottest.Ask(b, c, "join brasov"); !strings.Contains(got, "Joined BRASOV") {
			t.Fatal(got)
		}
	}
	if got := bottest.Ask(b, "YO6AAA", "join BRASOV"); !strings.Contains(got, "Already in BRASOV (3 members)") {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6AAA", "join x"); !strings.Contains(got, "usage") {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6ZZZ", "cq brasov hello"); !strings.Contains(got, "join BRASOV first") {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6AAA", "cq brasov qrv 145.500"); got != "Sent to 2 member(s) of BRASOV" {
		t.Error(got)
	}
	m, _ := out.Take()
	if len(m) != 2 || m[0] != "YO6BBB-9: YO6AAA@BRASOV: qrv 145.500" {
		t.Errorf("%q", m)
	}
	if got := bottest.Ask(b, "YO6AAA", "groups"); got != "Your groups: BRASOV(3)" {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6AAA", "groups brasov"); got != "BRASOV: YO6AAA YO6BBB-9 YO6CCC" {
		t.Error(got)
	}
	bottest.Ask(b, "YO6AAA", "leave brasov")
	if got := bottest.Ask(b, "YO6AAA", "groups"); !strings.Contains(got, "no group") {
		t.Error(got)
	}
	// Bulletins: admin only, repeated.
	if got := bottest.Ask(b, "YO6AAA", "bln test"); !strings.Contains(got, "admins only") {
		t.Error(got)
	}
	if got := bottest.Ask(b, "YO6OWN-9", "bln 3 Net tonight 20:00 on 145.500"); !strings.Contains(got, "BLN3 sent") {
		t.Error(got)
	}
	_, raw := out.Take()
	if len(raw) != 1 || raw[0] != ":BLN3     :Net tonight 20:00 on 145.500" {
		t.Errorf("%q", raw)
	}
	now := time.Now()
	for i := 1; i <= 4; i++ {
		repeatBulletins(b, now.Add(time.Duration(i)*21*time.Minute))
	}
	if _, raw := out.Take(); len(raw) != 2 {
		t.Errorf("repeats %d, want 2", len(raw))
	}
}

func TestTextKeepsUnitsWord(t *testing.T) {
	b := bottest.New(t, "", http.NotFoundHandler())
	out := bottest.Capture(b)
	bottest.Ask(b, "YO6AAA", "msg YO6BBB we use metric")
	bottest.Heard(t, b, "YO6BBB"+pos)
	if m := out.Wait(1); len(m) == 0 || !strings.HasSuffix(m[0], "we use metric") {
		t.Errorf("%q", m)
	}
}

func TestStatusSections(t *testing.T) {
	b := bottest.New(t, "[bot]\nowner = YO6OWN\n", http.NotFoundHandler())
	bottest.Ask(b, "YO6AAA", "join NETRO")
	bottest.Ask(b, "YO6BBB-9", "join NETRO")
	bottest.Ask(b, "YO6AAA", "msg YO6CCC-7 private words")
	secs := map[string]string{}
	for _, s := range b.StatusSections() {
		var rows []string
		for _, r := range s.Rows {
			rows = append(rows, strings.Join(r, ","))
		}
		secs[s.Title] = strings.Join(rows, ";")
	}
	if g := secs["Groups"]; !strings.HasPrefix(g, "NETRO,2,") {
		t.Errorf("groups %q", g)
	}
	if m := secs["Store and forward"]; !strings.HasPrefix(m, "YO6CCC-7,YO6AAA,0m,") || strings.Contains(m, "private") {
		t.Errorf("saf %q", m)
	}
}
