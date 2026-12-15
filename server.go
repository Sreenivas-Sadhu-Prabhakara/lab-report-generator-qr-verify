package main

import (
	"embed"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"io/fs"
	"net/http"
	"strings"
	"time"

	"github.com/sreenivas-sadhu-prabhakara/lab-report-generator-qr-verify/internal/lab"
)

// maxBodyBytes caps every request body. A catalog of several hundred reference
// ranges is well inside this.
const maxBodyBytes = 4 << 20 // 4 MiB

//go:embed templates/report.html
var templateFiles embed.FS

// Server wires the local interface, the JSON API and the verification page over
// one Store.
//
// Everything is same-origin: the interface is served from the binary and talks
// to /api on the same address. The tool makes no outbound request of any kind.
type Server struct {
	store *Store
	ui    fs.FS
	mux   *http.ServeMux
	page  *template.Template
}

// NewServer builds the router.
func NewServer(store *Store, ui fs.FS) (*Server, error) {
	page, err := template.New("report.html").Funcs(template.FuncMap{
		"nl2br": func(s string) template.HTML {
			var out strings.Builder
			for i, line := range strings.Split(s, "\n") {
				if i > 0 {
					out.WriteString("<br>")
				}
				out.WriteString(template.HTMLEscapeString(line))
			}
			return template.HTML(out.String())
		},
	}).ParseFS(templateFiles, "templates/report.html")
	if err != nil {
		return nil, err
	}
	s := &Server{store: store, ui: ui, mux: http.NewServeMux(), page: page}
	s.routes()
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// A local tool still sets the headers that stop a stray page in another
	// tab reading somebody's results, and the policy that stops anything on a
	// report page reaching the network.
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Cache-Control", "no-store")
	s.mux.ServeHTTP(w, r)
}

func (s *Server) routes() {
	s.mux.Handle("GET /", http.FileServerFS(s.ui))

	s.mux.HandleFunc("GET /api/state", s.handleState)
	s.mux.HandleFunc("GET /api/report", s.handleGetReport)
	s.mux.HandleFunc("GET /api/verify", s.handleVerifyJSON)
	s.mux.HandleFunc("GET /api/catalog.csv", s.handleExportCatalog)
	s.mux.HandleFunc("GET /api/reports.csv", s.handleExportReports)
	s.mux.HandleFunc("GET /api/public-key.pem", s.handlePublicKey)

	s.mux.HandleFunc("POST /api/preview", s.handlePreview)
	s.mux.HandleFunc("POST /api/report", s.handleIssue)
	s.mux.HandleFunc("PUT /api/test", s.handlePutTest)
	s.mux.HandleFunc("DELETE /api/test", s.handleDeleteTest)
	s.mux.HandleFunc("PUT /api/panel", s.handlePutPanel)
	s.mux.HandleFunc("DELETE /api/panel", s.handleDeletePanel)
	s.mux.HandleFunc("PUT /api/lab", s.handlePutLab)
	s.mux.HandleFunc("POST /api/catalog.csv", s.handleImportCatalog)

	// The verification page, which is also the printable report.
	s.mux.HandleFunc("GET /r/{id}", s.handleReportPage)
}

// ---------- reads ----------

type stateResponse struct {
	Today      lab.Date          `json:"today"`
	DataFile   string            `json:"dataFile"`
	KeyFile    string            `json:"keyFile"`
	PublicKey  string            `json:"publicKey"`
	KeyFingerp string            `json:"keyFingerprint"`
	Lab        lab.LabIdentity   `json:"lab"`
	Tests      []lab.Test        `json:"tests"`
	Panels     []lab.Panel       `json:"panels"`
	Reports    []reportSummary   `json:"reports"`
	Counts     catalogCounts     `json:"counts"`
	NoRangeTxt string            `json:"noRangeText"`
	Groups     []string          `json:"groups"`
	AgeUnits   map[string]int    `json:"ageUnits"`
	Outcomes   map[string]string `json:"outcomes"`
}

type catalogCounts struct {
	Tests        int `json:"tests"`
	WithRanges   int `json:"withRanges"`
	WithoutRange int `json:"withoutRange"`
	Qualitative  int `json:"qualitative"`
	Reports      int `json:"reports"`
	Amendments   int `json:"amendments"`
}

// reportSummary is the register list. It deliberately carries no results.
type reportSummary struct {
	ID         string      `json:"id"`
	IssuedAt   string      `json:"issuedAt"`
	Patient    string      `json:"patient"`
	Ref        string      `json:"ref"`
	Referrer   string      `json:"referrer"`
	ReportedOn lab.Date    `json:"reportedOn"`
	Summary    lab.Summary `json:"summary"`
	AmendsID   string      `json:"amendsID"`
	AmendedBy  string      `json:"amendedBy"`
	Link       string      `json:"link"`
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	out := stateResponse{
		Today:      lab.Today(),
		DataFile:   s.store.Path(),
		KeyFile:    s.store.KeyPath(),
		PublicKey:  s.store.Key().PublicBase64(),
		KeyFingerp: s.store.Key().Fingerprint(),
		Tests:      []lab.Test{},
		Panels:     []lab.Panel{},
		Reports:    []reportSummary{},
		NoRangeTxt: lab.NoRangeText,
		AgeUnits:   map[string]int{"day": 1, "month": lab.DaysPerMonth, "year": lab.DaysPerYear},
		Outcomes: map[string]string{
			string(lab.OutcomeNormal):        "Normal",
			string(lab.OutcomeLow):           "Low",
			string(lab.OutcomeHigh):          "High",
			string(lab.OutcomeNoRange):       lab.NoRangeText,
			string(lab.OutcomeRangeConflict): "Overlapping bands in the catalog",
			string(lab.OutcomeNotNumeric):    "Reported in words",
		},
	}

	s.store.Read(func(register *lab.Register) {
		out.Lab = register.Lab
		out.Tests = append(out.Tests, register.Tests...)
		out.Panels = append(out.Panels, register.Panels...)
		groups := map[string]bool{}
		for _, test := range register.Tests {
			out.Counts.Tests++
			switch {
			case test.Qualitative:
				out.Counts.Qualitative++
			case test.Configured():
				out.Counts.WithRanges++
			default:
				out.Counts.WithoutRange++
			}
			if test.Group != "" {
				groups[test.Group] = true
			}
		}
		for group := range groups {
			out.Groups = append(out.Groups, group)
		}
		// Newest first: a lab looks at today's work, not at 2019's.
		for i := len(register.Reports) - 1; i >= 0; i-- {
			report := register.Reports[i]
			entry := reportSummary{
				ID: report.ID, IssuedAt: report.IssuedAt,
				Patient: report.Patient.Name, Ref: report.Patient.Ref,
				Referrer: report.Referrer, ReportedOn: report.ReportedOn,
				Summary: report.Summary, AmendsID: report.AmendsID,
				Link: report.VerifyPath(),
			}
			if by, ok := register.AmendedBy(report.ID); ok {
				entry.AmendedBy = by.ID
			}
			if report.IsAmendment() {
				out.Counts.Amendments++
			}
			out.Counts.Reports++
			out.Reports = append(out.Reports, entry)
		}
	})
	if out.Groups == nil {
		out.Groups = []string{}
	}
	sortStrings(out.Groups)
	writeJSON(w, http.StatusOK, out)
}

func sortStrings(values []string) {
	for i := 1; i < len(values); i++ {
		for j := i; j > 0 && values[j] < values[j-1]; j-- {
			values[j], values[j-1] = values[j-1], values[j]
		}
	}
}

func (s *Server) handleGetReport(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	var report lab.Report
	var found bool
	s.store.Read(func(register *lab.Register) { report, found = register.Find(id) })
	if !found {
		writeError(w, http.StatusNotFound, fmt.Errorf("no report numbered %q is in the register", id))
		return
	}
	writeJSON(w, http.StatusOK, report)
}

// verifyResponse is what an independent verifier needs: the verdict, the exact
// bytes that were signed, the signature and the public key. Anybody can check
// the signature themselves with any Ed25519 implementation; they do not have to
// take this program's word for it.
type verifyResponse struct {
	ID        string           `json:"id"`
	Found     bool             `json:"found"`
	Result    lab.VerifyResult `json:"result"`
	Payload   string           `json:"signedPayloadBase64"`
	Signature string           `json:"signatureBase64URL"`
	PublicKey string           `json:"publicKeyBase64"`
	AmendedBy string           `json:"amendedBy"`
	How       string           `json:"howToCheckItYourself"`
}

func (s *Server) handleVerifyJSON(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	id := strings.TrimSpace(query.Get("id"))
	signature := strings.TrimSpace(query.Get("s"))

	var report lab.Report
	var found bool
	var amendedBy string
	s.store.Read(func(register *lab.Register) {
		report, found = register.Find(id)
		if by, ok := register.AmendedBy(id); ok {
			amendedBy = by.ID
		}
	})
	if !found {
		writeJSON(w, http.StatusNotFound, verifyResponse{ID: id, Found: false, Result: lab.VerifyResult{
			Outcome:     "not-found",
			Headline:    "No report with this number is in this laboratory's register.",
			Explanation: "Either the number was read wrongly, or the report was not issued by this laboratory.",
		}})
		return
	}

	out := verifyResponse{
		ID:        report.ID,
		Found:     true,
		Result:    lab.VerifyReport(report, signature, s.store.Key().Public()),
		Payload:   base64.StdEncoding.EncodeToString(report.Canonical()),
		Signature: signature,
		PublicKey: report.PublicKey,
		AmendedBy: amendedBy,
		How: "Decode signedPayloadBase64 and signatureBase64URL (base64url, unpadded), then check the Ed25519 signature against the laboratory's published public key. " +
			"Its PEM form is at /api/public-key.pem, so: openssl pkeyutl -verify -rawin -pubin -inkey lab-public-key.pem -sigfile signature.bin -in payload.bin",
	}
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleExportCatalog(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="test-catalog.csv"`)
	// The status line goes out with the first byte, so a write that fails
	// part-way can only stop. Nothing is lost: an export does not touch the
	// data file.
	s.store.Read(func(register *lab.Register) {
		_ = lab.WriteCatalogCSV(w, register.Tests)
	})
}

func (s *Server) handleExportReports(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="dispatch-register.csv"`)
	s.store.Read(func(register *lab.Register) {
		_ = lab.WriteReportsCSV(w, register.Reports)
	})
}

func (s *Server) handlePublicKey(w http.ResponseWriter, r *http.Request) {
	pem, err := s.store.Key().PEM()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "application/x-pem-file")
	w.Header().Set("Content-Disposition", `attachment; filename="lab-public-key.pem"`)
	_, _ = io.WriteString(w, pem)
}

// ---------- writes ----------

type previewResponse struct {
	Findings []lab.Finding `json:"findings"`
	Summary  lab.Summary   `json:"summary"`
	Notes    []string      `json:"notes"`
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	var draft lab.Draft
	if err := decodeBody(r, &draft); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out := previewResponse{Findings: []lab.Finding{}, Notes: []string{}}
	var err error
	s.store.Read(func(register *lab.Register) {
		var findings []lab.Finding
		var notes []string
		findings, notes, err = register.Evaluate(draft)
		out.Findings = append(out.Findings, findings...)
		out.Notes = append(out.Notes, notes...)
	})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	out.Summary = lab.Summarise(out.Findings)
	writeJSON(w, http.StatusOK, out)
}

func (s *Server) handleIssue(w http.ResponseWriter, r *http.Request) {
	var draft lab.Draft
	if err := decodeBody(r, &draft); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	clock, err := lab.ParseClock(draft.CollectedTime)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	draft.CollectedTime = clock
	if _, err := lab.ParseSex(string(draft.Patient.Sex)); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}

	var issued lab.Report
	if err := s.store.Write(func(register *lab.Register) error {
		var err error
		issued, err = register.Issue(draft, time.Now(), s.store.Key())
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, issued)
}

func (s *Server) handlePutTest(w http.ResponseWriter, r *http.Request) {
	var in lab.Test
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved lab.Test
	if err := s.store.Write(func(register *lab.Register) error {
		var err error
		saved, err = register.PutTest(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeleteTest(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if err := s.store.Write(func(register *lab.Register) error {
		if !register.RemoveTest(code) {
			return fmt.Errorf("%q is not in the test catalog", code)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": code})
}

func (s *Server) handlePutPanel(w http.ResponseWriter, r *http.Request) {
	var in lab.Panel
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	var saved lab.Panel
	if err := s.store.Write(func(register *lab.Register) error {
		var err error
		saved, err = register.PutPanel(in)
		return err
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, saved)
}

func (s *Server) handleDeletePanel(w http.ResponseWriter, r *http.Request) {
	code := strings.TrimSpace(r.URL.Query().Get("code"))
	if err := s.store.Write(func(register *lab.Register) error {
		if !register.RemovePanel(code) {
			return fmt.Errorf("%q is not a panel", code)
		}
		return nil
	}); err != nil {
		writeError(w, http.StatusNotFound, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"removed": code})
}

func (s *Server) handlePutLab(w http.ResponseWriter, r *http.Request) {
	var in lab.LabIdentity
	if err := decodeBody(r, &in); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.Write(func(register *lab.Register) error {
		in.Normalise()
		if strings.TrimSpace(in.Name) == "" {
			return fmt.Errorf("the laboratory needs a name")
		}
		register.Lab = in
		return nil
	}); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.handleState(w, r)
}

type importResponse struct {
	Tests        int      `json:"tests"`
	WithRanges   int      `json:"withRanges"`
	WithoutRange int      `json:"withoutRange"`
	Warnings     []string `json:"warnings"`
}

func (s *Server) handleImportCatalog(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		writeError(w, http.StatusRequestEntityTooLarge, fmt.Errorf("that file is too large to import: %w", err))
		return
	}
	tests, warnings, err := lab.ReadCatalogCSV(strings.NewReader(string(body)))
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.store.ReplaceCatalog(tests); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	out := importResponse{Tests: len(tests), Warnings: warnings}
	if out.Warnings == nil {
		out.Warnings = []string{}
	}
	for _, test := range tests {
		if test.Configured() {
			out.WithRanges++
		} else if !test.Qualitative {
			out.WithoutRange++
		}
	}
	writeJSON(w, http.StatusOK, out)
}

// ---------- the report and verification page ----------

type reportPage struct {
	Report      lab.Report
	Verify      lab.VerifyResult
	QR          template.HTML
	QRError     string
	AmendedBy   lab.Report
	HasAmended  bool
	Chain       []lab.Report
	Fingerprint string
	Hub         string
}

// handleReportPage serves one report, verified.
//
// The signature in the query string is not decoration: the page shows nothing
// at all without one that matches. That makes the link a capability as well as
// a proof — somebody who has not seen the QR cannot walk the report numbers and
// read other people's results off an instance that has been put on a network so
// that doctors can scan it.
func (s *Server) handleReportPage(w http.ResponseWriter, r *http.Request) {
	id := strings.TrimSpace(r.PathValue("id"))
	signature := strings.TrimSpace(r.URL.Query().Get("s"))

	var report lab.Report
	var found bool
	page := reportPage{Hub: "https://sreenivas-sadhu-prabhakara.github.io/openmsme/"}
	s.store.Read(func(register *lab.Register) {
		report, found = register.Find(id)
		if !found {
			return
		}
		page.AmendedBy, page.HasAmended = register.AmendedBy(report.ID)
		page.Chain = register.Chain(report.ID)
	})

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; base-uri 'self'; img-src 'self' data:; style-src 'self'; script-src 'self'; font-src 'self'; form-action 'self'; connect-src 'self'")

	if !found {
		w.WriteHeader(http.StatusNotFound)
		page.Verify = lab.VerifyResult{
			Outcome:     "not-found",
			Headline:    "No report with this number is in this laboratory's register.",
			Explanation: "Either the number was read wrongly, or this report was not issued by this laboratory. Telephone the laboratory before acting on it.",
		}
		s.renderPage(w, page)
		return
	}

	page.Report = report
	page.Verify = lab.VerifyReport(report, signature, s.store.Key().Public())
	page.Fingerprint = s.store.Key().Fingerprint()

	// Nothing is shown unless the signature matched the contents.
	if !page.Verify.OK && page.Verify.Outcome != lab.VerifyOtherKey {
		w.WriteHeader(http.StatusForbidden)
		page.Report = lab.Report{ID: report.ID}
		page.Chain = nil
		page.HasAmended = false
		s.renderPage(w, page)
		return
	}

	if code, err := lab.EncodeQR([]byte(report.VerifyURL())); err != nil {
		page.QRError = err.Error()
	} else {
		page.QR = template.HTML(code.SVG(170, "Verification QR for report "+report.ID))
	}
	s.renderPage(w, page)
}

func (s *Server) renderPage(w http.ResponseWriter, page reportPage) {
	if err := s.page.Execute(w, page); err != nil {
		// The status line has already gone; there is nothing useful left to
		// say to the browser.
		return
	}
}

// ---------- plumbing ----------

func decodeBody(r *http.Request, target any) error {
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return fmt.Errorf("could not read the request: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetEscapeHTML(true)
	_ = encoder.Encode(payload)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}
