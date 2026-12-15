package lab

import (
	"fmt"
	"sort"
	"strings"
)

// Sex is the patient attribute a reference range can be banded on.
//
// "unknown" is a real state and not a synonym for "any": a sample that arrived
// without a sex on the form cannot be measured against a sex-specific range,
// and the engine says so rather than guessing.
type Sex string

const (
	SexUnknown Sex = ""
	SexMale    Sex = "male"
	SexFemale  Sex = "female"
	// SexAny is only ever used on a RANGE, never on a patient: it marks a
	// band the lab has decided applies whatever the patient's sex.
	SexAny Sex = "any"
)

// ParseSex reads the sex off a form.
func ParseSex(raw string) (Sex, error) {
	switch Sex(strings.ToLower(strings.TrimSpace(raw))) {
	case SexUnknown:
		return SexUnknown, nil
	case SexMale:
		return SexMale, nil
	case SexFemale:
		return SexFemale, nil
	case SexAny:
		return SexAny, nil
	}
	return SexUnknown, fmt.Errorf("%q is not male, female or blank", raw)
}

// Label is how a sex reads on a report.
func (s Sex) Label() string {
	switch s {
	case SexMale:
		return "Male"
	case SexFemale:
		return "Female"
	case SexAny:
		return "Any sex"
	}
	return "Not recorded"
}

// Limit is one end of a reference interval, with the lab's own decision about
// whether the boundary value itself is inside the interval.
//
// This matters and is routinely got wrong. A lab that writes its haemoglobin
// range as "13.0 – 17.0 g/dL" means a result of exactly 13.0 is normal: the
// limits are INCLUSIVE. A lipid panel that writes "desirable < 200 mg/dL"
// means 200 itself is already outside: that limit is EXCLUSIVE. Collapsing the
// two produces a wrong flag on exactly the patients sitting on the boundary,
// so the lab states which it means for each end, one end at a time.
type Limit struct {
	Set       bool `json:"set"`
	Value     Dec  `json:"value"`
	Inclusive bool `json:"inclusive"`
}

// Below reports whether v falls below this lower limit — that is, whether the
// limit makes v abnormally low. An unset limit never does.
func (l Limit) Below(v Dec) bool {
	if !l.Set {
		return false
	}
	c := v.Cmp(l.Value)
	if l.Inclusive {
		return c < 0 // the limit value itself is normal
	}
	return c <= 0 // the limit value itself is already low
}

// Above reports whether v rises above this upper limit.
func (l Limit) Above(v Dec) bool {
	if !l.Set {
		return false
	}
	c := v.Cmp(l.Value)
	if l.Inclusive {
		return c > 0
	}
	return c >= 0
}

// Range is one age/sex band of a reference interval, exactly as the lab has
// chosen to set it. Nothing in this repository fills Low, High or Source in:
// see the note on Test.
type Range struct {
	Sex Sex `json:"sex"`

	// FromAgeDays is the inclusive start of the age band and ToAgeDays the
	// exclusive end, so consecutive bands written as 0–1 year and 1–5 years
	// meet without overlapping and a child on their first birthday lands in
	// the second band. ToAgeDays of 0 means the band has no upper age.
	FromAgeDays int `json:"fromAgeDays"`
	ToAgeDays   int `json:"toAgeDays"`

	Low  Limit `json:"low"`
	High Limit `json:"high"`

	// Source is where the lab took this interval from — the analyser insert,
	// the kit insert, a published study, their own verified interval. It is
	// printed on the report beside the range.
	Source string `json:"source"`
	Note   string `json:"note"`
}

// CoversAge reports whether an age in days falls in this band.
func (r Range) CoversAge(ageDays int) bool {
	if ageDays < r.FromAgeDays {
		return false
	}
	if r.ToAgeDays == 0 {
		return true
	}
	return ageDays < r.ToAgeDays
}

// AllAges reports whether the band is open at both ends, the only kind of band
// that can be used for a patient whose age was not recorded.
func (r Range) AllAges() bool { return r.FromAgeDays == 0 && r.ToAgeDays == 0 }

// Text renders the interval the way it should be printed beside a result.
func (r Range) Text() string {
	switch {
	case r.Low.Set && r.High.Set:
		lo, hi := "", ""
		if !r.Low.Inclusive {
			lo = ">"
		}
		if !r.High.Inclusive {
			hi = "<"
		}
		if lo == "" && hi == "" {
			return r.Low.Value.String() + " – " + r.High.Value.String()
		}
		return strings.TrimSpace(lo+r.Low.Value.String()) + " – " + strings.TrimSpace(hi+r.High.Value.String())
	case r.Low.Set:
		if r.Low.Inclusive {
			return "≥ " + r.Low.Value.String()
		}
		return "> " + r.Low.Value.String()
	case r.High.Set:
		if r.High.Inclusive {
			return "≤ " + r.High.Value.String()
		}
		return "< " + r.High.Value.String()
	}
	return ""
}

// AgeBandText renders the band for printing, in the largest whole unit that
// describes it exactly.
func (r Range) AgeBandText() string {
	if r.AllAges() {
		return "all ages"
	}
	from := ageUnitText(r.FromAgeDays)
	if r.ToAgeDays == 0 {
		return from + " and over"
	}
	return from + " to under " + ageUnitText(r.ToAgeDays)
}

func ageUnitText(days int) string {
	switch {
	case days == 0:
		return "birth"
	case days%DaysPerYear == 0:
		return plural(days/DaysPerYear, "year")
	case days%DaysPerMonth == 0:
		return plural(days/DaysPerMonth, "month")
	}
	return plural(days, "day")
}

func plural(n int, unit string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", unit)
	}
	return fmt.Sprintf("%d %ss", n, unit)
}

// Validate refuses a band that cannot mean anything.
func (r Range) Validate() error {
	switch r.Sex {
	case SexAny, SexMale, SexFemale:
	default:
		return fmt.Errorf("a reference range applies to male, female or any sex, not %q", r.Sex)
	}
	if r.FromAgeDays < 0 || r.ToAgeDays < 0 {
		return fmt.Errorf("an age band cannot start or end before birth")
	}
	if r.ToAgeDays != 0 && r.ToAgeDays <= r.FromAgeDays {
		return fmt.Errorf("the age band %s ends before it starts", r.AgeBandText())
	}
	if !r.Low.Set && !r.High.Set {
		return fmt.Errorf("a reference range needs a lower limit, an upper limit, or both")
	}
	if r.Low.Set && r.High.Set && r.Low.Value.Cmp(r.High.Value) > 0 {
		return fmt.Errorf("the lower limit %s is above the upper limit %s", r.Low.Value, r.High.Value)
	}
	if strings.TrimSpace(r.Source) == "" {
		return fmt.Errorf("every reference range needs a source: name the analyser insert, kit insert or study it came from")
	}
	return nil
}

// Overlaps reports whether two bands of the same test could both match one
// patient, which is a configuration error the engine must not resolve by
// picking one.
func (r Range) Overlaps(o Range) bool {
	if r.Sex != o.Sex && r.Sex != SexAny && o.Sex != SexAny {
		return false
	}
	rTo, oTo := r.ToAgeDays, o.ToAgeDays
	if rTo == 0 {
		rTo = maxAgeDays
	}
	if oTo == 0 {
		oTo = maxAgeDays
	}
	return r.FromAgeDays < oTo && o.FromAgeDays < rTo
}

const (
	// DaysPerYear and DaysPerMonth are the conversions used when a lab types
	// an age band in years or months. They are deliberately the plain
	// conventional figures, applied the same way to the band and to the
	// patient's age, so a band of "1 to 5 years" and a patient of "3 years"
	// always agree with each other.
	DaysPerYear  = 365
	DaysPerMonth = 30

	maxAgeDays = 1 << 30
)

// Test is one analyte in the lab's own catalog.
//
// ## Why this ships with no reference ranges
//
// A reference interval is not a fact about human biology that a program can
// look up. It is a property of a particular measurement on a particular
// analyser with a particular reagent lot, verified against a particular local
// population — which is why two labs on the same street legitimately print
// different ranges for the same test, and why a range must be re-verified when
// the method changes. Shipping a plausible-looking table of ranges would
// therefore ship wrong high and low flags on real patients, and a wrong flag
// on a patient report is a safety defect, not a cosmetic one.
//
// So this repository contains no reference interval for any test. What it
// ships is the catalog shape, a starting list of test NAMES and UNITS (which
// are not clinical claims), and an engine that selects and applies the ranges
// THE LAB enters, with every range carrying the source the lab took it from. A
// test with no range configured reports as exactly that; it is never reported
// as normal.
type Test struct {
	Code     string `json:"code"`
	Name     string `json:"name"`
	Unit     string `json:"unit"`
	Group    string `json:"group"`
	Method   string `json:"method"`
	Decimals int    `json:"decimals"`

	// Ranges are the lab's own. Empty means no range is configured, which the
	// engine reports and never treats as normal.
	Ranges []Range `json:"ranges"`

	// Qualitative marks a test that is reported in words — "Negative",
	// "Nil seen", "Not detected" — rather than as a number. A qualitative
	// result is never flagged high or low; the expected value is printed
	// beside it for the reader to compare.
	Qualitative bool   `json:"qualitative"`
	Expected    string `json:"expected"`

	Note string `json:"note"`
}

// Validate checks one catalog entry.
func (t Test) Validate() error {
	if strings.TrimSpace(t.Code) == "" {
		return fmt.Errorf("a test needs a code")
	}
	if strings.TrimSpace(t.Name) == "" {
		return fmt.Errorf("test %s needs a name", t.Code)
	}
	if t.Decimals < 0 || t.Decimals > MaxScale {
		return fmt.Errorf("test %s: decimals must be between 0 and %d", t.Code, MaxScale)
	}
	if t.Qualitative && len(t.Ranges) > 0 {
		return fmt.Errorf("test %s is reported in words, so it cannot carry a numeric reference range", t.Code)
	}
	for i, r := range t.Ranges {
		if err := r.Validate(); err != nil {
			return fmt.Errorf("test %s, range %d: %w", t.Code, i+1, err)
		}
	}
	for i := range t.Ranges {
		for j := i + 1; j < len(t.Ranges); j++ {
			if t.Ranges[i].Overlaps(t.Ranges[j]) {
				return fmt.Errorf("test %s: the bands %q %s and %q %s overlap, so a patient could fall in both",
					t.Code,
					t.Ranges[i].Sex, t.Ranges[i].AgeBandText(),
					t.Ranges[j].Sex, t.Ranges[j].AgeBandText())
			}
		}
	}
	return nil
}

// Normalise tidies an entry as it arrives from the form or the data file.
func (t *Test) Normalise() {
	t.Code = strings.ToUpper(strings.TrimSpace(t.Code))
	t.Name = strings.TrimSpace(t.Name)
	t.Unit = strings.TrimSpace(t.Unit)
	t.Group = strings.TrimSpace(t.Group)
	t.Method = strings.TrimSpace(t.Method)
	if t.Ranges == nil {
		t.Ranges = []Range{}
	}
	for i := range t.Ranges {
		if t.Ranges[i].Sex == SexUnknown {
			t.Ranges[i].Sex = SexAny
		}
		t.Ranges[i].Source = strings.TrimSpace(t.Ranges[i].Source)
		t.Ranges[i].Note = strings.TrimSpace(t.Ranges[i].Note)
	}
	sort.SliceStable(t.Ranges, func(i, j int) bool {
		if t.Ranges[i].Sex != t.Ranges[j].Sex {
			return t.Ranges[i].Sex < t.Ranges[j].Sex
		}
		return t.Ranges[i].FromAgeDays < t.Ranges[j].FromAgeDays
	})
}

// Configured reports whether the lab has set any range for this test at all.
func (t Test) Configured() bool { return len(t.Ranges) > 0 }

// Panel is a named group of tests ordered the way the lab prints them.
type Panel struct {
	Code  string   `json:"code"`
	Name  string   `json:"name"`
	Tests []string `json:"tests"`
}

// Validate checks a panel points only at tests in the catalog.
func (p Panel) Validate(byCode map[string]Test) error {
	if strings.TrimSpace(p.Code) == "" {
		return fmt.Errorf("a panel needs a code")
	}
	if strings.TrimSpace(p.Name) == "" {
		return fmt.Errorf("panel %s needs a name", p.Code)
	}
	if len(p.Tests) == 0 {
		return fmt.Errorf("panel %s has no tests in it", p.Code)
	}
	for _, code := range p.Tests {
		if _, ok := byCode[strings.ToUpper(strings.TrimSpace(code))]; !ok {
			return fmt.Errorf("panel %s lists %q, which is not in the test catalog", p.Code, code)
		}
	}
	return nil
}

// StarterTests is a list of common test names, units and print precisions, so
// a lab does not start from an empty screen.
//
// Every entry deliberately carries NO reference range. A test name and its
// unit are matters of nomenclature; a reference interval is a clinical claim
// about this lab's own method, and this tool will not make one on the lab's
// behalf. Each of these arrives in the catalog as "no range configured" and
// stays that way until the lab enters its own, with its source.
func StarterTests() []Test {
	tests := []Test{
		{Code: "HB", Name: "Haemoglobin", Unit: "g/dL", Group: "Haematology", Decimals: 1},
		{Code: "RBC", Name: "Red blood cell count", Unit: "10^12/L", Group: "Haematology", Decimals: 2},
		{Code: "PCV", Name: "Packed cell volume (haematocrit)", Unit: "%", Group: "Haematology", Decimals: 1},
		{Code: "MCV", Name: "Mean corpuscular volume", Unit: "fL", Group: "Haematology", Decimals: 1},
		{Code: "MCH", Name: "Mean corpuscular haemoglobin", Unit: "pg", Group: "Haematology", Decimals: 1},
		{Code: "MCHC", Name: "Mean corpuscular haemoglobin concentration", Unit: "g/dL", Group: "Haematology", Decimals: 1},
		{Code: "RDW", Name: "Red cell distribution width", Unit: "%", Group: "Haematology", Decimals: 1},
		{Code: "WBC", Name: "Total leucocyte count", Unit: "10^9/L", Group: "Haematology", Decimals: 2},
		{Code: "NEUT", Name: "Neutrophils", Unit: "%", Group: "Haematology", Decimals: 0},
		{Code: "LYMPH", Name: "Lymphocytes", Unit: "%", Group: "Haematology", Decimals: 0},
		{Code: "EOS", Name: "Eosinophils", Unit: "%", Group: "Haematology", Decimals: 0},
		{Code: "MONO", Name: "Monocytes", Unit: "%", Group: "Haematology", Decimals: 0},
		{Code: "BASO", Name: "Basophils", Unit: "%", Group: "Haematology", Decimals: 0},
		{Code: "PLT", Name: "Platelet count", Unit: "10^9/L", Group: "Haematology", Decimals: 0},
		{Code: "ESR", Name: "Erythrocyte sedimentation rate", Unit: "mm/hr", Group: "Haematology", Decimals: 0},

		{Code: "GLUF", Name: "Glucose, fasting", Unit: "mg/dL", Group: "Biochemistry", Decimals: 0},
		{Code: "GLUPP", Name: "Glucose, post prandial", Unit: "mg/dL", Group: "Biochemistry", Decimals: 0},
		{Code: "HBA1C", Name: "Glycated haemoglobin (HbA1c)", Unit: "%", Group: "Biochemistry", Decimals: 1},
		{Code: "UREA", Name: "Blood urea", Unit: "mg/dL", Group: "Biochemistry", Decimals: 0},
		{Code: "CREA", Name: "Serum creatinine", Unit: "mg/dL", Group: "Biochemistry", Decimals: 2},
		{Code: "UA", Name: "Serum uric acid", Unit: "mg/dL", Group: "Biochemistry", Decimals: 1},
		{Code: "NA", Name: "Serum sodium", Unit: "mmol/L", Group: "Biochemistry", Decimals: 0},
		{Code: "K", Name: "Serum potassium", Unit: "mmol/L", Group: "Biochemistry", Decimals: 1},
		{Code: "CL", Name: "Serum chloride", Unit: "mmol/L", Group: "Biochemistry", Decimals: 0},
		{Code: "CA", Name: "Serum calcium", Unit: "mg/dL", Group: "Biochemistry", Decimals: 1},
		{Code: "TBIL", Name: "Total bilirubin", Unit: "mg/dL", Group: "Biochemistry", Decimals: 2},
		{Code: "DBIL", Name: "Direct bilirubin", Unit: "mg/dL", Group: "Biochemistry", Decimals: 2},
		{Code: "SGOT", Name: "Aspartate aminotransferase (SGOT/AST)", Unit: "U/L", Group: "Biochemistry", Decimals: 0},
		{Code: "SGPT", Name: "Alanine aminotransferase (SGPT/ALT)", Unit: "U/L", Group: "Biochemistry", Decimals: 0},
		{Code: "ALP", Name: "Alkaline phosphatase", Unit: "U/L", Group: "Biochemistry", Decimals: 0},
		{Code: "TP", Name: "Total protein", Unit: "g/dL", Group: "Biochemistry", Decimals: 1},
		{Code: "ALB", Name: "Serum albumin", Unit: "g/dL", Group: "Biochemistry", Decimals: 1},

		{Code: "CHOL", Name: "Total cholesterol", Unit: "mg/dL", Group: "Lipid profile", Decimals: 0},
		{Code: "TG", Name: "Triglycerides", Unit: "mg/dL", Group: "Lipid profile", Decimals: 0},
		{Code: "HDL", Name: "HDL cholesterol", Unit: "mg/dL", Group: "Lipid profile", Decimals: 0},
		{Code: "LDL", Name: "LDL cholesterol", Unit: "mg/dL", Group: "Lipid profile", Decimals: 0},

		{Code: "TSH", Name: "Thyroid stimulating hormone", Unit: "µIU/mL", Group: "Hormones", Decimals: 3},
		{Code: "T3", Name: "Total tri-iodothyronine (T3)", Unit: "ng/dL", Group: "Hormones", Decimals: 1},
		{Code: "T4", Name: "Total thyroxine (T4)", Unit: "µg/dL", Group: "Hormones", Decimals: 2},

		{Code: "URINE_ALB", Name: "Urine albumin", Unit: "", Group: "Urine routine", Qualitative: true, Expected: "Nil"},
		{Code: "URINE_SUG", Name: "Urine sugar", Unit: "", Group: "Urine routine", Qualitative: true, Expected: "Nil"},
		{Code: "URINE_PUS", Name: "Urine pus cells", Unit: "/hpf", Group: "Urine routine", Decimals: 0},
		{Code: "BLOODGRP", Name: "Blood group and Rh type", Unit: "", Group: "Serology", Qualitative: true, Expected: "Reported as found"},
		{Code: "WIDAL", Name: "Widal test", Unit: "", Group: "Serology", Qualitative: true, Expected: "Reported as titre"},
		{Code: "MP", Name: "Malaria parasite, smear", Unit: "", Group: "Serology", Qualitative: true, Expected: "Not detected"},
	}
	for i := range tests {
		tests[i].Normalise()
	}
	return tests
}

// StarterPanels group the starter tests the way a small lab prints them. The
// grouping is a convention of ordinary Indian and Philippine lab practice, not
// a requirement of any standard, and the lab edits it freely.
func StarterPanels() []Panel {
	return []Panel{
		{Code: "CBC", Name: "Complete blood count", Tests: []string{
			"HB", "RBC", "PCV", "MCV", "MCH", "MCHC", "RDW", "WBC", "NEUT", "LYMPH", "EOS", "MONO", "BASO", "PLT"}},
		{Code: "LFT", Name: "Liver function test", Tests: []string{
			"TBIL", "DBIL", "SGOT", "SGPT", "ALP", "TP", "ALB"}},
		{Code: "RFT", Name: "Renal function test", Tests: []string{
			"UREA", "CREA", "UA", "NA", "K", "CL", "CA"}},
		{Code: "LIPID", Name: "Lipid profile", Tests: []string{"CHOL", "TG", "HDL", "LDL"}},
		{Code: "THYROID", Name: "Thyroid profile", Tests: []string{"TSH", "T3", "T4"}},
		{Code: "SUGAR", Name: "Blood sugar", Tests: []string{"GLUF", "GLUPP", "HBA1C"}},
	}
}
