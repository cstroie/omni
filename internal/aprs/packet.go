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
	p := &Packet{Raw: line, Src: strings.ToUpper(src), Dst: parts[0], Path: parts[1:], Payload: payload}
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

// parsePosition decodes an uncompressed position "DDMM.mmN/DDDMM.mmE$comment".
// Compressed and Mic-E formats are handled elsewhere.
func (p *Packet) parsePosition(s string) {
	if len(s) < 19 {
		return
	}
	lat, err1 := parseLat(s[0:8])
	lon, err2 := parseLon(s[9:18])
	if err1 != nil || err2 != nil {
		return
	}
	p.Kind = KindPosition
	p.Lat, p.Lon = lat, lon
	p.SymTable, p.SymCode = s[8], s[18]
	p.Comment = s[19:]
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
