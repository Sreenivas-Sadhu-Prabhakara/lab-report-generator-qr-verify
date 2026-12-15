package lab

import (
	"strings"
	"testing"
)

// band is a small builder so the tables below read as reference ranges rather
// than as struct literals.
func band(sex Sex, from, to int, low, high string, lowIncl, highIncl bool) Range {
	r := Range{Sex: sex, FromAgeDays: from, ToAgeDays: to, Source: "analyser insert, test fixture"}
	if low != "" {
		r.Low = Limit{Set: true, Value: MustParseDec(low), Inclusive: lowIncl}
	}
	if high != "" {
		r.High = Limit{Set: true, Value: MustParseDec(high), Inclusive: highIncl}
	}
	return r
}

func numericTest(code string, ranges ...Range) Test {
	t := Test{Code: code, Name: code, Unit: "u", Decimals: 1, Ranges: ranges}
	t.Normalise()
	return t
}

func adult(sex Sex) Patient {
	return Patient{Sex: sex, AgeDays: 30 * DaysPerYear, AgeKnown: true}
}

// TestEvaluateNoRangeConfiguredIsNeverNormal is the test this whole tool exists
// to pass. A lab that has not entered a reference range for a test must see
// that stated on the report. It must NOT see a blank flag column that reads as
// "within normal limits", because a reader cannot tell the two apart, and a
// result silently presented as normal is how a missed diagnosis happens.
func TestEvaluateNoRangeConfiguredIsNeverNormal(t *testing.T) {
	bare := numericTest("HB") // no ranges at all: exactly what ships

	for _, value := range []string{"13.5", "0", "-4", "999999"} {
		got := Evaluate(bare, value, adult(SexMale))

		if got.Outcome != OutcomeNoRange {
			t.Fatalf("value %s: outcome = %q, want %q", value, got.Outcome, OutcomeNoRange)
		}
		if got.Outcome == OutcomeNormal {
			t.Fatalf("value %s was reported normal against no range at all", value)
		}
		if got.Outcome.Flagged() {
			t.Fatalf("value %s was flagged %s against no range at all", value, got.Flag)
		}
		if got.RangeText != NoRangeText {
			t.Fatalf("value %s: range column = %q, want %q — a blank cell reads as normal", value, got.RangeText, NoRangeText)
		}
		if got.Why == "" {
			t.Fatalf("value %s: no explanation of why no range was applied", value)
		}
	}
}

// TestEvaluateNoBandMatchesIsNeverNormal covers the subtler half of the same
// rule: the test HAS ranges, but none of them covers this patient. That is
// still "no range configured" and still never a flag.
func TestEvaluateNoBandMatchesIsNeverNormal(t *testing.T) {
	// Paediatric bands only, no adult band.
	child := numericTest("ALP",
		band(SexAny, 0, 1*DaysPerYear, "80", "250", true, true),
		band(SexAny, 1*DaysPerYear, 15*DaysPerYear, "100", "320", true, true),
	)

	cases := []struct {
		name    string
		patient Patient
		want    Outcome
		expect  string
	}{
		{"an adult has no band in a paediatric-only catalog", adult(SexMale), OutcomeNoRange, "none of them covers"},
		{"an age nobody recorded cannot select an age band", Patient{Sex: SexMale}, OutcomeNoRange, "age was not recorded"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Evaluate(child, "150", c.patient)
			if got.Outcome != c.want {
				t.Fatalf("outcome = %q, want %q (why: %s)", got.Outcome, c.want, got.Why)
			}
			if got.RangeText != NoRangeText {
				t.Fatalf("range column = %q, want %q", got.RangeText, NoRangeText)
			}
			if !strings.Contains(got.Why, c.expect) {
				t.Errorf("why = %q, want it to mention %q", got.Why, c.expect)
			}
		})
	}
}

// TestEvaluateBoundariesInclusiveAndExclusive walks the limits one step at a
// time. A boundary is where a flag is right or wrong, and where "13.0 – 17.0"
// (inclusive, the usual lab convention) and "< 200" (exclusive, how a lipid
// target is written) must behave differently.
func TestEvaluateBoundariesInclusiveAndExclusive(t *testing.T) {
	inclusive := numericTest("INC", band(SexAny, 0, 0, "13.0", "17.0", true, true))
	exclusive := numericTest("EXC", band(SexAny, 0, 0, "13.0", "17.0", false, false))

	cases := []struct {
		value        string
		wantIncl     Outcome
		wantExcl     Outcome
		whatItProves string
	}{
		{"12.9", OutcomeLow, OutcomeLow, "below both"},
		{"12.99", OutcomeLow, OutcomeLow, "a hair below, exactly"},
		{"13.0", OutcomeNormal, OutcomeLow, "the lower limit itself"},
		{"13", OutcomeNormal, OutcomeLow, "the same number written without a decimal"},
		{"13.00", OutcomeNormal, OutcomeLow, "and with a trailing zero"},
		{"13.01", OutcomeNormal, OutcomeNormal, "a hair above the lower limit"},
		{"15.0", OutcomeNormal, OutcomeNormal, "the middle"},
		{"16.99", OutcomeNormal, OutcomeNormal, "a hair below the upper limit"},
		{"17.0", OutcomeNormal, OutcomeHigh, "the upper limit itself"},
		{"17", OutcomeNormal, OutcomeHigh, "the upper limit without a decimal"},
		{"17.01", OutcomeHigh, OutcomeHigh, "a hair above"},
		{"170", OutcomeHigh, OutcomeHigh, "a misplaced decimal point"},
	}

	for _, c := range cases {
		t.Run(c.value+" "+c.whatItProves, func(t *testing.T) {
			if got := Evaluate(inclusive, c.value, adult(SexMale)); got.Outcome != c.wantIncl {
				t.Errorf("inclusive limits: %s came out %q, want %q", c.value, got.Outcome, c.wantIncl)
			}
			if got := Evaluate(exclusive, c.value, adult(SexMale)); got.Outcome != c.wantExcl {
				t.Errorf("exclusive limits: %s came out %q, want %q", c.value, got.Outcome, c.wantExcl)
			}
		})
	}
}

// TestEvaluateOneSidedLimits covers ranges with only one end, which is how a
// lipid target or a tumour marker is written.
func TestEvaluateOneSidedLimits(t *testing.T) {
	upperOnly := numericTest("CHOL", band(SexAny, 0, 0, "", "200", false, false))
	lowerOnly := numericTest("HDL", band(SexAny, 0, 0, "40", "", true, false))

	cases := []struct {
		test  Test
		value string
		want  Outcome
		text  string
	}{
		{upperOnly, "199", OutcomeNormal, "< 200"},
		{upperOnly, "200", OutcomeHigh, "< 200"},
		{upperOnly, "0", OutcomeNormal, "< 200"},
		{upperOnly, "-5", OutcomeNormal, "< 200"},
		{lowerOnly, "40", OutcomeNormal, "≥ 40"},
		{lowerOnly, "39.9", OutcomeLow, "≥ 40"},
		{lowerOnly, "9000", OutcomeNormal, "≥ 40"},
	}
	for _, c := range cases {
		t.Run(c.test.Code+" "+c.value, func(t *testing.T) {
			got := Evaluate(c.test, c.value, adult(SexFemale))
			if got.Outcome != c.want {
				t.Errorf("outcome = %q, want %q", got.Outcome, c.want)
			}
			if got.RangeText != c.text {
				t.Errorf("range text = %q, want %q", got.RangeText, c.text)
			}
		})
	}
}

// TestEvaluateAgeBandsAreHalfOpen pins the band boundaries. Bands written as
// 0–1 year and 1–5 years must not overlap and must not leave a gap, so the
// lower edge is inclusive and the upper edge exclusive, and a child on their
// first birthday lands in the second band.
func TestEvaluateAgeBandsAreHalfOpen(t *testing.T) {
	test := numericTest("HB",
		band(SexAny, 0, 30, "14.0", "22.0", true, true),                         // first month
		band(SexAny, 30, 1*DaysPerYear, "10.0", "13.0", true, true),             // to one year
		band(SexAny, 1*DaysPerYear, 12*DaysPerYear, "11.0", "14.0", true, true), // one to twelve
	)

	cases := []struct {
		name    string
		ageDays int
		want    string
	}{
		{"a newborn on day nought", 0, "14.0 – 22.0"},
		{"day 29, still the first band", 29, "14.0 – 22.0"},
		{"day 30 is the start of the second band, not the end of the first", 30, "10.0 – 13.0"},
		{"the day before the first birthday", 1*DaysPerYear - 1, "10.0 – 13.0"},
		{"the first birthday itself moves to the next band", 1 * DaysPerYear, "11.0 – 14.0"},
		{"eleven years", 11 * DaysPerYear, "11.0 – 14.0"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Evaluate(test, "12.0", Patient{Sex: SexMale, AgeDays: c.ageDays, AgeKnown: true})
			if got.RangeText != c.want {
				t.Fatalf("age %d days selected %q, want %q (why: %s)", c.ageDays, got.RangeText, c.want, got.Why)
			}
		})
	}

	// Past the last band there is no range, not the nearest one.
	got := Evaluate(test, "12.0", Patient{Sex: SexMale, AgeDays: 12 * DaysPerYear, AgeKnown: true})
	if got.Outcome != OutcomeNoRange {
		t.Fatalf("a twelve-year-old fell through to %q, want %q", got.Outcome, OutcomeNoRange)
	}
}

// TestEvaluateNewbornIsNotAnUnrecordedAge is the off-by-one that matters most
// in paediatric work: a newborn is nought days old and an age nobody wrote down
// is also "nought" in a naive model. They must not be the same thing.
func TestEvaluateNewbornIsNotAnUnrecordedAge(t *testing.T) {
	test := numericTest("BILI", band(SexAny, 0, 30, "1.0", "12.0", true, true))

	newborn := Evaluate(test, "6.0", Patient{Sex: SexFemale, AgeDays: 0, AgeKnown: true})
	if newborn.Outcome != OutcomeNormal {
		t.Errorf("a newborn of nought days: outcome = %q, want %q (why: %s)", newborn.Outcome, OutcomeNormal, newborn.Why)
	}

	unrecorded := Evaluate(test, "6.0", Patient{Sex: SexFemale, AgeKnown: false})
	if unrecorded.Outcome != OutcomeNoRange {
		t.Errorf("an unrecorded age: outcome = %q, want %q", unrecorded.Outcome, OutcomeNoRange)
	}
}

// TestEvaluateSexBandSelection covers the one precedence rule in the engine and
// the two ways a sex band can fail to apply.
func TestEvaluateSexBandSelection(t *testing.T) {
	bothSexes := numericTest("HB",
		band(SexMale, 0, 0, "13.0", "17.0", true, true),
		band(SexFemale, 0, 0, "12.0", "15.0", true, true),
	)
	withFallback := numericTest("CREA",
		band(SexAny, 0, 0, "0.50", "1.40", true, true),
		band(SexFemale, 0, 0, "0.50", "1.10", true, true),
	)

	t.Run("a man is measured against the male band", func(t *testing.T) {
		got := Evaluate(bothSexes, "12.5", adult(SexMale))
		if got.Outcome != OutcomeLow || got.RangeText != "13.0 – 17.0" {
			t.Fatalf("outcome %q against %q, want low against 13.0 – 17.0", got.Outcome, got.RangeText)
		}
	})

	t.Run("the same value is normal for a woman", func(t *testing.T) {
		got := Evaluate(bothSexes, "12.5", adult(SexFemale))
		if got.Outcome != OutcomeNormal || got.RangeText != "12.0 – 15.0" {
			t.Fatalf("outcome %q against %q, want normal against 12.0 – 15.0", got.Outcome, got.RangeText)
		}
	})

	t.Run("a sex nobody recorded cannot select a sex band", func(t *testing.T) {
		got := Evaluate(bothSexes, "12.5", Patient{AgeDays: 30 * DaysPerYear, AgeKnown: true})
		if got.Outcome != OutcomeNoRange {
			t.Fatalf("outcome = %q, want %q", got.Outcome, OutcomeNoRange)
		}
		if !strings.Contains(got.Why, "sex was not recorded") {
			t.Errorf("why = %q, want it to name the missing sex", got.Why)
		}
	})

	t.Run("a band for the patient's own sex beats an any-sex band", func(t *testing.T) {
		got := Evaluate(withFallback, "1.25", adult(SexFemale))
		if got.Outcome != OutcomeHigh || got.RangeText != "0.50 – 1.10" {
			t.Fatalf("outcome %q against %q, want high against the female band", got.Outcome, got.RangeText)
		}
	})

	t.Run("a sex with no specific band falls back to the any-sex band", func(t *testing.T) {
		got := Evaluate(withFallback, "1.25", adult(SexMale))
		if got.Outcome != OutcomeNormal || got.RangeText != "0.50 – 1.40" {
			t.Fatalf("outcome %q against %q, want normal against the any-sex band", got.Outcome, got.RangeText)
		}
	})

	t.Run("an unrecorded sex still uses an any-sex band", func(t *testing.T) {
		got := Evaluate(withFallback, "1.25", Patient{AgeDays: 30 * DaysPerYear, AgeKnown: true})
		if got.Outcome != OutcomeNormal || got.RangeText != "0.50 – 1.40" {
			t.Fatalf("outcome %q against %q, want normal against the any-sex band", got.Outcome, got.RangeText)
		}
	})
}

// TestEvaluateOverlappingBandsRefuseToGuess covers a badly configured catalog.
// Two bands that both match is a mistake the lab must fix; picking one of them
// would hide it behind a flag that looks authoritative.
func TestEvaluateOverlappingBandsRefuseToGuess(t *testing.T) {
	// Validate() refuses this at the gate, so build it directly to prove the
	// engine is safe even against a hand-edited data file.
	overlapping := Test{Code: "K", Name: "Potassium", Unit: "mmol/L", Ranges: []Range{
		band(SexAny, 0, 20*DaysPerYear, "3.5", "5.1", true, true),
		band(SexAny, 10*DaysPerYear, 0, "3.6", "5.0", true, true),
	}}

	got := Evaluate(overlapping, "5.05", Patient{Sex: SexMale, AgeDays: 15 * DaysPerYear, AgeKnown: true})
	if got.Outcome != OutcomeRangeConflict {
		t.Fatalf("outcome = %q, want %q", got.Outcome, OutcomeRangeConflict)
	}
	if got.Outcome.Flagged() {
		t.Fatal("an ambiguous range produced a high or low flag")
	}
	if got.RangeText != NoRangeText {
		t.Errorf("range text = %q, want %q", got.RangeText, NoRangeText)
	}
	if !strings.Contains(got.Why, "ambiguous") {
		t.Errorf("why = %q, want it to say the range is ambiguous", got.Why)
	}

	// The same catalog is refused when it arrives through the front door.
	if err := overlapping.Validate(); err == nil {
		t.Fatal("Validate accepted two overlapping bands")
	}
}

// TestEvaluateNonNumericResults covers qualitative tests and numbers that will
// not parse. Neither is ever flagged high or low.
func TestEvaluateNonNumericResults(t *testing.T) {
	qualitative := Test{Code: "HIV", Name: "HIV antibody", Qualitative: true, Expected: "Non-reactive"}
	numeric := numericTest("GLU", band(SexAny, 0, 0, "70", "100", true, true))

	t.Run("a qualitative result is printed beside what was expected", func(t *testing.T) {
		got := Evaluate(qualitative, "Non-reactive", adult(SexMale))
		if got.Outcome != OutcomeNotNumeric {
			t.Fatalf("outcome = %q, want %q", got.Outcome, OutcomeNotNumeric)
		}
		if got.RangeText != "Non-reactive" {
			t.Errorf("range text = %q, want the expected value", got.RangeText)
		}
		if got.Flag != "" {
			t.Errorf("flag = %q, want none", got.Flag)
		}
	})

	for _, value := range []string{"negative", "< 0.01", "5,2", "trace", "nil", "", "1.2.3"} {
		t.Run("a numeric test given "+value, func(t *testing.T) {
			got := Evaluate(numeric, value, adult(SexMale))
			if got.Outcome != OutcomeNotNumeric {
				t.Fatalf("value %q: outcome = %q, want %q", value, got.Outcome, OutcomeNotNumeric)
			}
			if got.Outcome.Flagged() {
				t.Fatalf("value %q was flagged %s", value, got.Flag)
			}
			if got.RangeText != NoRangeText {
				t.Errorf("value %q: range text = %q, want %q", value, got.RangeText, NoRangeText)
			}
		})
	}
}

// TestEvaluateCarriesTheSourceThrough checks the provenance a pathologist needs
// to audit a flag reaches the finding.
func TestEvaluateCarriesTheSourceThrough(t *testing.T) {
	r := band(SexFemale, 18*DaysPerYear, 0, "12.0", "15.0", true, true)
	r.Source = "Sysmex XN-550 reagent insert, rev 2024-03"
	r.Note = "verified against 120 local donors"
	test := numericTest("HB", r)

	got := Evaluate(test, "11.0", adult(SexFemale))
	if got.Outcome != OutcomeLow {
		t.Fatalf("outcome = %q, want low", got.Outcome)
	}
	if got.RangeSource != r.Source {
		t.Errorf("source = %q, want %q", got.RangeSource, r.Source)
	}
	if !strings.Contains(got.RangeBand, "Female") || !strings.Contains(got.RangeBand, "18 years") {
		t.Errorf("band label = %q, want it to name the sex and age band", got.RangeBand)
	}
	if got.RangeNote != r.Note {
		t.Errorf("note = %q, want %q", got.RangeNote, r.Note)
	}
}

// TestSummariseCountsEveryOutcome makes sure nothing is dropped from the line
// the lab reads before signing.
func TestSummariseCountsEveryOutcome(t *testing.T) {
	configured := numericTest("A", band(SexAny, 0, 0, "1", "10", true, true))
	bare := numericTest("B")
	qualitative := Test{Code: "C", Qualitative: true, Expected: "Nil"}

	findings := []Finding{
		Evaluate(configured, "5", adult(SexMale)),   // normal
		Evaluate(configured, "0", adult(SexMale)),   // low
		Evaluate(configured, "500", adult(SexMale)), // high
		Evaluate(bare, "5", adult(SexMale)),         // no range
		Evaluate(qualitative, "Nil", adult(SexMale)),
	}
	got := Summarise(findings)
	want := Summary{Total: 5, Normal: 1, Low: 1, High: 1, NoRange: 1, NotNumber: 1}
	if got != want {
		t.Fatalf("summary = %+v, want %+v", got, want)
	}
}

// TestStarterCatalogShipsNoReferenceRange is a guard on the promise this
// repository makes. If anybody ever adds a plausible-looking interval to the
// starter catalog, this fails.
func TestStarterCatalogShipsNoReferenceRange(t *testing.T) {
	for _, test := range StarterTests() {
		if len(test.Ranges) != 0 {
			t.Errorf("starter test %s ships %d reference range(s); this repository must ship none, because a reference interval belongs to the lab's own method", test.Code, len(test.Ranges))
		}
		if test.Configured() {
			t.Errorf("starter test %s reports as configured", test.Code)
		}
	}

	// And every one of them reports as unconfigured rather than normal.
	for _, test := range StarterTests() {
		if test.Qualitative {
			continue
		}
		got := Evaluate(test, "1", adult(SexMale))
		if got.Outcome != OutcomeNoRange {
			t.Errorf("starter test %s evaluated to %q, want %q", test.Code, got.Outcome, OutcomeNoRange)
		}
	}
}

// TestRangeValidateRefusesNonsense covers the gate in front of the catalog.
func TestRangeValidateRefusesNonsense(t *testing.T) {
	cases := []struct {
		name string
		r    Range
		want string
	}{
		{"no limit at all", Range{Sex: SexAny, Source: "x"}, "needs a lower limit"},
		{"upside down", band(SexAny, 0, 0, "10", "1", true, true), "above the upper limit"},
		{"age band ends before it starts", band(SexAny, 100, 50, "1", "2", true, true), "ends before it starts"},
		{"negative age", Range{Sex: SexAny, FromAgeDays: -1, Source: "x", High: Limit{Set: true, Value: MustParseDec("1")}}, "before birth"},
		{"no source", Range{Sex: SexAny, High: Limit{Set: true, Value: MustParseDec("1")}}, "needs a source"},
		{"not a sex", Range{Sex: Sex("other"), Source: "x", High: Limit{Set: true, Value: MustParseDec("1")}}, "male, female or any"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := c.r.Validate()
			if err == nil {
				t.Fatalf("Validate accepted %+v", c.r)
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("error = %q, want it to mention %q", err, c.want)
			}
		})
	}

	if err := band(SexAny, 0, 0, "13.0", "17.0", true, true).Validate(); err != nil {
		t.Errorf("a sound band was refused: %v", err)
	}
}

// TestTestValidateRefusesOverlapAndMixedKinds covers the catalog-level checks.
func TestTestValidateRefusesOverlapAndMixedKinds(t *testing.T) {
	overlap := Test{Code: "X", Name: "X", Ranges: []Range{
		band(SexAny, 0, 0, "1", "2", true, true),
		band(SexMale, 0, 0, "1", "3", true, true),
	}}
	if err := overlap.Validate(); err == nil || !strings.Contains(err.Error(), "overlap") {
		t.Errorf("an any-sex band overlapping a male band was accepted: %v", err)
	}

	// Two bands for different sexes do not overlap each other.
	fine := Test{Code: "X", Name: "X", Ranges: []Range{
		band(SexMale, 0, 0, "1", "2", true, true),
		band(SexFemale, 0, 0, "1", "3", true, true),
	}}
	if err := fine.Validate(); err != nil {
		t.Errorf("male and female bands were refused as overlapping: %v", err)
	}

	mixed := Test{Code: "X", Name: "X", Qualitative: true, Ranges: []Range{band(SexAny, 0, 0, "1", "2", true, true)}}
	if err := mixed.Validate(); err == nil || !strings.Contains(err.Error(), "reported in words") {
		t.Errorf("a qualitative test with a numeric range was accepted: %v", err)
	}
}

// TestAgeTextReadsLikeAReport checks the age shown to the reader.
func TestAgeTextReadsLikeAReport(t *testing.T) {
	cases := []struct {
		days int
		want string
	}{
		{0, "0 days"},
		{1, "1 day"},
		{29, "29 days"},
		{30, "1 month"},
		{DaysPerYear, "1 year"},
		{DaysPerYear + 2*DaysPerMonth, "1 year 2 months"},
		{42 * DaysPerYear, "42 years"},
	}
	for _, c := range cases {
		got := Patient{AgeDays: c.days, AgeKnown: true}.AgeText()
		if got != c.want {
			t.Errorf("%d days reads as %q, want %q", c.days, got, c.want)
		}
	}
	if got := (Patient{}).AgeText(); got != "not recorded" {
		t.Errorf("an unrecorded age reads as %q", got)
	}
}
