package lab

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
)

// The catalog goes in and out as a spreadsheet, because a lab setting up its
// reference ranges is typing forty to a hundred intervals off its analyser
// inserts, and nobody does that one web form at a time.
//
// One row is one reference band. A test with no bands configured is one row
// with the range columns empty, which is how it comes out of an export and how
// it goes back in.

var catalogHeader = []string{
	"code", "name", "unit", "group", "method", "decimals", "qualitative", "expected",
	"sex", "age_from", "age_to", "low", "low_inclusive", "high", "high_inclusive",
	"range_source", "range_note", "test_note",
}

// WriteCatalogCSV exports the catalog.
func WriteCatalogCSV(w io.Writer, tests []Test) error {
	out := csv.NewWriter(w)
	if err := out.Write(catalogHeader); err != nil {
		return err
	}
	for _, t := range tests {
		base := []string{
			t.Code, t.Name, t.Unit, t.Group, t.Method, strconv.Itoa(t.Decimals),
			yesNo(t.Qualitative), t.Expected,
		}
		if len(t.Ranges) == 0 {
			if err := out.Write(append(append([]string{}, base...),
				"", "", "", "", "", "", "", "", "", t.Note)); err != nil {
				return err
			}
			continue
		}
		for _, r := range t.Ranges {
			row := append(append([]string{}, base...),
				string(r.Sex),
				ageText(r.FromAgeDays),
				ageText(r.ToAgeDays),
				limitValue(r.Low), yesNo(r.Low.Inclusive),
				limitValue(r.High), yesNo(r.High.Inclusive),
				r.Source, r.Note, t.Note,
			)
			if err := out.Write(row); err != nil {
				return err
			}
		}
	}
	out.Flush()
	return out.Error()
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func limitValue(l Limit) string {
	if !l.Set {
		return ""
	}
	return l.Value.String()
}

// ageText writes an age in days back as the largest exact unit, so a band the
// lab typed as "12y" comes back as "12y" and not as "4380d".
func ageText(days int) string {
	switch {
	case days == 0:
		return "0"
	case days%DaysPerYear == 0:
		return strconv.Itoa(days/DaysPerYear) + "y"
	case days%DaysPerMonth == 0:
		return strconv.Itoa(days/DaysPerMonth) + "m"
	}
	return strconv.Itoa(days) + "d"
}

// ParseAge reads an age band edge written as a bare number of days, or with a
// unit: 0, 30d, 6m, 12y. An empty string is 0, which at the lower edge means
// birth and at the upper edge means no limit.
func ParseAge(raw string) (int, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return 0, nil
	}
	unit := DaysPerYear
	switch {
	case strings.HasSuffix(s, "y"):
		s, unit = strings.TrimSuffix(s, "y"), DaysPerYear
	case strings.HasSuffix(s, "m"):
		s, unit = strings.TrimSuffix(s, "m"), DaysPerMonth
	case strings.HasSuffix(s, "d"):
		s, unit = strings.TrimSuffix(s, "d"), 1
	default:
		unit = 1 // a bare number is days
	}
	n, err := strconv.Atoi(strings.TrimSpace(s))
	if err != nil || n < 0 {
		return 0, fmt.Errorf("%q is not an age: write it as 0, 30d, 6m or 12y", raw)
	}
	return n * unit, nil
}

// ReadCatalogCSV imports a catalog, returning the tests and a warning for
// every row it had to skip. A bad row is a warning naming the line, never a
// refused file — a lab with one typo in row 40 should not have to start again.
func ReadCatalogCSV(r io.Reader) ([]Test, []string, error) {
	in := csv.NewReader(r)
	in.FieldsPerRecord = -1
	in.TrimLeadingSpace = true

	rows, err := in.ReadAll()
	if err != nil {
		return nil, nil, fmt.Errorf("could not read the file as CSV: %w", err)
	}
	if len(rows) == 0 {
		return nil, nil, fmt.Errorf("the file is empty")
	}

	index, err := headerIndex(rows[0])
	if err != nil {
		return nil, nil, err
	}

	var warnings []string
	order := []string{}
	byCode := map[string]*Test{}

	for lineNumber, row := range rows[1:] {
		line := lineNumber + 2
		get := func(name string) string {
			at, ok := index[name]
			if !ok || at >= len(row) {
				return ""
			}
			return strings.TrimSpace(row[at])
		}
		code := strings.ToUpper(get("code"))
		if code == "" && strings.TrimSpace(strings.Join(row, "")) == "" {
			continue // a blank line
		}
		if code == "" {
			warnings = append(warnings, fmt.Sprintf("line %d: no test code, row skipped", line))
			continue
		}

		test, seen := byCode[code]
		if !seen {
			decimals := 0
			if raw := get("decimals"); raw != "" {
				parsed, err := strconv.Atoi(raw)
				if err != nil || parsed < 0 || parsed > MaxScale {
					warnings = append(warnings, fmt.Sprintf("line %d: %s has decimals %q, using 0", line, code, raw))
				} else {
					decimals = parsed
				}
			}
			test = &Test{
				Code:        code,
				Name:        get("name"),
				Unit:        get("unit"),
				Group:       get("group"),
				Method:      get("method"),
				Decimals:    decimals,
				Qualitative: truthy(get("qualitative")),
				Expected:    get("expected"),
				Note:        get("test_note"),
				Ranges:      []Range{},
			}
			byCode[code] = test
			order = append(order, code)
		}

		if get("low") == "" && get("high") == "" {
			continue // a test row with no band on it
		}

		band, err := bandFromRow(get)
		if err != nil {
			warnings = append(warnings, fmt.Sprintf("line %d: %s: %v — band skipped", line, code, err))
			continue
		}
		test.Ranges = append(test.Ranges, band)
	}

	tests := make([]Test, 0, len(order))
	for _, code := range order {
		test := *byCode[code]
		test.Normalise()
		if err := test.Validate(); err != nil {
			warnings = append(warnings, fmt.Sprintf("%s: %v — the test was imported with its ranges removed, so it reports as %q until they are fixed", code, err, NoRangeText))
			test.Ranges = []Range{}
		}
		tests = append(tests, test)
	}
	return tests, warnings, nil
}

func headerIndex(header []string) (map[string]int, error) {
	index := map[string]int{}
	for i, name := range header {
		index[strings.ToLower(strings.TrimSpace(strings.TrimPrefix(name, "\ufeff")))] = i
	}
	if _, ok := index["code"]; !ok {
		return nil, fmt.Errorf("the first line must be the header row, starting with \"code\" — export the catalog once to see the format")
	}
	return index, nil
}

func bandFromRow(get func(string) string) (Range, error) {
	sex, err := ParseSex(get("sex"))
	if err != nil {
		return Range{}, err
	}
	if sex == SexUnknown {
		sex = SexAny
	}
	from, err := ParseAge(get("age_from"))
	if err != nil {
		return Range{}, err
	}
	to, err := ParseAge(get("age_to"))
	if err != nil {
		return Range{}, err
	}
	band := Range{
		Sex:         sex,
		FromAgeDays: from,
		ToAgeDays:   to,
		Source:      get("range_source"),
		Note:        get("range_note"),
	}
	if raw := get("low"); raw != "" {
		value, err := ParseDec(raw)
		if err != nil {
			return Range{}, fmt.Errorf("lower limit: %w", err)
		}
		band.Low = Limit{Set: true, Value: value, Inclusive: inclusiveOrDefault(get("low_inclusive"))}
	}
	if raw := get("high"); raw != "" {
		value, err := ParseDec(raw)
		if err != nil {
			return Range{}, fmt.Errorf("upper limit: %w", err)
		}
		band.High = Limit{Set: true, Value: value, Inclusive: inclusiveOrDefault(get("high_inclusive"))}
	}
	if err := band.Validate(); err != nil {
		return Range{}, err
	}
	return band, nil
}

// inclusiveOrDefault reads the inclusive column. Blank means inclusive,
// because that is what a range written "13.0 – 17.0" means and it is how
// almost every lab writes almost every interval. The export always writes the
// value out explicitly so a round trip never relies on the default.
func inclusiveOrDefault(raw string) bool {
	if strings.TrimSpace(raw) == "" {
		return true
	}
	return truthy(raw)
}

func truthy(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "yes", "y", "true", "1", "inclusive":
		return true
	}
	return false
}

// WriteReportsCSV exports the dispatch register: one line per issued report.
//
// It carries patients' names, because that is what a dispatch register is for.
// It carries no results. It is written only when somebody asks for it and it
// lands wherever their browser puts a download, which is outside this tool's
// control — so the interface says so before the button is pressed.
func WriteReportsCSV(w io.Writer, reports []Report) error {
	out := csv.NewWriter(w)
	header := []string{
		"report_id", "issued_at", "patient_name", "patient_ref", "patient_sex", "patient_age",
		"referrer", "sample_type", "collected_on", "reported_on",
		"results", "flagged_high", "flagged_low", "no_range", "amends", "amendment_reason", "digest",
	}
	if err := out.Write(header); err != nil {
		return err
	}
	for _, r := range reports {
		row := []string{
			r.ID, r.IssuedAt, r.Patient.Name, r.Patient.Ref, string(r.Patient.Sex), r.Patient.AgeText(),
			r.Referrer, r.SampleType, r.CollectedOn.String(), r.ReportedOn.String(),
			strconv.Itoa(r.Summary.Total), strconv.Itoa(r.Summary.High), strconv.Itoa(r.Summary.Low),
			strconv.Itoa(r.Summary.NoRange), r.AmendsID, r.AmendmentReason, r.Digest(),
		}
		if err := out.Write(row); err != nil {
			return err
		}
	}
	out.Flush()
	return out.Error()
}
