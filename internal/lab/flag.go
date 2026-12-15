package lab

import (
	"fmt"
	"strings"
)

// Outcome is what the engine concluded about one result. There are six
// outcomes and none of them is a default: in particular there is no outcome
// that means "nothing was configured so we called it normal".
type Outcome string

const (
	// OutcomeNormal — a range was selected and the value is inside it.
	OutcomeNormal Outcome = "normal"
	// OutcomeLow / OutcomeHigh — a range was selected and the value is outside it.
	OutcomeLow  Outcome = "low"
	OutcomeHigh Outcome = "high"
	// OutcomeNoRange — no band of this test matches this patient, or the
	// test has no bands at all. The result is printed with the range column
	// reading "no range configured" and NO flag.
	OutcomeNoRange Outcome = "no-range-configured"
	// OutcomeRangeConflict — more than one band matches this patient after
	// sex precedence, which is a catalog error. The engine refuses to pick
	// one and names the conflict.
	OutcomeRangeConflict Outcome = "range-conflict"
	// OutcomeNotNumeric — the result is words, not a number: either a
	// qualitative test, or a numeric test whose result could not be read as a
	// number. Never flagged high or low.
	OutcomeNotNumeric Outcome = "not-numeric"
)

// Flagged reports whether this outcome puts a high or low marker on the report.
func (o Outcome) Flagged() bool { return o == OutcomeLow || o == OutcomeHigh }

// Label is the short word printed in the flag column.
func (o Outcome) Label() string {
	switch o {
	case OutcomeNormal:
		return ""
	case OutcomeLow:
		return "LOW"
	case OutcomeHigh:
		return "HIGH"
	case OutcomeNoRange:
		return "—"
	case OutcomeRangeConflict:
		return "CHECK CATALOG"
	case OutcomeNotNumeric:
		return ""
	}
	return string(o)
}

// Patient is only what the engine needs to choose a band. The report carries
// the rest.
type Patient struct {
	Sex Sex `json:"sex"`

	// AgeDays is the patient's age at collection, in days, and AgeKnown
	// distinguishes a newborn of nought days from an age nobody recorded.
	// They are entirely different for range selection: a newborn has the most
	// specific bands of all, and an unrecorded age has none.
	AgeDays  int  `json:"ageDays"`
	AgeKnown bool `json:"ageKnown"`
}

// AgeText prints the age the way a report does.
func (p Patient) AgeText() string {
	if !p.AgeKnown {
		return "not recorded"
	}
	switch {
	case p.AgeDays >= DaysPerYear:
		years := p.AgeDays / DaysPerYear
		months := (p.AgeDays % DaysPerYear) / DaysPerMonth
		if months == 0 {
			return plural(years, "year")
		}
		return plural(years, "year") + " " + plural(months, "month")
	case p.AgeDays >= DaysPerMonth:
		return plural(p.AgeDays/DaysPerMonth, "month")
	}
	return plural(p.AgeDays, "day")
}

// AgeDaysFrom converts an age typed as years, months and days.
func AgeDaysFrom(years, months, days int) int {
	return years*DaysPerYear + months*DaysPerMonth + days
}

// Finding is the engine's verdict on one result: what was measured, what it was
// measured against, and why.
type Finding struct {
	TestCode string `json:"testCode"`
	TestName string `json:"testName"`
	Unit     string `json:"unit"`
	Method   string `json:"method"`

	// Value is the result as the lab typed it, kept verbatim so the report
	// prints what was entered.
	Value string `json:"value"`

	Outcome Outcome `json:"outcome"`
	Flag    string  `json:"flag"`

	// RangeText is what goes in the reference-range column, which is
	// "no range configured" when there is none — never an empty cell that a
	// reader could mistake for "within normal limits".
	RangeText   string `json:"rangeText"`
	RangeSource string `json:"rangeSource"`
	RangeBand   string `json:"rangeBand"`
	RangeNote   string `json:"rangeNote"`

	// Why states in words how the band was chosen or why none was, so the
	// pathologist signing the report can audit the flag rather than trust it.
	Why string `json:"why"`
}

// NoRangeText is the exact words printed where a reference range would go when
// the lab has not configured one. It is a constant because the whole safety
// argument of this tool rests on this cell never being blank.
const NoRangeText = "no range configured"

// Evaluate applies the lab's own reference ranges to one result.
//
// The selection rules, in order, and every one of them is covered by a table
// test in flag_test.go:
//
//  1. A result that is not a number is never flagged. A qualitative test is
//     reported as entered beside the expected value; a numeric test whose
//     result will not parse is reported as entered and marked not numeric.
//  2. Candidate bands are those whose age band contains the patient's age and
//     whose sex is the patient's sex or "any". Age bands are half-open —
//     from inclusive, to exclusive — so consecutive bands never overlap.
//  3. If the patient's age was not recorded, only bands open at both ends can
//     be candidates: an age nobody wrote down cannot select an age band.
//  4. If the patient's sex was not recorded, only "any" bands can be
//     candidates: a sex nobody wrote down cannot select a sex band.
//  5. A band for the patient's own sex beats an "any" band. This is the one
//     place precedence applies, and it applies before conflict detection.
//  6. No candidate band → "no range configured". Never normal.
//  7. More than one candidate band after precedence → "range conflict", which
//     names both bands. Never a guess.
//  8. Exactly one band → the value is compared against each end, honouring
//     the lab's inclusive or exclusive choice at that end. Low is checked
//     before high, and a band can only report one of them because Validate
//     refuses a band whose lower limit is above its upper.
func Evaluate(test Test, value string, patient Patient) Finding {
	f := Finding{
		TestCode: test.Code,
		TestName: test.Name,
		Unit:     test.Unit,
		Method:   test.Method,
		Value:    strings.TrimSpace(value),
		Outcome:  OutcomeNoRange,
	}

	if test.Qualitative {
		f.Outcome = OutcomeNotNumeric
		f.RangeText = strings.TrimSpace(test.Expected)
		if f.RangeText == "" {
			f.RangeText = NoRangeText
		}
		f.Why = "reported in words, not as a number, so it is never flagged high or low"
		f.Flag = f.Outcome.Label()
		return f
	}

	measured, err := ParseDec(f.Value)
	if err != nil {
		f.Outcome = OutcomeNotNumeric
		f.RangeText = NoRangeText
		f.Why = fmt.Sprintf("the result %q could not be read as a number, so no comparison was made", f.Value)
		f.Flag = f.Outcome.Label()
		return f
	}

	band, why, ok := selectRange(test, patient)
	if !ok {
		if why == "" {
			why = "this test has no reference range configured in the catalog"
		}
		f.Outcome = OutcomeNoRange
		if strings.HasPrefix(why, "conflict:") {
			f.Outcome = OutcomeRangeConflict
			why = strings.TrimSpace(strings.TrimPrefix(why, "conflict:"))
		}
		f.RangeText = NoRangeText
		f.Why = why
		f.Flag = f.Outcome.Label()
		return f
	}

	f.RangeText = band.Text()
	f.RangeSource = band.Source
	f.RangeBand = bandLabel(band)
	f.RangeNote = band.Note
	switch {
	case band.Low.Below(measured):
		f.Outcome = OutcomeLow
	case band.High.Above(measured):
		f.Outcome = OutcomeHigh
	default:
		f.Outcome = OutcomeNormal
	}
	f.Why = why + ", giving " + f.RangeText + " " + test.Unit
	f.Why = strings.TrimSpace(f.Why)
	f.Flag = f.Outcome.Label()
	return f
}

func bandLabel(r Range) string {
	return strings.TrimSpace(r.Sex.Label() + ", " + r.AgeBandText())
}

// selectRange implements rules 2 to 7. The string it returns is the reason,
// prefixed "conflict:" when the failure is an overlapping catalog rather than
// a missing one.
func selectRange(test Test, patient Patient) (Range, string, bool) {
	if len(test.Ranges) == 0 {
		return Range{}, "this test has no reference range configured in the catalog", false
	}

	var candidates []Range
	for _, r := range test.Ranges {
		if !patient.AgeKnown && !r.AllAges() {
			continue
		}
		if patient.AgeKnown && !r.CoversAge(patient.AgeDays) {
			continue
		}
		switch r.Sex {
		case SexAny:
			// applies whatever the patient's sex, including an unrecorded one
		case patient.Sex:
			// a band for this patient's own sex
		default:
			continue
		}
		candidates = append(candidates, r)
	}

	if len(candidates) == 0 {
		return Range{}, noCandidateReason(test, patient), false
	}

	// Rule 5: a band for the patient's own sex beats an "any" band.
	if patient.Sex == SexMale || patient.Sex == SexFemale {
		var specific []Range
		for _, r := range candidates {
			if r.Sex == patient.Sex {
				specific = append(specific, r)
			}
		}
		if len(specific) > 0 {
			candidates = specific
		}
	}

	if len(candidates) > 1 {
		return Range{}, fmt.Sprintf("conflict: %d reference bands of %s match this patient — %s and %s — so the range is ambiguous and no flag was applied",
			len(candidates), test.Code, bandLabel(candidates[0]), bandLabel(candidates[1])), false
	}

	band := candidates[0]
	return band, fmt.Sprintf("matched the %s band", bandLabel(band)), true
}

// noCandidateReason explains a miss in the terms the person at the keyboard can
// act on, because "no range configured" on a test that plainly has ranges is
// otherwise baffling.
func noCandidateReason(test Test, patient Patient) string {
	if !patient.AgeKnown {
		for _, r := range test.Ranges {
			if !r.AllAges() {
				return fmt.Sprintf("%s has age-banded reference ranges but this patient's age was not recorded, so no band could be selected", test.Code)
			}
		}
	}
	if patient.Sex == SexUnknown {
		for _, r := range test.Ranges {
			if r.Sex != SexAny {
				return fmt.Sprintf("%s has sex-specific reference ranges but this patient's sex was not recorded, so no band could be selected", test.Code)
			}
		}
	}
	return fmt.Sprintf("%s has reference ranges, but none of them covers a %s patient aged %s",
		test.Code, strings.ToLower(patient.Sex.Label()), patient.AgeText())
}

// Summary counts the findings on a report, for the line the lab reads before
// signing it.
type Summary struct {
	Total     int `json:"total"`
	Normal    int `json:"normal"`
	Low       int `json:"low"`
	High      int `json:"high"`
	NoRange   int `json:"noRange"`
	Conflicts int `json:"conflicts"`
	NotNumber int `json:"notNumeric"`
}

// Summarise counts a set of findings.
func Summarise(findings []Finding) Summary {
	s := Summary{Total: len(findings)}
	for _, f := range findings {
		switch f.Outcome {
		case OutcomeNormal:
			s.Normal++
		case OutcomeLow:
			s.Low++
		case OutcomeHigh:
			s.High++
		case OutcomeNoRange:
			s.NoRange++
		case OutcomeRangeConflict:
			s.Conflicts++
		case OutcomeNotNumeric:
			s.NotNumber++
		}
	}
	return s
}
