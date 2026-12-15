package lab

import (
	"strings"
	"testing"
)

// TestCatalogCSVRoundTrip checks a catalog survives the spreadsheet trip the
// lab will actually use to enter forty reference ranges.
func TestCatalogCSVRoundTrip(t *testing.T) {
	source := "Sysmex XN-550 insert rev 2024-03"
	original := []Test{
		{Code: "HB", Name: "Haemoglobin", Unit: "g/dL", Group: "Haematology", Method: "SLS", Decimals: 1, Ranges: []Range{
			{Sex: SexMale, FromAgeDays: 18 * DaysPerYear, Low: Limit{Set: true, Value: MustParseDec("13.0"), Inclusive: true}, High: Limit{Set: true, Value: MustParseDec("17.0"), Inclusive: true}, Source: source},
			{Sex: SexFemale, FromAgeDays: 18 * DaysPerYear, Low: Limit{Set: true, Value: MustParseDec("12.0"), Inclusive: true}, High: Limit{Set: true, Value: MustParseDec("15.0"), Inclusive: true}, Source: source},
			{Sex: SexAny, FromAgeDays: 0, ToAgeDays: 30, Low: Limit{Set: true, Value: MustParseDec("14.0"), Inclusive: true}, High: Limit{Set: true, Value: MustParseDec("22.0"), Inclusive: true}, Source: source, Note: "cord blood excluded"},
		}},
		{Code: "CHOL", Name: "Total cholesterol", Unit: "mg/dL", Decimals: 0, Ranges: []Range{
			{Sex: SexAny, High: Limit{Set: true, Value: MustParseDec("200"), Inclusive: false}, Source: "kit insert, 2025 lot"},
		}},
		{Code: "ESR", Name: "ESR", Unit: "mm/hr", Decimals: 0, Note: "range not yet verified"},
		{Code: "HIV", Name: "HIV antibody", Qualitative: true, Expected: "Non-reactive"},
	}
	for i := range original {
		original[i].Normalise()
	}

	var out strings.Builder
	if err := WriteCatalogCSV(&out, original); err != nil {
		t.Fatal(err)
	}

	back, warnings, err := ReadCatalogCSV(strings.NewReader(out.String()))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("a clean round trip produced warnings: %v", warnings)
	}
	if len(back) != len(original) {
		t.Fatalf("read back %d tests, want %d", len(back), len(original))
	}

	for i, want := range original {
		got := back[i]
		if got.Code != want.Code || got.Name != want.Name || got.Unit != want.Unit ||
			got.Decimals != want.Decimals || got.Qualitative != want.Qualitative || got.Expected != want.Expected {
			t.Errorf("%s came back as %+v", want.Code, got)
		}
		if len(got.Ranges) != len(want.Ranges) {
			t.Fatalf("%s came back with %d ranges, want %d", want.Code, len(got.Ranges), len(want.Ranges))
		}
		for j := range want.Ranges {
			if got.Ranges[j] != want.Ranges[j] {
				t.Errorf("%s band %d came back as %+v, want %+v", want.Code, j, got.Ranges[j], want.Ranges[j])
			}
		}
	}

	// ESR must come back with no range at all, not with an empty one.
	for _, test := range back {
		if test.Code == "ESR" && test.Configured() {
			t.Error("a test with no range came back configured")
		}
	}
}

// TestCatalogCSVKeepsTheInclusiveChoice is the safety-relevant half of the
// round trip: a lab that writes "< 200" must not get it back as "≤ 200".
func TestCatalogCSVKeepsTheInclusiveChoice(t *testing.T) {
	csv := "code,name,unit,sex,age_from,age_to,low,low_inclusive,high,high_inclusive,range_source\n" +
		"A,Exclusive both ends,u,any,0,0,1.0,no,9.0,no,insert\n" +
		"B,Inclusive both ends,u,any,0,0,1.0,yes,9.0,yes,insert\n" +
		"C,Blank means inclusive,u,any,0,0,1.0,,9.0,,insert\n"

	tests, warnings, err := ReadCatalogCSV(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Fatalf("warnings: %v", warnings)
	}

	want := map[string][2]bool{
		"A": {false, false},
		"B": {true, true},
		"C": {true, true},
	}
	for _, test := range tests {
		got := [2]bool{test.Ranges[0].Low.Inclusive, test.Ranges[0].High.Inclusive}
		if got != want[test.Code] {
			t.Errorf("%s: inclusivity = %v, want %v", test.Code, got, want[test.Code])
		}
	}

	// And the behaviour follows: 1.0 is low for A and normal for B.
	if got := Evaluate(tests[0], "1.0", adult(SexMale)); got.Outcome != OutcomeLow {
		t.Errorf("A at its exclusive lower limit = %q", got.Outcome)
	}
	if got := Evaluate(tests[1], "1.0", adult(SexMale)); got.Outcome != OutcomeNormal {
		t.Errorf("B at its inclusive lower limit = %q", got.Outcome)
	}
}

// TestCatalogCSVAgeUnits checks the age column a lab will actually type.
func TestCatalogCSVAgeUnits(t *testing.T) {
	cases := []struct {
		raw  string
		want int
	}{
		{"", 0},
		{"0", 0},
		{"30d", 30},
		{"45", 45},
		{"6m", 6 * DaysPerMonth},
		{"12y", 12 * DaysPerYear},
		{" 18Y ", 18 * DaysPerYear},
	}
	for _, c := range cases {
		got, err := ParseAge(c.raw)
		if err != nil {
			t.Errorf("%q: %v", c.raw, err)
			continue
		}
		if got != c.want {
			t.Errorf("%q = %d days, want %d", c.raw, got, c.want)
		}
	}
	for _, bad := range []string{"-1y", "abc", "1 year", "y"} {
		if _, err := ParseAge(bad); err == nil {
			t.Errorf("%q was accepted as an age", bad)
		}
	}
	// The export writes an age back in the unit it was typed in.
	for _, c := range []struct {
		days int
		want string
	}{
		{0, "0"}, {30, "1m"}, {45, "45d"}, {DaysPerYear, "1y"}, {18 * DaysPerYear, "18y"},
	} {
		if got := ageText(c.days); got != c.want {
			t.Errorf("%d days exports as %q, want %q", c.days, got, c.want)
		}
	}
}

// TestCatalogCSVWarnsRatherThanRefusing covers a spreadsheet with mistakes in
// it: the good rows must still land.
func TestCatalogCSVWarnsRatherThanRefusing(t *testing.T) {
	csv := "code,name,unit,decimals,sex,age_from,age_to,low,high,range_source\n" +
		"HB,Haemoglobin,g/dL,1,male,18y,,13.0,17.0,insert\n" +
		",Nameless,u,0,any,0,0,1,2,insert\n" +
		"BAD,Bad number,u,0,any,0,0,one,two,insert\n" +
		"UPSIDE,Upside down,u,0,any,0,0,10,1,insert\n" +
		"NOSRC,No source,u,0,any,0,0,1,2,\n" +
		"BADAGE,Bad age,u,0,any,xx,0,1,2,insert\n" +
		"DEC,Bad decimals,u,99,any,0,0,1,2,insert\n" +
		"\n" +
		"CHOL,Total cholesterol,mg/dL,0,any,0,0,,200,insert\n"

	tests, warnings, err := ReadCatalogCSV(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) < 5 {
		t.Errorf("only %d warnings for six bad rows: %v", len(warnings), warnings)
	}

	byCode := map[string]Test{}
	for _, test := range tests {
		byCode[test.Code] = test
	}
	if hb, ok := byCode["HB"]; !ok || len(hb.Ranges) != 1 {
		t.Errorf("the good row did not land: %+v", hb)
	}
	if chol, ok := byCode["CHOL"]; !ok || len(chol.Ranges) != 1 || chol.Ranges[0].Low.Set {
		t.Errorf("the upper-limit-only row did not land: %+v", chol)
	}
	if _, ok := byCode[""]; ok {
		t.Error("a row with no code produced a test")
	}
	for _, code := range []string{"BAD", "UPSIDE", "NOSRC", "BADAGE"} {
		test, ok := byCode[code]
		if !ok {
			t.Errorf("%s was dropped entirely; the test should land with no range", code)
			continue
		}
		if test.Configured() {
			t.Errorf("%s kept a range from a bad row", code)
		}
		if got := Evaluate(test, "5", adult(SexMale)); got.Outcome != OutcomeNoRange {
			t.Errorf("%s evaluated to %q, want %q", code, got.Outcome, OutcomeNoRange)
		}
	}
	if dec, ok := byCode["DEC"]; !ok || dec.Decimals != 0 {
		t.Errorf("DEC decimals = %d, want the 0 fallback", dec.Decimals)
	}
}

// TestCatalogCSVRefusesAFileThatIsNotOne covers the whole-file failures.
func TestCatalogCSVRefusesAFileThatIsNotOne(t *testing.T) {
	if _, _, err := ReadCatalogCSV(strings.NewReader("")); err == nil {
		t.Error("an empty file was accepted")
	}
	if _, _, err := ReadCatalogCSV(strings.NewReader("name,unit\nHB,g/dL\n")); err == nil {
		t.Error("a file with no code column was accepted")
	}
	// A byte-order mark from Excel must not hide the header.
	if _, _, err := ReadCatalogCSV(strings.NewReader("\ufeffcode,name\nHB,Haemoglobin\n")); err != nil {
		t.Errorf("a file with a byte-order mark was refused: %v", err)
	}
}

// TestOverlappingBandsImportAsNoRange: a spreadsheet with two bands that both
// match must not produce a test that flags from one of them.
func TestOverlappingBandsImportAsNoRange(t *testing.T) {
	csv := "code,name,unit,sex,age_from,age_to,low,high,range_source\n" +
		"K,Potassium,mmol/L,any,0,20y,3.5,5.1,insert\n" +
		"K,Potassium,mmol/L,any,10y,,3.6,5.0,insert\n"

	tests, warnings, err := ReadCatalogCSV(strings.NewReader(csv))
	if err != nil {
		t.Fatal(err)
	}
	if len(tests) != 1 {
		t.Fatalf("read %d tests", len(tests))
	}
	if tests[0].Configured() {
		t.Error("a test with overlapping bands imported with its ranges intact")
	}
	if len(warnings) == 0 || !strings.Contains(strings.Join(warnings, " "), "overlap") {
		t.Errorf("warnings = %v, want one naming the overlap", warnings)
	}
}

// TestReportsCSVIsTheDispatchRegister checks the day register export.
func TestReportsCSVIsTheDispatchRegister(t *testing.T) {
	r, key := testRegister(t)
	report, err := r.Issue(sampleDraft(), issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}

	var out strings.Builder
	if err := WriteReportsCSV(&out, r.Reports); err != nil {
		t.Fatal(err)
	}
	text := out.String()
	for _, want := range []string{"report_id", report.ID, "A Patient", "OP-1001", report.Digest()} {
		if !strings.Contains(text, want) {
			t.Errorf("the dispatch register does not contain %q", want)
		}
	}
	if strings.Contains(text, "11.2") {
		t.Error("the dispatch register carries result values; it should carry counts only")
	}
}
