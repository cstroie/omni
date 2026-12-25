package aprs

import (
	"math"
	"testing"
)

func TestParseMessage(t *testing.T) {
	p, err := Parse("YO6XXX-9>APDR16,TCPIP*,qAC,T2ROMANIA::OMNI     :wx brasov{42")
	if err != nil {
		t.Fatal(err)
	}
	if p.Kind != KindMessage || p.Src != "YO6XXX-9" || p.Addressee != "OMNI" || p.Text != "wx brasov" || p.MsgID != "42" {
		t.Errorf("%+v", p)
	}
	if len(p.Path) != 3 || p.Dst != "APDR16" {
		t.Errorf("path %v", p.Path)
	}
}

func TestParseReplyAck(t *testing.T) {
	p, _ := Parse("A>B::OMNI     :help{AB}CD")
	if p.MsgID != "AB" || p.ReplyAck != "CD" || !p.HasReply || p.Text != "help" {
		t.Errorf("%+v", p)
	}
	p, _ = Parse("A>B::OMNI     :help{AB}")
	if p.MsgID != "AB" || p.ReplyAck != "" || !p.HasReply {
		t.Errorf("%+v", p)
	}
}

func TestParseNoID(t *testing.T) {
	p, _ := Parse("A>B::OMNI     :ping")
	if p.Kind != KindMessage || p.MsgID != "" || p.Text != "ping" {
		t.Errorf("%+v", p)
	}
}

func TestParseAck(t *testing.T) {
	p, _ := Parse("A>B::OMNI     :ack12")
	if p.Kind != KindAck || p.MsgID != "12" {
		t.Errorf("%+v", p)
	}
	p, _ = Parse("A>B::OMNI     :rej7")
	if p.Kind != KindRej || p.MsgID != "7" {
		t.Errorf("%+v", p)
	}
	p, _ = Parse("A>B::OMNI     :ack12}34")
	if p.Kind != KindAck || p.MsgID != "12" || p.ReplyAck != "34" {
		t.Errorf("%+v", p)
	}
	// "acknowledge me" is a message, not an ack.
	p, _ = Parse("A>B::OMNI     :ack me")
	if p.Kind != KindMessage {
		t.Errorf("%+v", p)
	}
}

func TestParseThirdParty(t *testing.T) {
	p, err := Parse("IGATE>APRS,TCPIP*:}YO6XXX>APRS,TCPIP,IGATE*::OMNI     :ping{1")
	if err != nil {
		t.Fatal(err)
	}
	if p.Src != "YO6XXX" || p.Kind != KindMessage || p.MsgID != "1" {
		t.Errorf("%+v", p)
	}
}

func TestParsePosition(t *testing.T) {
	p, _ := Parse("YO6XXX>APRS:=4539.12N/02535.65E-Brasov")
	if p.Kind != KindPosition || !p.Messaging || p.SymTable != '/' || p.SymCode != '-' || p.Comment != "Brasov" {
		t.Fatalf("%+v", p)
	}
	if math.Abs(p.Lat-45.652) > 1e-3 || math.Abs(p.Lon-25.594166) > 1e-3 {
		t.Errorf("%v %v", p.Lat, p.Lon)
	}
	p, _ = Parse("X>APRS:@092345z4903.50S/07201.75W>")
	if p.Kind != KindPosition || p.Lat > -49 || p.Lon > -72 {
		t.Errorf("%+v", p)
	}
}

func TestParseBad(t *testing.T) {
	for _, s := range []string{"", "nocolon", ">B:x", "A:x"} {
		if _, err := Parse(s); err == nil {
			t.Errorf("%q: expected error", s)
		}
	}
}

func TestFormat(t *testing.T) {
	if s := FormatLat(45.652); s != "4539.12N" {
		t.Error(s)
	}
	if s := FormatLon(-72.029166); s != "07201.75W" {
		t.Error(s)
	}
	if s := FormatLat(10.99999); s != "1100.00N" {
		t.Error(s)
	}
	if s := MessagePayload("yo6xxx-9", "hi", "A1"); s != ":YO6XXX-9 :hi{A1" {
		t.Error(s)
	}
	if s := AckPayload("YO6XXX", "1"); s != ":YO6XXX   :ack1" {
		t.Error(s)
	}
}

func TestPasscode(t *testing.T) {
	// Well-known reference values.
	if n := Passcode("N0CALL"); n != 13023 {
		t.Errorf("N0CALL: %d", n)
	}
	if Passcode("n0call-9") != Passcode("N0CALL") {
		t.Error("ssid/case")
	}
}

func TestSanitize(t *testing.T) {
	if s := Sanitize("a|b~c{d\ne"); s != "abcd e" {
		t.Error(s)
	}
}
