// SPDX-License-Identifier: MPL-2.0

package ical

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// validate checks the RFC 5545 rules this package promises.
func validate(t *testing.T, raw string) []string {
	t.Helper()
	if !strings.HasSuffix(raw, "\r\n") || strings.Contains(strings.ReplaceAll(raw, "\r\n", ""), "\n") {
		t.Fatal("lines must end with CRLF only")
	}
	physical := strings.Split(strings.TrimSuffix(raw, "\r\n"), "\r\n")
	var logical []string
	for _, l := range physical {
		if len(l) > 75 {
			t.Fatalf("line longer than 75 octets: %q", l)
		}
		if !utf8.ValidString(l) {
			t.Fatalf("folding split a character: %q", l)
		}
		if strings.HasPrefix(l, " ") {
			logical[len(logical)-1] += l[1:]
			continue
		}
		logical = append(logical, l)
	}
	depth := 0
	for _, l := range logical {
		switch {
		case strings.HasPrefix(l, "BEGIN:"):
			depth++
		case strings.HasPrefix(l, "END:"):
			depth--
		}
	}
	if depth != 0 || logical[0] != "BEGIN:VCALENDAR" || logical[len(logical)-1] != "END:VCALENDAR" {
		t.Fatalf("unbalanced: %v", logical)
	}
	for _, need := range []string{"VERSION:2.0", "PRODID:"} {
		if !strings.Contains(raw, need) {
			t.Fatalf("missing %s", need)
		}
	}
	return logical
}

func TestCalendar(t *testing.T) {
	long := strings.Repeat("Kürbis-Kokos-Suppe mit Ingwer, Limette; und Chili ", 4)
	c := Calendar{ProdID: "-//GoMnom//Plan//DE", Name: "GoMnom", Events: []Event{
		{UID: "a@gomnom", Day: time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC), Summary: long, Stamp: time.Date(2026, 12, 9, 14, 0, 0, 0, time.FixedZone("CET", 3600))},
		{UID: "b@gomnom", Day: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC), Summary: "Dal\nmit Reis\\"},
	}}
	lines := validate(t, string(c.Bytes()))
	joined := strings.Join(lines, "\n")
	for _, want := range []string{
		"DTSTART;VALUE=DATE:20261231", "DTEND;VALUE=DATE:20270101", "DTSTAMP:20261209T130000Z",
		"SUMMARY:" + strings.ReplaceAll(strings.ReplaceAll(long, ",", `\,`), ";", `\;`),
		`SUMMARY:Dal\nmit Reis\\`, "UID:b@gomnom",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("missing %q in\n%s", want, joined)
		}
	}
}

func FuzzFold(f *testing.F) {
	for _, s := range []string{"", "a", strings.Repeat("ä", 80), strings.Repeat("🍲", 40)} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if !utf8.ValidString(s) {
			return
		}
		out := fold("SUMMARY:" + Escape(s))
		var unfolded strings.Builder
		for i, l := range strings.Split(strings.TrimSuffix(out, "\r\n"), "\r\n") {
			if len(l) > 75 || !utf8.ValidString(l) {
				t.Fatalf("bad line %q", l)
			}
			if i > 0 {
				l = l[1:]
			}
			unfolded.WriteString(l)
		}
		if unfolded.String() != "SUMMARY:"+Escape(s) {
			t.Fatal("unfolding does not restore the line")
		}
	})
}
