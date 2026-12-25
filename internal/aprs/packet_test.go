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

func near(a, b float64) bool { return math.Abs(a-b) < 1e-3 }

func TestParseCompressed(t *testing.T) {
	// APRS 1.01 spec example.
	p, _ := Parse("X>APRS:!/5L!!<*e7>7P[")
	if p.Kind != KindPosition || !near(p.Lat, 49.5) || !near(p.Lon, -72.75) {
		t.Fatalf("%+v", p)
	}
	if p.Course != 88 || math.Abs(p.Speed-36.2) > 0.1 || p.SymCode != '>' {
		t.Errorf("cs %d %.1f", p.Course, p.Speed)
	}
}

func TestParseMicE(t *testing.T) {
	p, _ := Parse("YO6XXX-9>453Y12,WIDE1-1,qAR,YO6IGT:`5?]\x1e\x1eO>/Hello")
	if p.Kind != KindPosition {
		t.Fatalf("%+v", p)
	}
	if !near(p.Lat, 45+39.12/60) || !near(p.Lon, 25+35.65/60) {
		t.Errorf("pos %v %v", p.Lat, p.Lon)
	}
	if p.Speed != 20 || p.Course != 251 || p.SymTable != '/' || p.SymCode != '>' || p.Comment != "Hello" {
		t.Errorf("%+v", p)
	}
	// West, south, +100 offset: 33°25.64'S 112°07.74'W.
	// dest: 3 3 2 5(south '5') 6->'V'(offset) 4->'T'(west)
	p, _ = Parse("X>3325VT:`" + string(rune(12+28)) + string(rune(7+28)) + string(rune(74+28)) + "\x1c\x1c\x1c>/")
	if p.Kind != KindPosition || !near(p.Lat, -(33+25.64/60)) || !near(p.Lon, -(112+7.74/60)) {
		t.Errorf("%v %v", p.Lat, p.Lon)
	}
	if _, err := Parse("X>BADDST:`5?]\x1c\x1c\x1c>/"); err != nil {
		t.Error(err)
	}
}

func TestParseObjectItem(t *testing.T) {
	p, _ := Parse("X>APRS:;LEADER   *092345z4903.50N/07201.75W>088/036")
	if p.Kind != KindObject || p.ObjName != "LEADER" || !p.Alive || !near(p.Lat, 49.0583) {
		t.Errorf("%+v", p)
	}
	p, _ = Parse("X>APRS:)AID #2!4903.50N/07201.75WA")
	if p.Kind != KindObject || p.ObjName != "AID #2" || !p.Alive {
		t.Errorf("%+v", p)
	}
	p, _ = Parse("X>APRS:;LEADER   _092345z4903.50N/07201.75W>")
	if p.Alive {
		t.Error("killed")
	}
}

func TestAltitude(t *testing.T) {
	p, _ := Parse("X>APRS:=4539.12N/02535.65E-/A=001000 hello")
	if !p.HasAlt || math.Abs(p.Alt-304.8) > 0.1 || p.Comment != "hello" {
		t.Errorf("%+v", p)
	}
	// Mic-E altitude 10000+600 m = base91 "\"4." ... computed below.
	v := 10600
	enc := string([]byte{byte(v/8281 + 33), byte(v/91%91 + 33), byte(v%91 + 33)})
	p, _ = Parse("X>453Y12:`5?]\x1c\x1c\x1c>/" + enc + "}rest")
	if !p.HasAlt || p.Alt != 600 || p.Comment != "rest" {
		t.Errorf("mic-e alt %+v", p)
	}
	p, _ = Parse("X>APRS:=4539.12N/02535.65E-plain")
	if p.HasAlt {
		t.Error("no alt")
	}
}
