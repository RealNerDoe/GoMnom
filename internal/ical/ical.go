// SPDX-License-Identifier: MPL-2.0

// Package ical writes iCalendar files (RFC 5545) with all-day events:
// CRLF line endings, lines folded at 75 octets without splitting UTF-8
// characters, and escaped TEXT values.
package ical

import (
	"strings"
	"time"
	"unicode/utf8"
)

// Event is an all-day event.
type Event struct {
	UID     string
	Day     time.Time // date only
	Summary string
	Stamp   time.Time // when the information was last changed
}

// Calendar is a set of events.
type Calendar struct {
	ProdID string
	Name   string
	Events []Event
}

// Escape escapes a TEXT value (RFC 5545, 3.3.11).
func Escape(s string) string {
	r := strings.NewReplacer(`\`, `\\`, ";", `\;`, ",", `\,`, "\r\n", `\n`, "\n", `\n`, "\r", `\n`)
	return r.Replace(s)
}

// fold splits a content line into lines of at most 75 octets; following
// lines start with a space (RFC 5545, 3.1).
func fold(line string) string {
	var b strings.Builder
	limit := 75
	for len(line) > limit {
		cut := limit
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		b.WriteString(line[:cut])
		b.WriteString("\r\n ")
		line = line[cut:]
		limit = 74 // the leading space counts
	}
	b.WriteString(line)
	b.WriteString("\r\n")
	return b.String()
}

// Bytes renders the calendar.
func (c Calendar) Bytes() []byte {
	var b strings.Builder
	w := func(line string) { b.WriteString(fold(line)) }
	w("BEGIN:VCALENDAR")
	w("VERSION:2.0")
	w("PRODID:" + c.ProdID)
	w("CALSCALE:GREGORIAN")
	w("METHOD:PUBLISH")
	if c.Name != "" {
		w("X-WR-CALNAME:" + Escape(c.Name))
	}
	for _, e := range c.Events {
		w("BEGIN:VEVENT")
		w("UID:" + e.UID)
		w("DTSTAMP:" + e.Stamp.UTC().Format("20060102T150405Z"))
		w("DTSTART;VALUE=DATE:" + e.Day.Format("20060102"))
		w("DTEND;VALUE=DATE:" + e.Day.AddDate(0, 0, 1).Format("20060102"))
		w("SUMMARY:" + Escape(e.Summary))
		w("TRANSP:TRANSPARENT")
		w("END:VEVENT")
	}
	w("END:VCALENDAR")
	return []byte(b.String())
}
