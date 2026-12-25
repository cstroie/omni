// Package qcode looks up amateur Q-codes.
package qcode

import (
	"sort"
	"strings"

	"github.com/cstroie/aprs/internal/bot"
)

func init() { bot.Register(qcode{}) }

var codes = map[string]string{
	"QRA": "name of your station", "QRG": "exact frequency", "QRH": "frequency varies",
	"QRI": "tone of transmission", "QRK": "readability (1-5)", "QRL": "frequency busy?",
	"QRM": "man-made interference", "QRN": "static/natural noise", "QRO": "increase power",
	"QRP": "reduce power / low power", "QRQ": "send faster", "QRS": "send slower",
	"QRT": "stop sending / closing", "QRU": "nothing for you", "QRV": "ready",
	"QRX": "wait, stand by", "QRZ": "who is calling me?", "QSA": "signal strength (1-5)",
	"QSB": "signals fading", "QSD": "keying defective", "QSK": "break-in", "QSL": "acknowledge receipt",
	"QSO": "contact", "QSP": "relay message", "QST": "general call to all", "QSX": "listening on",
	"QSY": "change frequency", "QTC": "messages to send", "QTH": "location", "QTR": "exact time",
	"QRB": "distance between stations", "QRJ": "signals weak", "QSZ": "send each word twice",
	"QTX": "keep station open", "QNI": "net check-in", "QNC": "net message to all",
}

type qcode struct{}

func (qcode) Names() []string { return []string{"qcode", "q"} }
func (qcode) Help() string    { return "qcode <QXX>: Q-code meaning" }
func (qcode) Run(c *bot.Ctx) ([]string, error) {
	if len(c.Args) == 0 {
		keys := make([]string, 0, len(codes))
		for k := range codes {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return []string{"Q-codes: " + strings.Join(keys, " ")}, nil
	}
	var out []string
	for _, a := range c.Args {
		k := strings.TrimSuffix(strings.ToUpper(a), "?")
		if m, ok := codes[k]; ok {
			out = append(out, k+": "+m)
		} else {
			out = append(out, k+": unknown")
		}
	}
	return []string{strings.Join(out, "; ")}, nil
}
