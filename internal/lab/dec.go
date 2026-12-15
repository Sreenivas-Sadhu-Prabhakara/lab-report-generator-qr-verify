package lab

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// MaxScale is the most decimal places this tool will carry. Analysers report
// to five or six places at the extreme (a serum folate, a free T4); nothing in
// a clinical chemistry report needs more.
const MaxScale = 6

// Dec is an exact decimal: Units counted in 10^-Scale of a unit, so 13.5 g/dL
// is Units 135, Scale 1. Nothing here is ever a binary float.
//
// A reference range is a comparison against a boundary, and the boundary is
// where the interesting cases live: a haemoglobin of exactly 13.0 against a
// lower limit of 13.0 must come out normal, every time, on every machine. A
// float64 cannot promise that — 0.1+0.2 is famously not 0.3 — and a report
// that flags a patient low because of a rounding artefact is a safety defect,
// not a cosmetic one. So the value a lab types is kept as the digits they
// typed and compared as integers.
type Dec struct {
	Units int64
	Scale uint8
}

// pow10 is the scaling factor for a scale, up to MaxScale.
var pow10 = [MaxScale + 1]int64{1, 10, 100, 1000, 10000, 100000, 1000000}

// ParseDec reads a decimal the way a lab types it: "13.5", "0.004", "-2",
// "+7.25". A leading or trailing space is ignored. Anything else — a unit, a
// comma, a range, "<0.01" — is refused, because a result the tool cannot read
// as a number must not be silently treated as one.
func ParseDec(raw string) (Dec, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return Dec{}, errors.New("no number given")
	}
	neg := false
	switch s[0] {
	case '+':
		s = s[1:]
	case '-':
		neg = true
		s = s[1:]
	}
	intPart, fracPart, hasPoint := strings.Cut(s, ".")
	if hasPoint && fracPart == "" {
		return Dec{}, fmt.Errorf("%q ends in a decimal point", strings.TrimSpace(raw))
	}
	if intPart == "" && fracPart == "" {
		return Dec{}, fmt.Errorf("%q is not a number", strings.TrimSpace(raw))
	}
	if len(fracPart) > MaxScale {
		return Dec{}, fmt.Errorf("%q has more than %d decimal places", strings.TrimSpace(raw), MaxScale)
	}
	digits := intPart + fracPart
	if digits == "" {
		return Dec{}, fmt.Errorf("%q is not a number", strings.TrimSpace(raw))
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return Dec{}, fmt.Errorf("%q is not a number", strings.TrimSpace(raw))
		}
	}
	units, err := strconv.ParseInt(digits, 10, 64)
	if err != nil {
		return Dec{}, fmt.Errorf("%q is too large a number for this tool", strings.TrimSpace(raw))
	}
	if neg {
		units = -units
	}
	return Dec{Units: units, Scale: uint8(len(fracPart))}, nil
}

// MustParseDec is for literals in this repository and in tests, where a bad
// number is a bug rather than bad input.
func MustParseDec(raw string) Dec {
	d, err := ParseDec(raw)
	if err != nil {
		panic(err)
	}
	return d
}

// String prints the digits back, keeping the scale the value was typed with,
// so a potassium entered as "4.0" prints as 4.0 and not as 4.
func (d Dec) String() string {
	if d.Scale == 0 {
		return strconv.FormatInt(d.Units, 10)
	}
	units := d.Units
	sign := ""
	if units < 0 {
		sign = "-"
		units = -units
	}
	factor := pow10[d.Scale]
	return fmt.Sprintf("%s%d.%0*d", sign, units/factor, int(d.Scale), units%factor)
}

// Cmp compares two decimals exactly, returning -1, 0 or 1. The two are brought
// to a common scale first; where that would overflow an int64 the comparison
// falls back to comparing the printed forms digit by digit, which is slower and
// never reached by a real analyser value.
func (d Dec) Cmp(o Dec) int {
	if d.Scale == o.Scale {
		switch {
		case d.Units < o.Units:
			return -1
		case d.Units > o.Units:
			return 1
		}
		return 0
	}
	scale := d.Scale
	if o.Scale > scale {
		scale = o.Scale
	}
	a, aOK := d.rescale(scale)
	b, bOK := o.rescale(scale)
	if aOK && bOK {
		switch {
		case a < b:
			return -1
		case a > b:
			return 1
		}
		return 0
	}
	return cmpBig(d, o)
}

// rescale returns the value in units of 10^-scale, and false if that overflows.
func (d Dec) rescale(scale uint8) (int64, bool) {
	if scale < d.Scale {
		return 0, false
	}
	units := d.Units
	for i := d.Scale; i < scale; i++ {
		if units > (1<<62)/10 || units < -(1<<62)/10 {
			return 0, false
		}
		units *= 10
	}
	return units, true
}

// cmpBig compares two decimals too large to bring to a common scale in an
// int64, by sign, then by integer-part length, then digit by digit.
func cmpBig(a, b Dec) int {
	if a.Units < 0 && b.Units >= 0 {
		return -1
	}
	if a.Units >= 0 && b.Units < 0 {
		return 1
	}
	flip := 1
	if a.Units < 0 {
		flip = -1
	}
	ai, af := splitDigits(a)
	bi, bf := splitDigits(b)
	if len(ai) != len(bi) {
		if len(ai) < len(bi) {
			return -flip
		}
		return flip
	}
	if c := strings.Compare(ai, bi); c != 0 {
		return c * flip
	}
	for len(af) < len(bf) {
		af += "0"
	}
	for len(bf) < len(af) {
		bf += "0"
	}
	return strings.Compare(af, bf) * flip
}

func splitDigits(d Dec) (intPart, fracPart string) {
	s := d.String()
	s = strings.TrimPrefix(s, "-")
	intPart, fracPart, _ = strings.Cut(s, ".")
	return intPart, fracPart
}

// MarshalJSON writes the decimal as a JSON string of its digits. A number
// would be read back by every JSON parser in the world as a float64, which is
// precisely what this type exists to avoid.
func (d Dec) MarshalJSON() ([]byte, error) { return json.Marshal(d.String()) }

// UnmarshalJSON accepts the string form, and also a bare JSON number so that a
// data file hand-edited in a text editor still loads.
func (d *Dec) UnmarshalJSON(raw []byte) error {
	var s string
	if err := json.Unmarshal(raw, &s); err == nil {
		if strings.TrimSpace(s) == "" {
			*d = Dec{}
			return nil
		}
		parsed, err := ParseDec(s)
		if err != nil {
			return err
		}
		*d = parsed
		return nil
	}
	parsed, err := ParseDec(strings.TrimSpace(string(raw)))
	if err != nil {
		return fmt.Errorf("could not read a number from %s", string(raw))
	}
	*d = parsed
	return nil
}
