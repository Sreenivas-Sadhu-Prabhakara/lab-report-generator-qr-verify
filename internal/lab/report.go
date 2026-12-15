package lab

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

// LabIdentity is everything the lab prints at the top of its own report. Every
// field is the lab's own text; this tool asserts nothing about accreditation,
// licensing or qualifications on the lab's behalf.
type LabIdentity struct {
	Name    string `json:"name"`
	Address string `json:"address"`
	Phone   string `json:"phone"`
	Email   string `json:"email"`

	// RegistrationLabel and RegistrationNumber are whatever the lab is
	// registered or accredited as, in the lab's own words — an NABL
	// accreditation number, a DOH licence to operate, a municipal
	// registration. The tool prints what is typed and checks nothing.
	RegistrationLabel  string `json:"registrationLabel"`
	RegistrationNumber string `json:"registrationNumber"`

	Pathologist      string `json:"pathologist"`
	PathologistQuals string `json:"pathologistQuals"`
	PathologistReg   string `json:"pathologistReg"`

	// BaseURL is where this instance is reachable from the phone that will
	// scan the QR. It goes into the QR and nowhere else; the tool never
	// contacts it.
	BaseURL string `json:"baseURL"`

	// IDPrefix starts every report number, so two labs' numbers do not look
	// alike.
	IDPrefix string `json:"idPrefix"`

	Footer string `json:"footer"`
}

// Normalise trims the identity and supplies the one default that has to exist.
func (l *LabIdentity) Normalise() {
	l.Name = strings.TrimSpace(l.Name)
	l.BaseURL = strings.TrimRight(strings.TrimSpace(l.BaseURL), "/")
	l.IDPrefix = strings.ToUpper(strings.TrimSpace(l.IDPrefix))
	if l.IDPrefix == "" {
		l.IDPrefix = "LAB"
	}
}

// PatientRecord is the patient as the report records them. It is health data
// about a named person and it never leaves the machine the tool runs on.
type PatientRecord struct {
	Name string `json:"name"`
	// Ref is the lab's own number for this patient or this bill.
	Ref string `json:"ref"`
	Sex Sex    `json:"sex"`

	AgeDays  int  `json:"ageDays"`
	AgeKnown bool `json:"ageKnown"`
}

// Engine returns the patient as the flagging engine sees them.
func (p PatientRecord) Engine() Patient {
	return Patient{Sex: p.Sex, AgeDays: p.AgeDays, AgeKnown: p.AgeKnown}
}

// AgeText prints the age for the report.
func (p PatientRecord) AgeText() string { return p.Engine().AgeText() }

// ResultEntry is one typed result on its way in.
type ResultEntry struct {
	TestCode string `json:"testCode"`
	Value    string `json:"value"`
	Note     string `json:"note"`
}

// Draft is a report being entered. It is not a record of anything: nothing is
// stored and nothing is signed until it is issued.
type Draft struct {
	Patient       PatientRecord `json:"patient"`
	SampleType    string        `json:"sampleType"`
	Referrer      string        `json:"referrer"`
	CollectedOn   Date          `json:"collectedOn"`
	CollectedTime string        `json:"collectedTime"`
	ReceivedOn    Date          `json:"receivedOn"`
	ReportedOn    Date          `json:"reportedOn"`
	Results       []ResultEntry `json:"results"`
	Comment       string        `json:"comment"`

	// AmendsID and AmendmentReason turn an issue into an amendment. A report
	// is never edited: a correction is a new report that says what it
	// corrects and why.
	AmendsID        string `json:"amendsID"`
	AmendmentReason string `json:"amendmentReason"`
}

// Report is an issued report: a legally significant record. Once it is in the
// register it is never changed, never re-dated and never deleted — there is no
// method in this package that does any of those things. A correction is a new
// report with AmendsID set, and the original stays exactly as it was issued.
type Report struct {
	ID       string `json:"id"`
	Serial   int    `json:"serial"`
	IssuedAt string `json:"issuedAt"` // RFC3339, from this machine's clock

	// Lab is a snapshot taken at issue. A lab that later changes its address
	// or its pathologist does not change what an old report said.
	Lab LabIdentity `json:"lab"`

	Patient       PatientRecord `json:"patient"`
	SampleType    string        `json:"sampleType"`
	Referrer      string        `json:"referrer"`
	CollectedOn   Date          `json:"collectedOn"`
	CollectedTime string        `json:"collectedTime"`
	ReceivedOn    Date          `json:"receivedOn"`
	ReportedOn    Date          `json:"reportedOn"`

	// Findings are frozen at issue, reference range text and all, so editing
	// the catalog afterwards cannot change what a report said.
	Findings []Finding `json:"findings"`
	Summary  Summary   `json:"summary"`
	Notes    []string  `json:"notes"`
	Comment  string    `json:"comment"`

	AmendsID        string `json:"amendsID"`
	AmendsIssuedAt  string `json:"amendsIssuedAt"`
	AmendmentReason string `json:"amendmentReason"`
	Amendment       int    `json:"amendment"` // 0 for an original, 1 for the first correction

	PublicKey string `json:"publicKey"` // base64 raw Ed25519 key that signed this
	Signature string `json:"signature"` // base64url, unpadded, as it goes in the QR
}

// IssuedPrint renders the issue time the way a report prints it. The stored
// form stays RFC3339, because that is what is signed and what sorts.
func (r Report) IssuedPrint() string {
	t, err := time.Parse(time.RFC3339, r.IssuedAt)
	if err != nil {
		return r.IssuedAt
	}
	return t.Format("02 Jan 2006, 15:04")
}

// AmendsIssuedPrint is the same for the report this one corrects.
func (r Report) AmendsIssuedPrint() string {
	t, err := time.Parse(time.RFC3339, r.AmendsIssuedAt)
	if err != nil {
		return r.AmendsIssuedAt
	}
	return t.Format("02 Jan 2006, 15:04")
}

// IsAmendment reports whether this report corrects an earlier one.
func (r Report) IsAmendment() bool { return strings.TrimSpace(r.AmendsID) != "" }

// VerifyPath is the path the QR points at, relative to the lab's base URL.
func (r Report) VerifyPath() string {
	return "/r/" + r.ID + "?s=" + r.Signature
}

// VerifyURL is the full address encoded in the QR.
func (r Report) VerifyURL() string {
	base := strings.TrimRight(r.Lab.BaseURL, "/")
	return base + r.VerifyPath()
}

// Register is everything the tool stores: the lab's identity, its catalog, and
// its reports. Reports are append-only.
type Register struct {
	Lab        LabIdentity `json:"lab"`
	Tests      []Test      `json:"tests"`
	Panels     []Panel     `json:"panels"`
	Reports    []Report    `json:"reports"`
	NextSerial int         `json:"nextSerial"`
}

// NewRegister starts a lab off with the starter catalog — names and units
// only, with no reference range anywhere in it.
func NewRegister() *Register {
	r := &Register{
		Lab:        LabIdentity{IDPrefix: "LAB", BaseURL: "http://127.0.0.1:8080"},
		Tests:      StarterTests(),
		Panels:     StarterPanels(),
		Reports:    []Report{},
		NextSerial: 1,
	}
	r.Normalise()
	return r
}

// Normalise tidies a register loaded from disk.
func (r *Register) Normalise() {
	r.Lab.Normalise()
	if r.Tests == nil {
		r.Tests = []Test{}
	}
	if r.Panels == nil {
		r.Panels = []Panel{}
	}
	if r.Reports == nil {
		r.Reports = []Report{}
	}
	for i := range r.Tests {
		r.Tests[i].Normalise()
	}
	sort.SliceStable(r.Tests, func(i, j int) bool {
		if r.Tests[i].Group != r.Tests[j].Group {
			return r.Tests[i].Group < r.Tests[j].Group
		}
		return r.Tests[i].Code < r.Tests[j].Code
	})
	if r.NextSerial < 1 {
		r.NextSerial = 1
	}
	for _, report := range r.Reports {
		if report.Serial >= r.NextSerial {
			r.NextSerial = report.Serial + 1
		}
	}
}

// ByCode indexes the catalog.
func (r *Register) ByCode() map[string]Test {
	index := make(map[string]Test, len(r.Tests))
	for _, t := range r.Tests {
		index[t.Code] = t
	}
	return index
}

// PutTest adds or replaces one catalog entry. The catalog is configuration,
// not a record, so it is editable — but an edit never reaches a report that
// has already been issued, because a report freezes its findings.
func (r *Register) PutTest(t Test) (Test, error) {
	t.Normalise()
	if err := t.Validate(); err != nil {
		return Test{}, err
	}
	for i := range r.Tests {
		if r.Tests[i].Code == t.Code {
			r.Tests[i] = t
			r.Normalise()
			return t, nil
		}
	}
	r.Tests = append(r.Tests, t)
	r.Normalise()
	return t, nil
}

// RemoveTest takes an entry out of the catalog. Reports that used it keep
// their own frozen copy of everything they printed.
func (r *Register) RemoveTest(code string) bool {
	code = strings.ToUpper(strings.TrimSpace(code))
	for i := range r.Tests {
		if r.Tests[i].Code == code {
			r.Tests = append(r.Tests[:i], r.Tests[i+1:]...)
			for j := range r.Panels {
				kept := r.Panels[j].Tests[:0]
				for _, c := range r.Panels[j].Tests {
					if strings.ToUpper(strings.TrimSpace(c)) != code {
						kept = append(kept, c)
					}
				}
				r.Panels[j].Tests = kept
			}
			return true
		}
	}
	return false
}

// PutPanel adds or replaces a panel.
func (r *Register) PutPanel(p Panel) (Panel, error) {
	p.Code = strings.ToUpper(strings.TrimSpace(p.Code))
	p.Name = strings.TrimSpace(p.Name)
	for i, code := range p.Tests {
		p.Tests[i] = strings.ToUpper(strings.TrimSpace(code))
	}
	if err := p.Validate(r.ByCode()); err != nil {
		return Panel{}, err
	}
	for i := range r.Panels {
		if r.Panels[i].Code == p.Code {
			r.Panels[i] = p
			return p, nil
		}
	}
	r.Panels = append(r.Panels, p)
	return p, nil
}

// RemovePanel takes a panel out.
func (r *Register) RemovePanel(code string) bool {
	code = strings.ToUpper(strings.TrimSpace(code))
	for i := range r.Panels {
		if r.Panels[i].Code == code {
			r.Panels = append(r.Panels[:i], r.Panels[i+1:]...)
			return true
		}
	}
	return false
}

// Find returns an issued report by its number.
func (r *Register) Find(id string) (Report, bool) {
	id = strings.ToUpper(strings.TrimSpace(id))
	for _, report := range r.Reports {
		if strings.ToUpper(report.ID) == id {
			return report, true
		}
	}
	return Report{}, false
}

// AmendedBy returns the report that corrects the one given, if there is one.
// Nothing is written on the original when it is superseded — that would be an
// edit to a record — so the relationship is read back out of the register
// instead.
func (r *Register) AmendedBy(id string) (Report, bool) {
	id = strings.ToUpper(strings.TrimSpace(id))
	for _, report := range r.Reports {
		if strings.ToUpper(report.AmendsID) == id {
			return report, true
		}
	}
	return Report{}, false
}

// Chain returns the whole amendment chain a report belongs to, oldest first.
func (r *Register) Chain(id string) []Report {
	start, ok := r.Find(id)
	if !ok {
		return nil
	}
	// Walk back to the original.
	for start.IsAmendment() {
		previous, ok := r.Find(start.AmendsID)
		if !ok {
			break
		}
		start = previous
	}
	chain := []Report{start}
	for {
		next, ok := r.AmendedBy(chain[len(chain)-1].ID)
		if !ok {
			return chain
		}
		chain = append(chain, next)
	}
}

// Evaluate applies the catalog to a draft without storing or signing anything,
// which is what the result-entry screen shows while the results are typed.
func (r *Register) Evaluate(draft Draft) ([]Finding, []string, error) {
	index := r.ByCode()
	findings := make([]Finding, 0, len(draft.Results))
	seen := map[string]bool{}
	var notes []string
	for _, entry := range draft.Results {
		code := strings.ToUpper(strings.TrimSpace(entry.TestCode))
		if code == "" {
			continue
		}
		if strings.TrimSpace(entry.Value) == "" {
			continue // a blank line in the form is not a result
		}
		if seen[code] {
			return nil, nil, fmt.Errorf("%s appears twice on this report", code)
		}
		seen[code] = true
		test, ok := index[code]
		if !ok {
			return nil, nil, fmt.Errorf("%q is not in the test catalog", entry.TestCode)
		}
		finding := Evaluate(test, entry.Value, draft.Patient.Engine())
		finding.RangeNote = strings.TrimSpace(strings.TrimSpace(finding.RangeNote) + " " + strings.TrimSpace(entry.Note))
		findings = append(findings, finding)
	}
	summary := Summarise(findings)
	if summary.NoRange > 0 {
		notes = append(notes, fmt.Sprintf("%d result(s) on this report have no reference range configured in the catalog and carry no high or low flag.", summary.NoRange))
	}
	if summary.Conflicts > 0 {
		notes = append(notes, fmt.Sprintf("%d result(s) matched more than one reference band, so no flag was applied. Correct the overlapping bands in the catalog.", summary.Conflicts))
	}
	return findings, notes, nil
}

// Issue signs a draft and appends it to the register.
//
// This is the only way a report enters the register, and there is no way for
// one to leave it or change afterwards. Issue refuses to back-date: the issue
// time comes from the machine's clock, not from the draft, and a clock that has
// gone behind the last report issued is an error rather than something to
// quietly accept.
func (r *Register) Issue(draft Draft, now time.Time, signer Signer) (Report, error) {
	if signer == nil {
		return Report{}, fmt.Errorf("no signing key is loaded, so no report can be issued")
	}
	draft.Patient.Name = strings.TrimSpace(draft.Patient.Name)
	if draft.Patient.Name == "" {
		return Report{}, fmt.Errorf("a report needs the patient's name")
	}
	if strings.TrimSpace(r.Lab.Name) == "" {
		return Report{}, fmt.Errorf("set the lab's name under Lab details before issuing a report")
	}
	if strings.TrimSpace(r.Lab.BaseURL) == "" {
		return Report{}, fmt.Errorf("set the address this instance is reachable at before issuing a report: it is what the QR points to")
	}

	findings, notes, err := r.Evaluate(draft)
	if err != nil {
		return Report{}, err
	}
	if len(findings) == 0 {
		return Report{}, fmt.Errorf("a report needs at least one result")
	}

	issuedAt := now.Format(time.RFC3339)
	if len(r.Reports) > 0 {
		last := r.Reports[len(r.Reports)-1]
		if lastAt, err := time.Parse(time.RFC3339, last.IssuedAt); err == nil && now.Before(lastAt) {
			return Report{}, fmt.Errorf("this machine's clock reads %s, which is before report %s was issued at %s; reports are append-only and cannot be back-dated, so correct the clock first",
				issuedAt, last.ID, last.IssuedAt)
		}
	}

	today := NewDate(now.Year(), now.Month(), now.Day())
	if draft.ReportedOn.Zero() {
		draft.ReportedOn = today
	}
	if err := checkDates(draft, today); err != nil {
		return Report{}, err
	}

	report := Report{
		Serial:        r.NextSerial,
		IssuedAt:      issuedAt,
		Lab:           r.Lab,
		Patient:       draft.Patient,
		SampleType:    strings.TrimSpace(draft.SampleType),
		Referrer:      strings.TrimSpace(draft.Referrer),
		CollectedOn:   draft.CollectedOn,
		CollectedTime: strings.TrimSpace(draft.CollectedTime),
		ReceivedOn:    draft.ReceivedOn,
		ReportedOn:    draft.ReportedOn,
		Findings:      findings,
		Summary:       Summarise(findings),
		Notes:         notes,
		Comment:       strings.TrimSpace(draft.Comment),
	}
	if report.Notes == nil {
		report.Notes = []string{}
	}
	report.ID = fmt.Sprintf("%s-%d-%05d", r.Lab.IDPrefix, now.Year(), report.Serial)
	if _, taken := r.Find(report.ID); taken {
		return Report{}, fmt.Errorf("report number %s is already in the register", report.ID)
	}

	if amends := strings.TrimSpace(draft.AmendsID); amends != "" {
		original, ok := r.Find(amends)
		if !ok {
			return Report{}, fmt.Errorf("report %s is not in the register, so it cannot be amended", amends)
		}
		if existing, already := r.AmendedBy(original.ID); already {
			return Report{}, fmt.Errorf("report %s has already been amended by %s; amend %s instead, so the chain stays in one line",
				original.ID, existing.ID, existing.ID)
		}
		if strings.TrimSpace(draft.AmendmentReason) == "" {
			return Report{}, fmt.Errorf("an amended report has to say why it was amended")
		}
		report.AmendsID = original.ID
		report.AmendsIssuedAt = original.IssuedAt
		report.AmendmentReason = strings.TrimSpace(draft.AmendmentReason)
		report.Amendment = original.Amendment + 1
	}

	signature, publicKey := signer.Sign(report.Canonical())
	report.Signature = signature
	report.PublicKey = publicKey

	r.Reports = append(r.Reports, report)
	r.NextSerial = report.Serial + 1
	return report, nil
}

// checkDates refuses the date mistakes that matter on a clinical record: a
// sample collected after it was received, a report dated before the sample was
// taken, and anything dated in the future.
func checkDates(draft Draft, today Date) error {
	if !draft.CollectedOn.Zero() && draft.CollectedOn.After(today) {
		return fmt.Errorf("the collection date %s is in the future", draft.CollectedOn)
	}
	if !draft.ReceivedOn.Zero() && draft.ReceivedOn.After(today) {
		return fmt.Errorf("the date the sample was received, %s, is in the future", draft.ReceivedOn)
	}
	if draft.ReportedOn.After(today) {
		return fmt.Errorf("the report date %s is in the future", draft.ReportedOn)
	}
	if !draft.CollectedOn.Zero() && !draft.ReceivedOn.Zero() && draft.ReceivedOn.Before(draft.CollectedOn) {
		return fmt.Errorf("the sample was received on %s, before it was collected on %s", draft.ReceivedOn, draft.CollectedOn)
	}
	if !draft.CollectedOn.Zero() && draft.ReportedOn.Before(draft.CollectedOn) {
		return fmt.Errorf("the report is dated %s, before the sample was collected on %s", draft.ReportedOn, draft.CollectedOn)
	}
	return nil
}
