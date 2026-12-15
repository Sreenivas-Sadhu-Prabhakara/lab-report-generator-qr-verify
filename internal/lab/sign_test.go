package lab

import (
	"crypto/ed25519"
	"strings"
	"testing"
)

// TestVerifyDetectsEveryAlterationWeCanThinkOf is the test that decides whether
// the QR is verification or theatre. Each case alters one thing about an issued
// report and checks the presented signature stops matching.
func TestVerifyDetectsEveryAlterationWeCanThinkOf(t *testing.T) {
	r, key := testRegister(t)
	draft := sampleDraft()
	draft.Comment = "Sample haemolysed; result confirmed on a repeat draw."
	report, err := r.Issue(draft, issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}
	signature := report.Signature

	if got := VerifyReport(report, signature, key.Public()); !got.OK {
		t.Fatalf("the untouched report does not verify: %s", got.Explanation)
	}

	alterations := []struct {
		name string
		edit func(*Report)
	}{
		{"the result value", func(r *Report) { r.Findings[0].Value = "14.2" }},
		{"a digit inside the result", func(r *Report) { r.Findings[0].Value = "11.3" }},
		{"the flag", func(r *Report) { r.Findings[0].Outcome = OutcomeNormal }},
		{"the reference range printed beside the result", func(r *Report) { r.Findings[0].RangeText = "10.0 – 17.0" }},
		{"the range's stated source", func(r *Report) { r.Findings[0].RangeSource = "somewhere else" }},
		{"the test name", func(r *Report) { r.Findings[0].TestName = "Something else" }},
		{"the unit", func(r *Report) { r.Findings[0].Unit = "mg/dL" }},
		{"the patient's name", func(r *Report) { r.Patient.Name = "Another Patient" }},
		{"the patient's reference number", func(r *Report) { r.Patient.Ref = "OP-9999" }},
		{"the patient's sex", func(r *Report) { r.Patient.Sex = SexFemale }},
		{"the patient's age", func(r *Report) { r.Patient.AgeDays = 10 * DaysPerYear }},
		{"the report number", func(r *Report) { r.ID = "SDC-2026-00002" }},
		{"the serial", func(r *Report) { r.Serial = 2 }},
		{"the issue time", func(r *Report) { r.IssuedAt = "2026-03-10T14:30:00Z" }},
		{"the collection date", func(r *Report) { r.CollectedOn = MustParseDate("2026-03-01") }},
		{"the report date", func(r *Report) { r.ReportedOn = MustParseDate("2026-04-01") }},
		{"the lab's name", func(r *Report) { r.Lab.Name = "Another Lab" }},
		{"the lab's registration number", func(r *Report) { r.Lab.RegistrationNumber = "MC-0000" }},
		{"the pathologist", func(r *Report) { r.Lab.Pathologist = "Someone Else" }},
		{"the referring doctor", func(r *Report) { r.Referrer = "Dr Nobody" }},
		{"the comment", func(r *Report) { r.Comment = "Nothing to report." }},
		{"a whole extra result", func(r *Report) {
			r.Findings = append(r.Findings, Finding{TestCode: "ESR", Value: "90", Outcome: OutcomeHigh})
		}},
		{"a result removed", func(r *Report) { r.Findings = nil }},
		{"a note", func(r *Report) { r.Notes = append(r.Notes, "Everything is fine.") }},
	}

	for _, c := range alterations {
		t.Run(c.name, func(t *testing.T) {
			altered := report
			altered.Findings = append([]Finding{}, report.Findings...)
			altered.Notes = append([]string{}, report.Notes...)
			c.edit(&altered)

			got := VerifyReport(altered, signature, key.Public())
			if got.OK {
				t.Fatalf("%s was altered and the report still verified", c.name)
			}
			if got.Outcome != VerifyAltered {
				t.Errorf("outcome = %q, want %q", got.Outcome, VerifyAltered)
			}
			if !strings.Contains(got.Headline, "NOT match") {
				t.Errorf("headline = %q", got.Headline)
			}
		})
	}
}

// TestCanonicalCannotBeFakedWithSeparators is the canonicalisation attack. A
// field whose value contains the separators used to frame the payload must not
// be able to impersonate a different set of fields. Without the length prefix
// this is exactly how a signed-text scheme is defeated without touching the
// cryptography.
func TestCanonicalCannotBeFakedWithSeparators(t *testing.T) {
	a := Report{
		ID:      "X",
		Patient: PatientRecord{Name: "Jane", Ref: "1"},
	}
	b := Report{
		ID:      "X",
		Patient: PatientRecord{Name: "Jane;\npatientRef=1:1", Ref: ""},
	}
	if string(a.Canonical()) == string(b.Canonical()) {
		t.Fatal("two different reports produced the same canonical form")
	}
	if a.Digest() == b.Digest() {
		t.Fatal("two different reports produced the same digest")
	}

	// Newlines, semicolons, colons and equals signs in a value survive and
	// stay distinguishable.
	awkward := []string{"a;b", "a=1:2", "line\nbreak", "field=;", "", ":::", "patientName=4:Jane;"}
	seen := map[string]string{}
	for _, value := range awkward {
		report := Report{ID: "X", Comment: value}
		digest := report.Digest()
		if previous, clash := seen[digest]; clash {
			t.Errorf("%q and %q produced the same digest", previous, value)
		}
		seen[digest] = value
	}
}

// TestVerifyRejectsASignatureFromAnotherReport covers a forger copying a
// genuine QR onto a different report.
func TestVerifyRejectsASignatureFromAnotherReport(t *testing.T) {
	r, key := testRegister(t)
	first, err := r.Issue(sampleDraft(), issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}
	second := sampleDraft()
	second.Patient.Name = "A Different Patient"
	other, err := r.Issue(second, issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}

	if got := VerifyReport(other, first.Signature, key.Public()); got.OK {
		t.Fatal("one report's signature verified another report")
	}
}

// TestVerifyRejectsAnotherLabsKey covers the forger who signs with their own
// key and publishes their own public key alongside it.
func TestVerifyRejectsAnotherLabsKey(t *testing.T) {
	r, key := testRegister(t)
	report, err := r.Issue(sampleDraft(), issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}

	impostor, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	// The impostor re-signs the whole report with their own key and swaps the
	// recorded public key to match, which is the best they can do.
	forged := report
	forged.Signature, forged.PublicKey = impostor.Sign(report.Canonical())

	got := VerifyReport(forged, forged.Signature, key.Public())
	if got.OK {
		t.Fatal("a report signed by a different key verified as this lab's")
	}
	if got.Outcome != VerifyOtherKey {
		t.Errorf("outcome = %q, want %q", got.Outcome, VerifyOtherKey)
	}
	if got.Fingerprint == impostor.Fingerprint() && !strings.Contains(got.Explanation, "fingerprint") {
		t.Error("the verdict does not tell the reader to compare the fingerprint")
	}

	// And with no key at all on this instance, nothing is declared valid.
	if got := VerifyReport(report, report.Signature, nil); got.OK {
		t.Error("a report verified against no key at all")
	}
}

// TestVerifyUsesThePresentedSignatureNotTheStoredOne: a stored report whose
// signature field was edited must not be able to call itself verified.
func TestVerifyUsesThePresentedSignatureNotTheStoredOne(t *testing.T) {
	r, key := testRegister(t)
	report, err := r.Issue(sampleDraft(), issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}
	genuine := report.Signature

	// Somebody edits the data file: the result and the signature field.
	report.Findings[0].Value = "14.2"
	report.Signature = "AAAA"

	if got := VerifyReport(report, report.Signature, key.Public()); got.OK {
		t.Fatal("a self-asserted signature verified")
	}
	if got := VerifyReport(report, genuine, key.Public()); got.OK {
		t.Fatal("an altered report verified against the genuine signature")
	}
}

// TestVerifyReadsTheSignatureFormsAQRMayCarry covers a link that has been
// copied through something that re-encoded it.
func TestVerifyReadsTheSignatureFormsAQRMayCarry(t *testing.T) {
	r, key := testRegister(t)
	report, err := r.Issue(sampleDraft(), issueTime(), key)
	if err != nil {
		t.Fatal(err)
	}

	raw, err := decodeSignature(report.Signature)
	if err != nil {
		t.Fatal(err)
	}
	for _, form := range []string{
		report.Signature,
		strings.ReplaceAll(report.Signature, "-", "+"), // a sloppy re-encode is still tried
		" " + report.Signature + " ",
	} {
		if _, err := decodeSignature(form); err != nil && !strings.Contains(form, "+") {
			t.Errorf("%q was refused: %v", form, err)
		}
	}
	if len(raw) != ed25519.SignatureSize {
		t.Errorf("the signature is %d bytes", len(raw))
	}

	for _, bad := range []string{"", "  ", "not base64 at all!!", "AAAA"} {
		if _, err := decodeSignature(bad); err == nil {
			t.Errorf("%q was accepted as a signature", bad)
		}
	}

	// A report with no signature presented at all is unreadable, not valid.
	if got := VerifyReport(report, "", key.Public()); got.OK || got.Outcome != VerifyUnreadable {
		t.Errorf("an empty signature gave %q", got.Outcome)
	}

	// A report whose stored public key is rubbish is unreadable, not valid.
	broken := report
	broken.PublicKey = "not-a-key"
	if got := VerifyReport(broken, report.Signature, key.Public()); got.OK || got.Outcome != VerifyUnreadable {
		t.Errorf("a malformed stored key gave %q", got.Outcome)
	}
}

// TestKeyPairSeedRoundTrip checks a key reloaded from the key file is the same
// key, so reports issued before a restart still verify after it.
func TestKeyPairSeedRoundTrip(t *testing.T) {
	key, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	same, err := KeyPairFromSeed(key.Seed())
	if err != nil {
		t.Fatal(err)
	}
	if same.PublicBase64() != key.PublicBase64() {
		t.Fatal("a key rebuilt from its seed has a different public half")
	}
	if same.Fingerprint() != key.Fingerprint() {
		t.Error("the fingerprint changed across a reload")
	}
	if _, err := KeyPairFromSeed([]byte("too short")); err == nil {
		t.Error("a short seed was accepted")
	}

	pem, err := key.PEM()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(pem, "-----BEGIN PUBLIC KEY-----") {
		t.Errorf("the PEM public key starts %q", pem[:30])
	}

	// The fingerprint is readable and stable.
	if n := len(strings.Split(key.Fingerprint(), "-")); n != 4 {
		t.Errorf("the fingerprint has %d groups", n)
	}
}

// TestSignatureIsURLSafe: it travels in a query string and in a QR, so it must
// need no escaping.
func TestSignatureIsURLSafe(t *testing.T) {
	key, err := NewKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 50; i++ {
		report := Report{ID: "X", Serial: i, Comment: strings.Repeat("c", i)}
		signature, _ := key.Sign(report.Canonical())
		if strings.ContainsAny(signature, "+/= &?#%") {
			t.Fatalf("the signature %q needs URL escaping", signature)
		}
	}
}
