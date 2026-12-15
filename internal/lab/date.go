package lab

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Date is a calendar day with no time and no zone, because every date on a lab
// report is a day written on a piece of paper. Comparing times parsed in
// different zones is the classic way to be a day out on a collection date.
type Date struct {
	Year  int        `json:"year"`
	Month time.Month `json:"month"`
	Day   int        `json:"day"`
}

// ISO is the only date format read or written: what <input type="date"> sends.
const ISO = "2006-01-02"

// NewDate normalises as it builds.
func NewDate(year int, month time.Month, day int) Date {
	t := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	return Date{Year: t.Year(), Month: t.Month(), Day: t.Day()}
}

// ParseDate reads YYYY-MM-DD and refuses a day that does not exist in its
// month. An empty string is the zero date, which means "not recorded".
func ParseDate(raw string) (Date, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return Date{}, nil
	}
	t, err := time.ParseInLocation(ISO, raw, time.UTC)
	if err != nil {
		return Date{}, fmt.Errorf("%q is not a date in YYYY-MM-DD form", raw)
	}
	// time.Parse normalises an impossible day rather than refusing it, so the
	// only reliable check is to format it back.
	if t.Format(ISO) != raw {
		return Date{}, fmt.Errorf("%q is not a real date", raw)
	}
	return Date{Year: t.Year(), Month: t.Month(), Day: t.Day()}, nil
}

// MustParseDate is for literals in this repository and in tests.
func MustParseDate(raw string) Date {
	d, err := ParseDate(raw)
	if err != nil {
		panic(err)
	}
	return d
}

// Zero reports a date nobody recorded.
func (d Date) Zero() bool { return d.Year == 0 && d.Month == 0 && d.Day == 0 }

func (d Date) time() time.Time {
	return time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC)
}

// String renders YYYY-MM-DD, or "" for a date never set.
func (d Date) String() string {
	if d.Zero() {
		return ""
	}
	return d.time().Format(ISO)
}

// Print renders the day the way a report prints it: 09 Mar 2026.
func (d Date) Print() string {
	if d.Zero() {
		return "not recorded"
	}
	return d.time().Format("02 Jan 2006")
}

// Before and After compare calendar days.
func (d Date) Before(o Date) bool { return d.time().Before(o.time()) }
func (d Date) After(o Date) bool  { return d.time().After(o.time()) }

// DaysBetween counts whole days from a to b, negative when b is earlier.
func DaysBetween(a, b Date) int {
	if a.Zero() || b.Zero() {
		return 0
	}
	return int(b.time().Sub(a.time()).Hours() / 24)
}

// Today is the day on this machine, in this machine's own zone: the lab's own
// day is the one that goes on the report.
func Today() Date {
	now := time.Now()
	return NewDate(now.Year(), now.Month(), now.Day())
}

// MarshalJSON writes the ISO string the interface expects.
func (d Date) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON accepts the ISO string, and the object form from a data file
// written by hand.
func (d *Date) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		parsed, err := ParseDate(s)
		if err != nil {
			return err
		}
		*d = parsed
		return nil
	}
	var shape struct {
		Year  int        `json:"year"`
		Month time.Month `json:"month"`
		Day   int        `json:"day"`
	}
	if err := json.Unmarshal(raw, &shape); err != nil {
		return fmt.Errorf("could not read a date from %s", string(raw))
	}
	if shape.Year == 0 && shape.Month == 0 && shape.Day == 0 {
		*d = Date{}
		return nil
	}
	*d = NewDate(shape.Year, shape.Month, shape.Day)
	return nil
}

// ParseClock reads an optional time of collection as HH:MM in 24-hour form.
// Empty is allowed: plenty of samples arrive with a date and no time.
func ParseClock(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	t, err := time.Parse("15:04", s)
	if err != nil {
		return "", fmt.Errorf("%q is not a time in HH:MM form", s)
	}
	return t.Format("15:04"), nil
}
