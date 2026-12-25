// Package aprs decodes and encodes the subset of APRS packets OMNI needs.
package aprs

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Kind is the decoded payload type.
type Kind int

const (
	KindOther Kind = iota
	KindMessage
	KindAck
	KindRej
	KindPosition
	KindStatus
	KindObject // objects and items: Lat/Lon set, ObjName names it
)

// Packet is a decoded TNC2-format APRS packet.
type Packet struct {
	Raw     string
	Src     string
	Dst     string
	Path    []string
	Payload string
	Kind    Kind

	// Messages, acks, rejs.
	Addressee string
	Text      string
	MsgID     string // our-side id of this message (or the id being acked)
	ReplyAck  string // reply-ack field ({MM}AA -> AA), may be empty
	HasReply  bool   // sender uses reply-ack format

	// Positions.
	Lat, Lon  float64
	SymTable  byte
	SymCode   byte
	Comment   string
	Messaging bool
	Speed     float64 // knots, Mic-E and compressed only; -1 if unknown
	Course    int     // degrees, 0 if unknown
	Alt       float64 // metres, valid if HasAlt
	HasAlt    bool
	ObjName   string // object/item name
	Alive     bool   // object/item is live (not killed)

	// Status.
	Status string
}

var (
	ErrFormat = errors.New("aprs: malformed packet")
)

// Parse decodes a TNC2 line "SRC>DST,PATH:payload". Third-party
// payloads ("}...") are unwrapped; Path then holds the outer path.
func Parse(line string) (*Packet, error) {
	line = strings.TrimRight(line, "\r\n")
	hdr, payload, ok := strings.Cut(line, ":")
	if !ok {
		return nil, ErrFormat
	}
	src, rest, ok := strings.Cut(hdr, ">")
	if !ok || src == "" || rest == "" {
		return nil, ErrFormat
	}
	parts := strings.Split(rest, ",")
	p := &Packet{Raw: line, Src: strings.ToUpper(src), Dst: parts[0], Path: parts[1:], Payload: payload, Speed: -1}
	if strings.HasPrefix(payload, "}") {
		inner, err := Parse(payload[1:])
		if err != nil {
			return nil, err
		}
		inner.Raw = line
		inner.Path = p.Path
		return inner, nil
	}
	if payload == "" {
		return p, nil
	}
	switch payload[0] {
	case ':':
		p.parseMessage()
	case '>':
		p.Kind = KindStatus
		p.Status = payload[1:]
	case '!', '=':
		p.Messaging = payload[0] == '='
		p.parsePosition(payload[1:])
	case '/', '@':
		p.Messaging = payload[0] == '@'
		if len(payload) > 8 {
			p.parsePosition(payload[8:])
		}
	case '`', '\'', 0x1c, 0x1d:
		p.parseMicE()
	case ';':
		p.parseObject()
	case ')':
		p.parseItem()
	}
	if p.Kind == KindPosition || p.Kind == KindObject {
		p.parseAltitude(payload[0] == '`' || payload[0] == '\'')
	}
	return p, nil
}

func (p *Packet) parseMessage() {
	pl := p.Payload
	if len(pl) < 11 || pl[10] != ':' {
		return
	}
	p.Addressee = strings.ToUpper(strings.TrimSpace(pl[1:10]))
	text := pl[11:]
	// Telemetry definitions and bulletins share this format; keep as message.
	lower := strings.ToLower(text)
	if (strings.HasPrefix(lower, "ack") || strings.HasPrefix(lower, "rej")) && len(text) > 3 && len(text) <= 3+11 && !strings.ContainsAny(text, " ") {
		id := text[3:]
		if i := strings.IndexByte(id, '}'); i >= 0 {
			p.ReplyAck = id[i+1:]
			id = id[:i]
		}
		if lower[:3] == "ack" {
			p.Kind = KindAck
		} else {
			p.Kind = KindRej
		}
		p.MsgID = id
		return
	}
	p.Kind = KindMessage
	if i := strings.LastIndexByte(text, '{'); i >= 0 {
		id := text[i+1:]
		text = text[:i]
		if j := strings.IndexByte(id, '}'); j >= 0 {
			p.HasReply = true
			p.ReplyAck = id[j+1:]
			id = id[:j]
		}
		if len(id) <= 5 {
			p.MsgID = id
		}
	}
	p.Text = strings.TrimRight(text, " ")
}

// parsePosition decodes an uncompressed "DDMM.mmN/DDDMM.mmE$comment" or
// compressed "/YYYYXXXX$csT" position.
func (p *Packet) parsePosition(s string) bool {
	if s == "" {
		return false
	}
	if c := s[0]; c != ' ' && (c < '0' || c > '9') {
		return p.parseCompressed(s)
	}
	if len(s) < 19 {
		return false
	}
	lat, err1 := parseLat(s[0:8])
	lon, err2 := parseLon(s[9:18])
	if err1 != nil || err2 != nil {
		return false
	}
	p.Kind = KindPosition
	p.Lat, p.Lon = lat, lon
	p.SymTable, p.SymCode = s[8], s[18]
	p.Comment = s[19:]
	return true
}

func base91(s string) (int, bool) {
	n := 0
	for i := 0; i < len(s); i++ {
		c := s[i]
		if c < 33 || c > 124 {
			return 0, false
		}
		n = n*91 + int(c-33)
	}
	return n, true
}

func validTable(c byte) bool {
	return c == '/' || c == '\\' || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'j')
}

func (p *Packet) parseCompressed(s string) bool {
	if len(s) < 13 || !validTable(s[0]) {
		return false
	}
	y, ok1 := base91(s[1:5])
	x, ok2 := base91(s[5:9])
	if !ok1 || !ok2 {
		return false
	}
	p.Kind = KindPosition
	p.Lat = 90 - float64(y)/380926
	p.Lon = -180 + float64(x)/190463
	p.SymTable, p.SymCode = s[0], s[9]
	if t := s[12] - 33; s[10] != ' ' && (t>>3)&3 != 2 && s[10] >= '!' && s[10] <= 'z' {
		c, sp := int(s[10]-33), int(s[11]-33)
		if c <= 89 {
			p.Course = c * 4
			p.Speed = math.Pow(1.08, float64(sp)) - 1
		}
	}
	p.Comment = s[13:]
	return true
}

// parseMicE decodes a Mic-E position; latitude is in the destination.
func (p *Packet) parseMicE() {
	dst, _, _ := strings.Cut(p.Dst, "-")
	info := p.Payload
	if len(dst) != 6 || len(info) < 9 {
		return
	}
	var dig [6]int
	var north, west, lon100 bool
	for i := 0; i < 6; i++ {
		c := dst[i]
		switch {
		case c >= '0' && c <= '9':
			dig[i] = int(c - '0')
		case c >= 'A' && c <= 'J':
			dig[i] = int(c - 'A')
		case c >= 'P' && c <= 'Y':
			dig[i] = int(c - 'P')
		case c == 'K' || c == 'L' || c == 'Z':
			dig[i] = 0 // ambiguity
		default:
			return
		}
		hi := (c >= 'P' && c <= 'Z')
		switch i {
		case 3:
			north = hi
		case 4:
			lon100 = hi
		case 5:
			west = hi
		}
	}
	lat := float64(dig[0]*10+dig[1]) + (float64(dig[2]*10+dig[3])+float64(dig[4]*10+dig[5])/100)/60
	if !north {
		lat = -lat
	}
	d := int(info[1]) - 28
	if lon100 {
		d += 100
	}
	if d >= 180 && d <= 189 {
		d -= 80
	} else if d >= 190 && d <= 199 {
		d -= 190
	}
	m := int(info[2]) - 28
	if m >= 60 {
		m -= 60
	}
	h := int(info[3]) - 28
	lon := float64(d) + (float64(m)+float64(h)/100)/60
	if west {
		lon = -lon
	}
	if lat > 90 || lat < -90 || lon > 180 || lon < -180 || d < 0 || m < 0 || h < 0 {
		return
	}
	sp, dc, se := int(info[4])-28, int(info[5])-28, int(info[6])-28
	speed := sp*10 + dc/10
	course := (dc%10)*100 + se
	if speed >= 800 {
		speed -= 800
	}
	if course >= 400 {
		course -= 400
	}
	p.Kind = KindPosition
	p.Lat, p.Lon = lat, lon
	p.Speed, p.Course = float64(speed), course
	p.SymCode, p.SymTable = info[7], info[8]
	p.Comment = info[9:]
	p.Messaging = true
}

// parseAltitude extracts "/A=nnnnnn" (feet) or the Mic-E "xxx}" base-91
// altitude (metres - 10000) from the comment and removes it.
func (p *Packet) parseAltitude(mice bool) {
	c := p.Comment
	if mice {
		if i := strings.IndexByte(c, '}'); i == 3 || i == 4 {
			if v, ok := base91(c[i-3 : i]); ok {
				p.Alt, p.HasAlt = float64(v-10000), true
				p.Comment = c[:i-3] + c[i+1:]
				if i == 4 {
					p.Comment = c[i+1:] // drop leading type byte too
				}
				return
			}
		}
	}
	if i := strings.Index(c, "/A="); i >= 0 && len(c) >= i+9 {
		ft := c[i+3 : i+9]
		if v, err := strconv.Atoi(strings.TrimPrefix(ft, "-")); err == nil {
			if ft[0] == '-' {
				v = -v
			}
			p.Alt, p.HasAlt = float64(v)*0.3048, true
			p.Comment = strings.TrimSpace(c[:i] + c[i+9:])
		}
	}
}

// parseObject decodes ";NAME_____*DDHHMMzPOSITION".
func (p *Packet) parseObject() {
	s := p.Payload
	if len(s) < 18 || (s[10] != '*' && s[10] != '_') {
		return
	}
	name, alive := strings.TrimRight(s[1:10], " "), s[10] == '*'
	if p.parsePosition(s[18:]) {
		p.Kind, p.ObjName, p.Alive = KindObject, name, alive
	}
}

// parseItem decodes ")NAME!POSITION" (name 3-9 chars, '!' live, '_' killed).
func (p *Packet) parseItem() {
	s := p.Payload[1:]
	i := strings.IndexAny(s, "!_")
	if i < 3 || i > 9 {
		return
	}
	if p.parsePosition(s[i+1:]) {
		p.Kind, p.ObjName, p.Alive = KindObject, s[:i], s[i] == '!'
	}
}

// ambiguous digits are given as spaces; treat as zero.
func num(s string) (float64, error) {
	return strconv.ParseFloat(strings.ReplaceAll(s, " ", "0"), 64)
}

func parseLat(s string) (float64, error) {
	if len(s) != 8 || s[4] != '.' {
		return 0, ErrFormat
	}
	d, err := num(s[0:2])
	if err != nil {
		return 0, err
	}
	m, err := num(s[2:7])
	if err != nil {
		return 0, err
	}
	v := d + m/60
	switch s[7] {
	case 'N', 'n':
	case 'S', 's':
		v = -v
	default:
		return 0, ErrFormat
	}
	if v > 90 || v < -90 {
		return 0, ErrFormat
	}
	return v, nil
}

func parseLon(s string) (float64, error) {
	if len(s) != 9 || s[5] != '.' {
		return 0, ErrFormat
	}
	d, err := num(s[0:3])
	if err != nil {
		return 0, err
	}
	m, err := num(s[3:8])
	if err != nil {
		return 0, err
	}
	v := d + m/60
	switch s[8] {
	case 'E', 'e':
	case 'W', 'w':
		v = -v
	default:
		return 0, ErrFormat
	}
	if v > 180 || v < -180 {
		return 0, ErrFormat
	}
	return v, nil
}

// FormatLat encodes latitude as "DDMM.mmN".
func FormatLat(v float64) string {
	h := byte('N')
	if v < 0 {
		h, v = 'S', -v
	}
	d := math.Floor(v)
	m := (v - d) * 60
	if math.Round(m*100) >= 6000 {
		d, m = d+1, 0
	}
	return fmt.Sprintf("%02d%05.2f%c", int(d), m, h)
}

// FormatLon encodes longitude as "DDDMM.mmE".
func FormatLon(v float64) string {
	h := byte('E')
	if v < 0 {
		h, v = 'W', -v
	}
	d := math.Floor(v)
	m := (v - d) * 60
	if math.Round(m*100) >= 6000 {
		d, m = d+1, 0
	}
	return fmt.Sprintf("%03d%05.2f%c", int(d), m, h)
}

// Header builds "SRC>DST,PATH".
func Header(src, dst string, path ...string) string {
	h := src + ">" + dst
	for _, p := range path {
		h += "," + p
	}
	return h
}

// Addressee pads a callsign to the 9-character message addressee field.
func Addressee(call string) string {
	call = strings.ToUpper(call)
	if len(call) > 9 {
		call = call[:9]
	}
	return fmt.Sprintf("%-9s", call)
}

// MessagePayload builds ":ADDRESSEE:text{id". Empty id means no ack requested.
func MessagePayload(to, text, id string) string {
	s := ":" + Addressee(to) + ":" + text
	if id != "" {
		s += "{" + id
	}
	return s
}

// AckPayload builds ":ADDRESSEE:ackID".
func AckPayload(to, id string) string { return ":" + Addressee(to) + ":ack" + id }

// RejPayload builds ":ADDRESSEE:rejID".
func RejPayload(to, id string) string { return ":" + Addressee(to) + ":rej" + id }

// PositionPayload builds an uncompressed position without timestamp.
func PositionPayload(lat, lon float64, table, code byte, comment string, messaging bool) string {
	t := byte('!')
	if messaging {
		t = '='
	}
	return string(t) + FormatLat(lat) + string(table) + FormatLon(lon) + string(code) + comment
}

// StatusPayload builds ">text".
func StatusPayload(text string) string { return ">" + text }

// Sanitize removes characters not allowed in message text ('|', '~', '{')
// and control characters.
func Sanitize(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '|' || r == '~' || r == '{':
			continue
		case r < 0x20 || r == 0x7f:
			b.WriteByte(' ')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// BaseCall strips the SSID: "YO6XXX-9" -> "YO6XXX".
func BaseCall(call string) string {
	c, _, _ := strings.Cut(strings.ToUpper(call), "-")
	return c
}

// Passcode computes the APRS-IS passcode for a callsign.
func Passcode(call string) int {
	c := BaseCall(call)
	h := 0x73e2
	for i := 0; i < len(c); i += 2 {
		h ^= int(c[i]) << 8
		if i+1 < len(c) {
			h ^= int(c[i+1])
		}
	}
	return h & 0x7fff
}

var fold = map[rune]string{
	'ă': "a", 'â': "a", 'î': "i", 'ș': "s", 'ş': "s", 'ț': "t", 'ţ': "t",
	'Ă': "A", 'Â': "A", 'Î': "I", 'Ș': "S", 'Ş': "S", 'Ț': "T", 'Ţ': "T",
	'á': "a", 'à': "a", 'ä': "a", 'å': "a", 'ã': "a", 'ą': "a", 'æ': "ae",
	'é': "e", 'è': "e", 'ê': "e", 'ë': "e", 'ę': "e", 'ě': "e",
	'í': "i", 'ì': "i", 'ï': "i", 'ó': "o", 'ò': "o", 'ô': "o", 'ö': "o", 'õ': "o", 'ø': "o", 'ő': "o",
	'ú': "u", 'ù': "u", 'û': "u", 'ü': "u", 'ű': "u", 'ů': "u",
	'ç': "c", 'č': "c", 'ć': "c", 'ñ': "n", 'ń': "n", 'ň': "n", 'ł': "l", 'ř': "r",
	'š': "s", 'ś': "s", 'ž': "z", 'ź': "z", 'ż': "z", 'ý': "y", 'ß': "ss", 'đ': "d", 'ğ': "g", 'ı': "i",
	'Á': "A", 'É': "E", 'Í': "I", 'Ó': "O", 'Ö': "O", 'Ú': "U", 'Ü': "U", 'Č': "C", 'Š': "S", 'Ž': "Z", 'Ł': "L",
	'°': "deg", '–': "-", '—': "-", '’': "'", '‘': "'", '“': "\"", '”': "\"", '…': "...",
}

// ASCII folds common accented letters to ASCII and drops other non-ASCII
// runes; many APRS radios display only ASCII.
func ASCII(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r < 0x80:
			b.WriteRune(r)
		case fold[r] != "":
			b.WriteString(fold[r])
		}
	}
	return b.String()
}
