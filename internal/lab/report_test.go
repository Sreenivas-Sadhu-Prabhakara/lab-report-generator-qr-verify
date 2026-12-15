package lab

import (
	"strings"
	"testing"
	"time"
)

func testRegister(t *testing.T) (*Register, *KeyPair) {
	t.Helper()
	key, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	r := NewRegister()
	r.Lab.Name = "Sample Diagnostic Centre"
	r.Lab.BaseURL = "http://127.0.0.1:20041"
	r.Lab.IDPrefix = "SDC"

	hb := numericTest("HB", band(SexMale, 18*DaysPerYear, 0, "13.0", "17.0", true, true))
	hb.Name = "Haemoglobin"
	hb.Unit = "g/dL"
	if _, err := r.PutTest(hb); err != nil {
		t.Fatal(err)
	}
	return r, key
}

func sampleDraft() Draft {
	return Draft{
		Patient: PatientRecord{
			Name: "A Patient", Ref: "OP-1001", Sex: SexMale,
			AgeDays: 42 * DaysPerYear, AgeKnown: true,
		},
		SampleType:  "Whole blood, EDTA",
		Referrer:    "Dr Referring Physician",
		CollectedOn: MustParseDate("2026-03-09"),
		ReceivedOn:  MustParseDate("2026-03-09"),
		ReportedOn:  MustParseDate("2026-03-09"),
		Results:     []ResultEntry{{TestCode: "HB", Value: "11.2"}},
	}
}

func issueTime() time.Time {
	return time.Date(2026, time.March, 9, 14, 30, 0, 0, time.UTC)
}

// TestIssueProducesASignedReport is the happy path, and checks the things a
// report is useless without.
func TestIssueProducesASignedReport(t *testing.T) {
	r, key := testRegister(t)

	report, err := r.Issue(sampleDraft(), issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}

	if report.ID != "SDC-2026-00001" {
		t.Errorf("report number = %q", report.ID)
	}
	if len(report.Findings) != 1 || report.Findings[0].Outcome != OutcomeLow {
		t.Fatalf("findings = %+v, want one low result", report.Findings)
	}
	if report.Summary.Low != 1 {
		t.Errorf("summary = %+v", report.Summary)
	}
	if report.Signature == "" || report.PublicKey == "" {
		t.Fatal("the report was issued unsigned")
	}
	if got := VerifyReport(report, report.Signature, key.Public()); !got.OK {
		t.Fatalf("a freshly issued report did not verify: %s — %s", got.Outcome, got.Explanation)
	}
	if !strings.HasPrefix(report.VerifyURL(), "http://127.0.0.1:20041/r/SDC-2026-00001?s=") {
		t.Errorf("verify URL = %q", report.VerifyURL())
	}
	if len(r.Reports) != 1 {
		t.Errorf("the register holds %d reports", len(r.Reports))
	}
}

// TestIssueFreezesTheFindingsAgainstLaterCatalogEdits is the property that
// makes a report a record. Changing a reference range tomorrow must not change
// what a report said yesterday.
func TestIssueFreezesTheFindingsAgainstLaterCatalogEdits(t *testing.T) {
	r, key := testRegister(t)
	report, err := r.Issue(sampleDraft(), issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}
	before := report.Digest()

	// The lab widens the range, which would have made that result normal.
	widened := numericTest("HB", band(SexMale, 18*DaysPerYear, 0, "10.0", "17.0", true, true))
	if _, err := r.PutTest(widened); err != nil {
		t.Fatal(err)
	}

	stored, ok := r.Find(report.ID)
	if !ok {
		t.Fatal("the report vanished from the register")
	}
	if stored.Findings[0].Outcome != OutcomeLow {
		t.Errorf("the stored report now reads %q; an issued report must not change", stored.Findings[0].Outcome)
	}
	if stored.Findings[0].RangeText != "13.0 – 17.0" {
		t.Errorf("the stored range text changed to %q", stored.Findings[0].RangeText)
	}
	if stored.Digest() != before {
		t.Error("the stored report's digest changed after a catalog edit")
	}
	if got := VerifyReport(stored, stored.Signature, key.Public()); !got.OK {
		t.Errorf("the stored report stopped verifying after a catalog edit: %s", got.Explanation)
	}
}

// TestAmendmentIsANewReportNotAnEdit covers the append-only rule the whole
// record model rests on.
func TestAmendmentIsANewReportNotAnEdit(t *testing.T) {
	r, key := testRegister(t)
	original, err := r.Issue(sampleDraft(), issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}
	originalDigest := original.Digest()

	correction := sampleDraft()
	correction.Results = []ResultEntry{{TestCode: "HB", Value: "14.2"}}
	correction.AmendsID = original.ID
	correction.AmendmentReason = "sample mix-up at the bench; re-run on the correct sample"

	amended, err := r.Issue(correction, issueTime().Add(2*time.Hour), key)
	if err != nil {
		t.Fatal(err)
	}

	if amended.ID == original.ID {
		t.Fatal("the amendment reused the original's number")
	}
	if amended.AmendsID != original.ID || amended.Amendment != 1 {
		t.Errorf("amendment link = %q, number = %d", amended.AmendsID, amended.Amendment)
	}
	if amended.AmendsIssuedAt != original.IssuedAt {
		t.Error("the amendment does not record when the original was issued")
	}

	// The original is untouched, and still verifies.
	stored, _ := r.Find(original.ID)
	if stored.Digest() != originalDigest {
		t.Error("issuing an amendment changed the original report")
	}
	if stored.Findings[0].Value != "11.2" {
		t.Errorf("the original now reads %q", stored.Findings[0].Value)
	}
	if got := VerifyReport(stored, stored.Signature, key.Public()); !got.OK {
		t.Error("the original stopped verifying once it was amended")
	}

	// The supersession is derived, not written onto the original.
	by, ok := r.AmendedBy(original.ID)
	if !ok || by.ID != amended.ID {
		t.Fatalf("AmendedBy returned %q, %v", by.ID, ok)
	}
	chain := r.Chain(amended.ID)
	if len(chain) != 2 || chain[0].ID != original.ID || chain[1].ID != amended.ID {
		t.Fatalf("chain = %v", chain)
	}
	if same := r.Chain(original.ID); len(same) != 2 {
		t.Errorf("the chain read from the original has %d entries", len(same))
	}

	// The signature covers the amendment link, so it cannot be stripped.
	tampered := amended
	tampered.AmendsID = ""
	tampered.AmendmentReason = ""
	if got := VerifyReport(tampered, amended.Signature, key.Public()); got.OK {
		t.Error("the amendment link was removed and the report still verified")
	}
}

// TestAmendmentRules covers the refusals around corrections.
func TestAmendmentRules(t *testing.T) {
	r, key := testRegister(t)
	original, err := r.Issue(sampleDraft(), issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("an amendment needs a reason", func(t *testing.T) {
		draft := sampleDraft()
		draft.AmendsID = original.ID
		if _, err := r.Issue(draft, issueTime(), key); err == nil || !strings.Contains(err.Error(), "why it was amended") {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("an unknown report cannot be amended", func(t *testing.T) {
		draft := sampleDraft()
		draft.AmendsID = "SDC-2026-99999"
		draft.AmendmentReason = "x"
		if _, err := r.Issue(draft, issueTime(), key); err == nil || !strings.Contains(err.Error(), "not in the register") {
			t.Fatalf("err = %v", err)
		}
	})

	first := sampleDraft()
	first.AmendsID = original.ID
	first.AmendmentReason = "transcription error"
	amended, err := r.Issue(first, issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}

	t.Run("the chain stays in one line", func(t *testing.T) {
		second := sampleDraft()
		second.AmendsID = original.ID
		second.AmendmentReason = "another go"
		_, err := r.Issue(second, issueTime(), key)
		if err == nil || !strings.Contains(err.Error(), "already been amended") {
			t.Fatalf("err = %v", err)
		}
		if !strings.Contains(err.Error(), amended.ID) {
			t.Errorf("the error does not name the amendment to use instead: %v", err)
		}
	})

	t.Run("but an amendment can itself be amended", func(t *testing.T) {
		second := sampleDraft()
		second.AmendsID = amended.ID
		second.AmendmentReason = "the correction was wrong too"
		third, err := r.Issue(second, issueTime(), key)
		if err != nil {
			t.Fatal(err)
		}
		if third.Amendment != 2 {
			t.Errorf("amendment number = %d, want 2", third.Amendment)
		}
		if chain := r.Chain(third.ID); len(chain) != 3 {
			t.Errorf("the chain has %d entries, want 3", len(chain))
		}
	})
}

// TestIssueRefusesToBackDate covers the clock. A report is a dated record, so
// a machine whose clock has gone backwards is an error the lab must fix rather
// than something to accept quietly.
func TestIssueRefusesToBackDate(t *testing.T) {
	r, key := testRegister(t)
	if _, err := r.Issue(sampleDraft(), issueTime(), key); err != nil {
		t.Fatal(err)
	}

	_, err := r.Issue(sampleDraft(), issueTime().Add(-time.Hour), key)
	if err == nil {
		t.Fatal("a report was issued with the clock behind the previous one")
	}
	if !strings.Contains(err.Error(), "append-only") {
		t.Errorf("err = %v", err)
	}
	if len(r.Reports) != 1 {
		t.Errorf("the refused report was stored anyway: %d reports", len(r.Reports))
	}

	// The same instant is fine: two reports can be issued in the same second.
	if _, err := r.Issue(sampleDraft(), issueTime(), key); err != nil {
		t.Errorf("a report issued in the same second was refused: %v", err)
	}
}

// TestIssueValidation covers the refusals that stop a useless or impossible
// report becoming a record.
func TestIssueValidation(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*Draft)
		want  string
		onLab func(*Register)
	}{
		{"no patient name", func(d *Draft) { d.Patient.Name = "  " }, "patient's name", nil},
		{"no results", func(d *Draft) { d.Results = nil }, "at least one result", nil},
		{"only blank results", func(d *Draft) { d.Results = []ResultEntry{{TestCode: "HB", Value: "  "}} }, "at least one result", nil},
		{"a test that is not in the catalog", func(d *Draft) { d.Results = []ResultEntry{{TestCode: "ZZZ", Value: "1"}} }, "not in the test catalog", nil},
		{"the same test twice", func(d *Draft) {
			d.Results = []ResultEntry{{TestCode: "HB", Value: "1"}, {TestCode: "hb", Value: "2"}}
		}, "appears twice", nil},
		{"collected in the future", func(d *Draft) { d.CollectedOn = MustParseDate("2026-03-10") }, "in the future", nil},
		{"reported in the future", func(d *Draft) { d.ReportedOn = MustParseDate("2027-01-01") }, "in the future", nil},
		{"received before it was collected", func(d *Draft) { d.ReceivedOn = MustParseDate("2026-03-08") }, "before it was collected", nil},
		{"reported before it was collected", func(d *Draft) {
			d.CollectedOn = MustParseDate("2026-03-09")
			d.ReportedOn = MustParseDate("2026-03-01")
		}, "before the sample was collected", nil},
		{"no lab name", nil, "lab's name", func(r *Register) { r.Lab.Name = "" }},
		{"no address for the QR", nil, "the QR points to", func(r *Register) { r.Lab.BaseURL = "" }},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, key := testRegister(t)
			if c.onLab != nil {
				c.onLab(r)
			}
			draft := sampleDraft()
			if c.edit != nil {
				c.edit(&draft)
			}
			_, err := r.Issue(draft, issueTime(), key)
			if err == nil {
				t.Fatalf("the draft was accepted")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %q, want it to mention %q", err, c.want)
			}
			if len(r.Reports) != 0 {
				t.Error("a refused draft was stored")
			}
		})
	}
}

// TestIssueWithoutAKeyIsRefused: an unsigned report is not what this tool
// produces.
func TestIssueWithoutAKeyIsRefused(t *testing.T) {
	r, _ := testRegister(t)
	if _, err := r.Issue(sampleDraft(), issueTime(), nil); err == nil || !strings.Contains(err.Error(), "signing key") {
		t.Fatalf("err = %v", err)
	}
}

// TestReportCarriesTheNoRangeNote checks the note that warns the signing
// pathologist that part of the report carries no reference range.
func TestReportCarriesTheNoRangeNote(t *testing.T) {
	r, key := testRegister(t)
	bare := numericTest("ESR")
	bare.Name = "ESR"
	if _, err := r.PutTest(bare); err != nil {
		t.Fatal(err)
	}
	draft := sampleDraft()
	draft.Results = append(draft.Results, ResultEntry{TestCode: "ESR", Value: "30"})

	report, err := r.Issue(draft, issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}
	if report.Summary.NoRange != 1 {
		t.Fatalf("summary = %+v", report.Summary)
	}
	if len(report.Notes) == 0 || !strings.Contains(report.Notes[0], "no reference range configured") {
		t.Fatalf("notes = %v, want one naming the unconfigured range", report.Notes)
	}
}

// TestCatalogEditsAndRemoval covers the catalog as configuration.
func TestCatalogEditsAndRemoval(t *testing.T) {
	r, _ := testRegister(t)

	if _, err := r.PutTest(Test{Code: "", Name: "x"}); err == nil {
		t.Error("a test with no code was accepted")
	}
	if _, err := r.PutTest(Test{Code: "NEW", Name: "New test", Decimals: 99}); err == nil {
		t.Error("a test with 99 decimals was accepted")
	}

	before := len(r.Tests)
	if _, err := r.PutTest(Test{Code: "new", Name: "New test"}); err != nil {
		t.Fatal(err)
	}
	if len(r.Tests) != before+1 {
		t.Error("the new test was not added")
	}
	if _, ok := r.ByCode()["NEW"]; !ok {
		t.Error("the code was not upper-cased")
	}

	if _, err := r.PutPanel(Panel{Code: "P1", Name: "Panel", Tests: []string{"new", "HB"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.PutPanel(Panel{Code: "P2", Name: "Panel", Tests: []string{"GHOST"}}); err == nil {
		t.Error("a panel pointing at a test that does not exist was accepted")
	}

	if !r.RemoveTest("NEW") {
		t.Error("the test was not removed")
	}
	for _, p := range r.Panels {
		for _, code := range p.Tests {
			if code == "NEW" {
				t.Error("a removed test is still listed in a panel")
			}
		}
	}
	if r.RemoveTest("NEW") {
		t.Error("removing a test twice reported success")
	}
	if !r.RemovePanel("P1") || r.RemovePanel("P1") {
		t.Error("panel removal is not idempotent")
	}
}

// TestDateHandling covers the date type's edges.
func TestDateHandling(t *testing.T) {
	if _, err := ParseDate("2026-02-30"); err == nil {
		t.Error("30 February was accepted")
	}
	if _, err := ParseDate("2027-02-29"); err == nil {
		t.Error("29 February in a common year was accepted")
	}
	if d, err := ParseDate("2028-02-29"); err != nil || d.String() != "2028-02-29" {
		t.Errorf("29 February in a leap year: %v, %v", d, err)
	}
	if d, err := ParseDate(""); err != nil || !d.Zero() {
		t.Errorf("an empty date: %v, %v", d, err)
	}
	if got := MustParseDate("2026-03-09").Print(); got != "09 Mar 2026" {
		t.Errorf("printed as %q", got)
	}
	if got := (Date{}).Print(); got != "not recorded" {
		t.Errorf("an unrecorded date prints as %q", got)
	}
	if DaysBetween(MustParseDate("2028-02-28"), MustParseDate("2028-03-01")) != 2 {
		t.Error("the day count is wrong across a leap day")
	}

	if got, err := ParseClock("9:05"); err != nil || got != "09:05" {
		t.Errorf("ParseClock(9:05) = %q, %v", got, err)
	}
	if _, err := ParseClock("25:00"); err == nil {
		t.Error("25:00 was accepted as a time")
	}
	if got, err := ParseClock(""); err != nil || got != "" {
		t.Errorf("an empty time: %q, %v", got, err)
	}
}

// TestNormaliseRecoversTheSerialFromAHandEditedFile makes sure a data file that
// lost its counter cannot reissue a number already used.
func TestNormaliseRecoversTheSerialFromAHandEditedFile(t *testing.T) {
	r := NewRegister()
	r.Reports = []Report{{ID: "SDC-2026-00007", Serial: 7}}
	r.NextSerial = 1
	r.Normalise()
	if r.NextSerial != 8 {
		t.Errorf("next serial = %d, want 8", r.NextSerial)
	}
}
