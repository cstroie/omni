// Package when parses date words in commands: today, tomorrow, tonight,
// weekday names and day offsets (1d..7d).
package when

import (
	"strings"
	"time"
)

// When is a requested day relative to today.
type When struct {
	Days  int  // 0 = today ... 7
	Night bool // "tonight": evening of Days into next morning
	Set   bool // a date word was given
}

var weekdays = map[string]time.Weekday{
	"sunday": time.Sunday, "sun": time.Sunday,
	"monday": time.Monday, "mon": time.Monday,
	"tuesday": time.Tuesday, "tue": time.Tuesday, "tues": time.Tuesday,
	"wednesday": time.Wednesday, "wed": time.Wednesday,
	"thursday": time.Thursday, "thu": time.Thursday, "thur": time.Thursday, "thurs": time.Thursday,
	"friday": time.Friday, "fri": time.Friday,
	"saturday": time.Saturday, "sat": time.Saturday,
}

// Word parses a single date word.
func Word(w string, now time.Time) (When, bool) {
	w = strings.ToLower(strings.TrimSpace(w))
	switch w {
	case "today", "tod", "now":
		return When{Days: 0, Set: true}, true
	case "tomorrow", "tmrw", "tmr", "tom":
		return When{Days: 1, Set: true}, true
	case "tonight", "tonite":
		return When{Days: 0, Night: true, Set: true}, true
	}
	if wd, ok := weekdays[w]; ok {
		d := (int(wd) - int(now.Weekday()) + 7) % 7
		return When{Days: d, Set: true}, true
	}
	if len(w) == 2 && w[1] == 'd' && w[0] >= '0' && w[0] <= '7' {
		return When{Days: int(w[0] - '0'), Set: true}, true
	}
	return When{}, false
}

// Extract removes the first date word from args (searching from the end,
// where users usually put it) and returns it with the remaining args.
func Extract(args []string, now time.Time) (When, []string) {
	for i := len(args) - 1; i >= 0; i-- {
		if w, ok := Word(args[i], now); ok {
			rest := append(append([]string{}, args[:i]...), args[i+1:]...)
			return w, rest
		}
	}
	return When{}, args
}

// Date returns the UTC calendar day selected by w.
func (w When) Date(now time.Time) time.Time {
	d := now.UTC().AddDate(0, 0, w.Days)
	return time.Date(d.Year(), d.Month(), d.Day(), 0, 0, 0, 0, time.UTC)
}

// Label names the day: "today", "tonight", "tomorrow" or "Fri 27".
func (w When) Label(now time.Time) string {
	switch {
	case w.Night && w.Days == 0:
		return "tonight"
	case w.Days == 0:
		return "today"
	case w.Days == 1 && !w.Night:
		return "tomorrow"
	}
	return w.Date(now).Format("Mon 02")
}
