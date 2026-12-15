package main

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/sreenivas-sadhu-prabhakara/lab-report-generator-qr-verify/internal/lab"
)

func testServer(t *testing.T) (*Server, *Store) {
	t.Helper()
	dir := t.TempDir()
	store, err := OpenStore(filepath.Join(dir, "data.json"), filepath.Join(dir, "key.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write(func(r *lab.Register) error {
		r.Lab.Name = "Sample Diagnostic Centre"
		r.Lab.Address = "12 Example Road\nSomewhere"
		r.Lab.BaseURL = "http://127.0.0.1:20041"
		r.Lab.IDPrefix = "SDC"
		r.Lab.Pathologist = "Dr A Pathologist"
		hb := lab.Test{Code: "HB", Name: "Haemoglobin", Unit: "g/dL", Decimals: 1, Ranges: []lab.Range{{
			Sex: lab.SexMale, FromAgeDays: 18 * lab.DaysPerYear,
			Low:    lab.Limit{Set: true, Value: lab.MustParseDec("13.0"), Inclusive: true},
			High:   lab.Limit{Set: true, Value: lab.MustParseDec("17.0"), Inclusive: true},
			Source: "analyser insert, test fixture",
		}}}
		if _, err := r.PutTest(hb); err != nil {
			return err
		}
		esr := lab.Test{Code: "ESR", Name: "ESR", Unit: "mm/hr"}
		_, err := r.PutTest(esr)
		return err
	}); err != nil {
		t.Fatal(err)
	}

	var ui fs.FS = fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<!DOCTYPE html><title>ui</title>")}}
	server, err := NewServer(store, ui)
	if err != nil {
		t.Fatal(err)
	}
	return server, store
}

func do(t *testing.T, s *Server, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body == "" {
		reader = strings.NewReader("")
	} else {
		reader = strings.NewReader(body)
	}
	request := httptest.NewRequest(method, path, reader)
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, request)
	return recorder
}

const sampleDraftJSON = `{
  "patient": {"name": "A Patient", "ref": "OP-1001", "sex": "male", "ageDays": 15330, "ageKnown": true},
  "sampleType": "Whole blood, EDTA",
  "referrer": "Dr Referring Physician",
  "collectedOn": "2026-03-09",
  "collectedTime": "08:15",
  "receivedOn": "2026-03-09",
  "reportedOn": "2026-03-09",
  "results": [{"testCode": "HB", "value": "11.2", "note": ""}, {"testCode": "ESR", "value": "30", "note": ""}],
  "comment": "Repeat advised.",
  "amendsID": "",
  "amendmentReason": ""
}`

func issueSample(t *testing.T, s *Server) lab.Report {
	t.Helper()
	response := do(t, s, "POST", "/api/report", sampleDraftJSON)
	if response.Code != http.StatusOK {
		t.Fatalf("issue returned %d: %s", response.Code, response.Body.String())
	}
	var report lab.Report
	if err := json.Unmarshal(response.Body.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	return report
}

// TestPreviewFlagsWithoutStoringAnything: typing results must not create a
// record, and must show the engine's reasoning as it goes.
func TestPreviewFlagsWithoutStoringAnything(t *testing.T) {
	s, store := testServer(t)

	response := do(t, s, "POST", "/api/preview", sampleDraftJSON)
	if response.Code != http.StatusOK {
		t.Fatalf("preview returned %d: %s", response.Code, response.Body.String())
	}
	var out previewResponse
	if err := json.Unmarshal(response.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Findings) != 2 {
		t.Fatalf("findings = %d, want 2", len(out.Findings))
	}
	if out.Findings[0].Outcome != lab.OutcomeLow {
		t.Errorf("HB 11.2 against 13.0–17.0 came out %q", out.Findings[0].Outcome)
	}
	if out.Findings[1].Outcome != lab.OutcomeNoRange || out.Findings[1].RangeText != lab.NoRangeText {
		t.Errorf("ESR with no range came out %q / %q", out.Findings[1].Outcome, out.Findings[1].RangeText)
	}
	if len(out.Notes) == 0 {
		t.Error("no note warned that part of the report has no reference range")
	}

	store.Read(func(r *lab.Register) {
		if len(r.Reports) != 0 {
			t.Errorf("a preview stored %d reports", len(r.Reports))
		}
	})
}

// TestIssueThenVerifyThroughTheWeb walks the whole path a lab and a doctor
// actually take.
func TestIssueThenVerifyThroughTheWeb(t *testing.T) {
	s, store := testServer(t)
	report := issueSample(t, s)

	if report.ID != "SDC-"+lab.Today().String()[:4]+"-00001" {
		t.Errorf("report number = %q", report.ID)
	}
	if report.Signature == "" {
		t.Fatal("the report was issued unsigned")
	}

	// The page, with the signature from the QR.
	page := do(t, s, "GET", report.VerifyPath(), "")
	if page.Code != http.StatusOK {
		t.Fatalf("the report page returned %d", page.Code)
	}
	body := page.Body.String()
	for _, want := range []string{
		"has not been altered", "A Patient", "Haemoglobin", "11.2", "LOW",
		"13.0 – 17.0", lab.NoRangeText, "Sample Diagnostic Centre", "Dr A Pathologist", "<svg",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the verified report page does not contain %q", want)
		}
	}
	if !strings.Contains(body, store.Key().Fingerprint()) {
		t.Error("the page does not show the signing key fingerprint")
	}

	// The QR in the page encodes the same URL the report reports.
	if !strings.Contains(body, "/r/"+report.ID) {
		t.Error("the page does not state the verification address")
	}
}

// TestReportPageShowsNothingWithoutAValidSignature is the access rule. An
// instance has to be reachable for a doctor to scan a QR, so report numbers
// must not be walkable.
func TestReportPageShowsNothingWithoutAValidSignature(t *testing.T) {
	s, _ := testServer(t)
	report := issueSample(t, s)

	cases := []struct {
		name string
		path string
		code int
	}{
		{"no signature at all", "/r/" + report.ID, http.StatusForbidden},
		{"an empty signature", "/r/" + report.ID + "?s=", http.StatusForbidden},
		{"a rubbish signature", "/r/" + report.ID + "?s=AAAA", http.StatusForbidden},
		{"another report's signature shape", "/r/" + report.ID + "?s=" + strings.Repeat("A", 86), http.StatusForbidden},
		{"a report that does not exist", "/r/SDC-2026-99999?s=" + report.Signature, http.StatusNotFound},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response := do(t, s, "GET", c.path, "")
			if response.Code != c.code {
				t.Errorf("status = %d, want %d", response.Code, c.code)
			}
			body := response.Body.String()
			for _, leak := range []string{"A Patient", "OP-1001", "11.2", "Dr Referring Physician"} {
				if strings.Contains(body, leak) {
					t.Errorf("the page leaked %q without a valid signature", leak)
				}
			}
		})
	}
}

// TestReportPageRefusesATamperedRecord covers somebody editing the data file:
// the stored report and the signature from the QR stop agreeing.
func TestReportPageRefusesATamperedRecord(t *testing.T) {
	s, store := testServer(t)
	report := issueSample(t, s)

	// Edit the stored result, as somebody with the data file could.
	if err := store.Write(func(r *lab.Register) error {
		r.Reports[0].Findings[0].Value = "14.2"
		r.Reports[0].Findings[0].Outcome = lab.OutcomeNormal
		r.Reports[0].Findings[0].Flag = ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	response := do(t, s, "GET", report.VerifyPath(), "")
	if response.Code != http.StatusForbidden {
		t.Errorf("status = %d, want %d", response.Code, http.StatusForbidden)
	}
	body := response.Body.String()
	if !strings.Contains(body, "does NOT match") {
		t.Error("the page does not say the report fails verification")
	}
	if strings.Contains(body, "14.2") {
		t.Error("the altered result was shown")
	}

	// The JSON endpoint agrees.
	api := do(t, s, "GET", "/api/verify?id="+report.ID+"&s="+report.Signature, "")
	var verdict verifyResponse
	if err := json.Unmarshal(api.Body.Bytes(), &verdict); err != nil {
		t.Fatal(err)
	}
	if verdict.Result.OK {
		t.Error("the JSON endpoint called an altered report valid")
	}
}

// TestVerifyJSONGivesAnIndependentVerifierWhatItNeeds: a doctor should not have
// to trust this program's verdict.
func TestVerifyJSONGivesAnIndependentVerifierWhatItNeeds(t *testing.T) {
	s, store := testServer(t)
	report := issueSample(t, s)

	response := do(t, s, "GET", "/api/verify?id="+report.ID+"&s="+report.Signature, "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	var out verifyResponse
	if err := json.Unmarshal(response.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if !out.Found || !out.Result.OK {
		t.Fatalf("verdict = %+v", out.Result)
	}
	if out.Payload == "" || out.Signature == "" || out.PublicKey == "" {
		t.Error("the response does not carry the payload, signature and key an independent check needs")
	}
	if !strings.Contains(out.How, "openssl") {
		t.Error("the response does not say how to check it without this program")
	}

	// And the PEM the instructions point at is served.
	pem := do(t, s, "GET", "/api/public-key.pem", "")
	if !strings.HasPrefix(pem.Body.String(), "-----BEGIN PUBLIC KEY-----") {
		t.Errorf("the PEM endpoint returned %q", pem.Body.String()[:40])
	}
	if !strings.Contains(pem.Body.String(), strings.TrimRight(store.Key().PublicBase64(), "=")[:20]) {
		t.Error("the PEM does not contain this instance's key")
	}

	// A number that is not in the register is reported as such, not as invalid.
	missing := do(t, s, "GET", "/api/verify?id=SDC-2026-99999&s="+report.Signature, "")
	if missing.Code != http.StatusNotFound {
		t.Errorf("an unknown report returned %d", missing.Code)
	}
}

// TestAmendmentThroughTheWeb covers the correction path and the warning the
// holder of the old copy must see.
func TestAmendmentThroughTheWeb(t *testing.T) {
	s, _ := testServer(t)
	original := issueSample(t, s)

	draft := strings.Replace(sampleDraftJSON, `"value": "11.2"`, `"value": "14.2"`, 1)
	draft = strings.Replace(draft, `"amendsID": ""`, `"amendsID": "`+original.ID+`"`, 1)
	draft = strings.Replace(draft, `"amendmentReason": ""`, `"amendmentReason": "sample mix-up at the bench"`, 1)

	response := do(t, s, "POST", "/api/report", draft)
	if response.Code != http.StatusOK {
		t.Fatalf("the amendment returned %d: %s", response.Code, response.Body.String())
	}
	var amended lab.Report
	if err := json.Unmarshal(response.Body.Bytes(), &amended); err != nil {
		t.Fatal(err)
	}

	// The original still verifies and now warns.
	page := do(t, s, "GET", original.VerifyPath(), "")
	if page.Code != http.StatusOK {
		t.Fatalf("the original's page returned %d", page.Code)
	}
	body := page.Body.String()
	if !strings.Contains(body, "has been amended") || !strings.Contains(body, amended.ID) {
		t.Error("the original does not warn that it has been superseded")
	}
	if !strings.Contains(body, "sample mix-up at the bench") {
		t.Error("the original does not show why it was superseded")
	}
	if !strings.Contains(body, "11.2") {
		t.Error("the original no longer shows what it originally said")
	}

	// The amendment names what it corrects.
	amendedPage := do(t, s, "GET", amended.VerifyPath(), "").Body.String()
	if !strings.Contains(amendedPage, "Amended report") || !strings.Contains(amendedPage, original.ID) {
		t.Error("the amendment does not name the report it corrects")
	}

	// And the register list shows the relationship both ways.
	var state stateResponse
	if err := json.Unmarshal(do(t, s, "GET", "/api/state", "").Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	var sawAmendedBy, sawAmends bool
	for _, entry := range state.Reports {
		if entry.ID == original.ID && entry.AmendedBy == amended.ID {
			sawAmendedBy = true
		}
		if entry.ID == amended.ID && entry.AmendsID == original.ID {
			sawAmends = true
		}
	}
	if !sawAmendedBy || !sawAmends {
		t.Error("the register list does not show the amendment relationship")
	}
}

// TestStateCarriesNoResults: the register list is a list, and a list of
// patients' results is not what a lab needs on the screen behind the counter.
func TestStateCarriesNoResults(t *testing.T) {
	s, _ := testServer(t)
	issueSample(t, s)

	body := do(t, s, "GET", "/api/state", "").Body.String()
	if !strings.Contains(body, "A Patient") {
		t.Error("the register list does not name the patient")
	}
	if strings.Contains(body, "11.2") {
		t.Error("the register list carries result values")
	}
	if strings.Contains(body, "Repeat advised") {
		t.Error("the register list carries the clinical comment")
	}
}

// TestCatalogCSVThroughTheWeb covers the spreadsheet round trip, including that
// an import cannot reach a report that has already been issued.
func TestCatalogCSVThroughTheWeb(t *testing.T) {
	s, _ := testServer(t)
	report := issueSample(t, s)

	exported := do(t, s, "GET", "/api/catalog.csv", "")
	if exported.Code != http.StatusOK {
		t.Fatalf("export returned %d", exported.Code)
	}
	if !strings.Contains(exported.Header().Get("Content-Disposition"), "test-catalog.csv") {
		t.Error("the export is not offered as a download")
	}

	// Import a narrower range for HB, which would have made that result normal.
	csv := "code,name,unit,decimals,sex,age_from,age_to,low,low_inclusive,high,high_inclusive,range_source\n" +
		"HB,Haemoglobin,g/dL,1,any,0,,10.0,yes,20.0,yes,a different insert\n"
	request := httptest.NewRequest("POST", "/api/catalog.csv", strings.NewReader(csv))
	request.Header.Set("Content-Type", "text/csv")
	recorder := httptest.NewRecorder()
	s.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("import returned %d: %s", recorder.Code, recorder.Body.String())
	}
	var out importResponse
	if err := json.Unmarshal(recorder.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	if out.Tests != 1 || out.WithRanges != 1 {
		t.Errorf("import result = %+v", out)
	}

	// The issued report is unchanged and still verifies.
	page := do(t, s, "GET", report.VerifyPath(), "")
	if page.Code != http.StatusOK {
		t.Fatalf("after the import the report page returned %d", page.Code)
	}
	body := page.Body.String()
	if !strings.Contains(body, "13.0 – 17.0") {
		t.Error("the issued report's reference range changed when the catalog was imported")
	}
	if !strings.Contains(body, "has not been altered") {
		t.Error("the issued report stopped verifying when the catalog was imported")
	}
}

// TestIssueRefusalsThroughTheWeb checks the API returns the reason rather than
// a bare 400.
func TestIssueRefusalsThroughTheWeb(t *testing.T) {
	s, _ := testServer(t)

	cases := []struct {
		name string
		body string
		want string
	}{
		{"no patient name", strings.Replace(sampleDraftJSON, `"name": "A Patient"`, `"name": ""`, 1), "patient's name"},
		{"a bad collection time", strings.Replace(sampleDraftJSON, `"collectedTime": "08:15"`, `"collectedTime": "25:99"`, 1), "HH:MM"},
		{"a sex that is not one", strings.Replace(sampleDraftJSON, `"sex": "male"`, `"sex": "yes"`, 1), "male, female or blank"},
		{"an unknown field", `{"patient":{"name":"x"},"nonsense":1}`, "could not read the request"},
		{"a test that is not in the catalog", strings.Replace(sampleDraftJSON, `"testCode": "HB"`, `"testCode": "NOPE"`, 1), "not in the test catalog"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			response := do(t, s, "POST", "/api/report", c.body)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400 (%s)", response.Code, response.Body.String())
			}
			var payload map[string]string
			if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(payload["error"], c.want) {
				t.Errorf("error = %q, want it to mention %q", payload["error"], c.want)
			}
		})
	}
}

// TestCatalogEditsThroughTheWeb covers the catalog endpoints and the refusal of
// a band with no source.
func TestCatalogEditsThroughTheWeb(t *testing.T) {
	s, _ := testServer(t)

	noSource := `{"code":"GLU","name":"Glucose","unit":"mg/dL","group":"","method":"","decimals":0,
	  "qualitative":false,"expected":"","note":"",
	  "ranges":[{"sex":"any","fromAgeDays":0,"toAgeDays":0,
	    "low":{"set":true,"value":"70","inclusive":true},
	    "high":{"set":true,"value":"100","inclusive":true},"source":"","note":""}]}`
	response := do(t, s, "PUT", "/api/test", noSource)
	if response.Code != http.StatusBadRequest || !strings.Contains(response.Body.String(), "needs a source") {
		t.Errorf("a band with no source was accepted: %d %s", response.Code, response.Body.String())
	}

	withSource := strings.Replace(noSource, `"source":""`, `"source":"kit insert 2025"`, 1)
	if response := do(t, s, "PUT", "/api/test", withSource); response.Code != http.StatusOK {
		t.Fatalf("a sound test was refused: %d %s", response.Code, response.Body.String())
	}

	if response := do(t, s, "DELETE", "/api/test?code=GLU", ""); response.Code != http.StatusOK {
		t.Errorf("delete returned %d", response.Code)
	}
	if response := do(t, s, "DELETE", "/api/test?code=GLU", ""); response.Code != http.StatusNotFound {
		t.Errorf("deleting a test twice returned %d", response.Code)
	}

	panel := `{"code":"P1","name":"A panel","tests":["HB","ESR"]}`
	if response := do(t, s, "PUT", "/api/panel", panel); response.Code != http.StatusOK {
		t.Fatalf("panel put returned %d: %s", response.Code, response.Body.String())
	}
	if response := do(t, s, "PUT", "/api/panel", `{"code":"P2","name":"x","tests":["GHOST"]}`); response.Code != http.StatusBadRequest {
		t.Error("a panel pointing at a test that does not exist was accepted")
	}
	if response := do(t, s, "DELETE", "/api/panel?code=P1", ""); response.Code != http.StatusOK {
		t.Error("panel delete failed")
	}
}

// TestLabDetailsThroughTheWeb covers the settings endpoint.
func TestLabDetailsThroughTheWeb(t *testing.T) {
	s, _ := testServer(t)
	if response := do(t, s, "PUT", "/api/lab", `{"name":"","address":"","phone":"","email":"","registrationLabel":"","registrationNumber":"","pathologist":"","pathologistQuals":"","pathologistReg":"","baseURL":"","idPrefix":"","footer":""}`); response.Code != http.StatusBadRequest {
		t.Error("a laboratory with no name was accepted")
	}

	body := `{"name":"Renamed Lab","address":"a","phone":"","email":"","registrationLabel":"NABL accreditation no.","registrationNumber":"MC-1234","pathologist":"","pathologistQuals":"","pathologistReg":"","baseURL":"https://lab.example/","idPrefix":"rl","footer":""}`
	response := do(t, s, "PUT", "/api/lab", body)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	var state stateResponse
	if err := json.Unmarshal(response.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if state.Lab.Name != "Renamed Lab" || state.Lab.IDPrefix != "RL" {
		t.Errorf("lab = %+v", state.Lab)
	}
	if state.Lab.BaseURL != "https://lab.example" {
		t.Errorf("the trailing slash was not trimmed from the base URL: %q", state.Lab.BaseURL)
	}
}

// TestDataAndKeyFilesAreOwnerOnly: a file of patients' results and a signing
// key must not be world-readable.
func TestDataAndKeyFilesAreOwnerOnly(t *testing.T) {
	s, store := testServer(t)
	issueSample(t, s)

	for _, path := range []string{store.Path(), store.KeyPath()} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Errorf("%s is mode %o, want 600", filepath.Base(path), mode)
		}
	}

	// The data file must not contain the private key.
	raw, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	seed := store.Key().Seed()
	if strings.Contains(string(raw), string(seed)) {
		t.Error("the private key seed is in the data file")
	}
}

// TestStoreReloadsAndKeepsVerifying is the restart case: a report issued
// yesterday must still verify today, which it only does if the key was saved.
func TestStoreReloadsAndKeepsVerifying(t *testing.T) {
	dir := t.TempDir()
	dataPath := filepath.Join(dir, "data.json")
	keyPath := filepath.Join(dir, "key.json")

	store, err := OpenStore(dataPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	fingerprint := store.Key().Fingerprint()
	if err := store.Write(func(r *lab.Register) error {
		r.Lab.Name = "L"
		r.Lab.BaseURL = "http://127.0.0.1:20041"
		_, err := r.PutTest(lab.Test{Code: "HB", Name: "Haemoglobin", Unit: "g/dL", Decimals: 1})
		return err
	}); err != nil {
		t.Fatal(err)
	}
	var ui fs.FS = fstest.MapFS{}
	server, err := NewServer(store, ui)
	if err != nil {
		t.Fatal(err)
	}
	report := issueSample(t, server)

	// Restart.
	reopened, err := OpenStore(dataPath, keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Key().Fingerprint() != fingerprint {
		t.Fatal("the signing key changed across a restart; every earlier report would stop verifying")
	}
	restarted, err := NewServer(reopened, ui)
	if err != nil {
		t.Fatal(err)
	}
	page := do(t, restarted, "GET", report.VerifyPath(), "")
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "has not been altered") {
		t.Fatalf("after a restart the report returned %d", page.Code)
	}

	var state stateResponse
	if err := json.Unmarshal(do(t, restarted, "GET", "/api/state", "").Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Reports) != 1 {
		t.Errorf("the register came back with %d reports", len(state.Reports))
	}
}

// TestSecurityHeaders checks the headers a page holding somebody's results
// should carry.
func TestSecurityHeaders(t *testing.T) {
	s, _ := testServer(t)
	report := issueSample(t, s)

	response := do(t, s, "GET", report.VerifyPath(), "")
	headers := response.Header()
	if headers.Get("X-Content-Type-Options") != "nosniff" {
		t.Error("X-Content-Type-Options is not set")
	}
	if headers.Get("Cache-Control") != "no-store" {
		t.Error("a page of results is cacheable")
	}
	if headers.Get("Referrer-Policy") != "no-referrer" {
		t.Error("Referrer-Policy is not set; the report URL carries the signature")
	}
	csp := headers.Get("Content-Security-Policy")
	if !strings.Contains(csp, "default-src 'self'") {
		t.Errorf("the report page has no self-only CSP: %q", csp)
	}
}

// TestDispatchRegisterExport covers the day register.
func TestDispatchRegisterExport(t *testing.T) {
	s, _ := testServer(t)
	report := issueSample(t, s)
	response := do(t, s, "GET", "/api/reports.csv", "")
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d", response.Code)
	}
	if !strings.Contains(response.Body.String(), report.ID) {
		t.Error("the dispatch register does not list the report")
	}
	if !strings.Contains(response.Header().Get("Content-Disposition"), "dispatch-register.csv") {
		t.Error("the export is not offered as a download")
	}
}
