package lab

import (
	"crypto/ed25519"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"strconv"
	"strings"
)

// What the signature proves, and what it does not
//
// Every issued report is signed with the lab's own Ed25519 key over a
// canonical rendering of the whole report — the number, the issue time, the
// patient, every result with the reference range and source it was measured
// against, and the amendment link. A verifier that holds the lab's public key
// can therefore establish two things, and only these two:
//
//   - the report was issued by whoever holds that lab's private key, and
//   - not one character of it has been altered since.
//
// It does not prove the clinical content is correct: a signed report can still
// carry a wrong result, a badly configured reference range or the wrong
// patient's name. It is a seal on the envelope, not a review of the letter.
//
// A QR that encodes only a URL proves nothing at all, because anyone can print
// a QR pointing at any page. The signature is the point of this file.

// Signer signs a canonical payload and names the key that signed it.
type Signer interface {
	// Sign returns the signature, base64url-encoded without padding so it is
	// safe in a URL and in a QR, and the raw public key, standard base64.
	Sign(payload []byte) (signature, publicKey string)
}

// KeyPair is the lab's signing key. The private half never leaves the machine
// and never goes into the data file or into a report.
type KeyPair struct {
	private ed25519.PrivateKey
	public  ed25519.PublicKey
}

// NewKeyPair generates a fresh signing key.
func NewKeyPair() (*KeyPair, error) {
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, fmt.Errorf("could not generate a signing key: %w", err)
	}
	return &KeyPair{private: private, public: public}, nil
}

// KeyPairFromSeed rebuilds a key from its 32-byte seed.
func KeyPairFromSeed(seed []byte) (*KeyPair, error) {
	if len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("a signing key seed is %d bytes, not %d", ed25519.SeedSize, len(seed))
	}
	private := ed25519.NewKeyFromSeed(seed)
	return &KeyPair{private: private, public: private.Public().(ed25519.PublicKey)}, nil
}

// Seed is the 32 bytes the key can be rebuilt from, written to the key file
// and to nowhere else.
func (k *KeyPair) Seed() []byte { return k.private.Seed() }

// Public is the verifying half, which is meant to be published.
func (k *KeyPair) Public() ed25519.PublicKey { return k.public }

// PublicBase64 is the public key as it is stored on a report.
func (k *KeyPair) PublicBase64() string { return base64.StdEncoding.EncodeToString(k.public) }

// Fingerprint is a short, readable form of the public key for printing on the
// report and publishing on the lab's own board, so a reader can tell at a
// glance that two reports were signed by the same lab.
func (k *KeyPair) Fingerprint() string { return Fingerprint(k.public) }

// PEM is the public key in the standard SPKI form, so anybody can verify a
// report with ordinary tools rather than with this program.
func (k *KeyPair) PEM() (string, error) {
	der, err := x509.MarshalPKIXPublicKey(k.public)
	if err != nil {
		return "", err
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})), nil
}

// Sign implements Signer.
func (k *KeyPair) Sign(payload []byte) (string, string) {
	signature := ed25519.Sign(k.private, payload)
	return base64.RawURLEncoding.EncodeToString(signature), k.PublicBase64()
}

// Fingerprint renders a public key as eight hex pairs, grouped.
func Fingerprint(public ed25519.PublicKey) string {
	if len(public) == 0 {
		return ""
	}
	sum := sha256.Sum256(public)
	hexed := hex.EncodeToString(sum[:8])
	var parts []string
	for i := 0; i < len(hexed); i += 4 {
		parts = append(parts, strings.ToUpper(hexed[i:i+4]))
	}
	return strings.Join(parts, "-")
}

// Canonical renders the report as the exact bytes that are signed.
//
// Every field is written as name, byte length and value, so no value can be
// made to look like a field boundary: a patient called "x;name=4:Jane" encodes
// as one 14-byte value and cannot be read as anything else. Without the length
// prefix a canonical form built by joining fields is forgeable by typing
// separators into a text field, which is the classic way a signature scheme is
// defeated without touching the cryptography.
//
// The signature does not cover itself or the public key. It covers everything
// else that is printed.
func (r Report) Canonical() []byte {
	var b strings.Builder
	b.WriteString("openmsme-lab-report/1\n")

	field := func(name, value string) {
		b.WriteString(name)
		b.WriteByte('=')
		b.WriteString(strconv.Itoa(len(value)))
		b.WriteByte(':')
		b.WriteString(value)
		b.WriteString(";\n")
	}

	field("id", r.ID)
	field("serial", strconv.Itoa(r.Serial))
	field("issuedAt", r.IssuedAt)
	field("labName", r.Lab.Name)
	field("labAddress", r.Lab.Address)
	field("labRegistrationLabel", r.Lab.RegistrationLabel)
	field("labRegistrationNumber", r.Lab.RegistrationNumber)
	field("pathologist", r.Lab.Pathologist)
	field("pathologistQuals", r.Lab.PathologistQuals)
	field("pathologistReg", r.Lab.PathologistReg)
	field("patientName", r.Patient.Name)
	field("patientRef", r.Patient.Ref)
	field("patientSex", string(r.Patient.Sex))
	field("patientAgeDays", strconv.Itoa(r.Patient.AgeDays))
	field("patientAgeKnown", strconv.FormatBool(r.Patient.AgeKnown))
	field("sampleType", r.SampleType)
	field("referrer", r.Referrer)
	field("collectedOn", r.CollectedOn.String())
	field("collectedTime", r.CollectedTime)
	field("receivedOn", r.ReceivedOn.String())
	field("reportedOn", r.ReportedOn.String())
	field("amendsID", r.AmendsID)
	field("amendsIssuedAt", r.AmendsIssuedAt)
	field("amendmentReason", r.AmendmentReason)
	field("amendment", strconv.Itoa(r.Amendment))
	field("comment", r.Comment)
	field("findings", strconv.Itoa(len(r.Findings)))
	for i, f := range r.Findings {
		prefix := "finding" + strconv.Itoa(i) + "."
		field(prefix+"code", f.TestCode)
		field(prefix+"name", f.TestName)
		field(prefix+"unit", f.Unit)
		field(prefix+"method", f.Method)
		field(prefix+"value", f.Value)
		field(prefix+"outcome", string(f.Outcome))
		field(prefix+"range", f.RangeText)
		field(prefix+"rangeBand", f.RangeBand)
		field(prefix+"rangeSource", f.RangeSource)
		field(prefix+"rangeNote", f.RangeNote)
	}
	field("notes", strconv.Itoa(len(r.Notes)))
	for i, n := range r.Notes {
		field("note"+strconv.Itoa(i), n)
	}
	return []byte(b.String())
}

// Digest is the SHA-256 of the canonical form, printed on the report so a
// reader can compare two copies of the same report without any cryptography at
// all.
func (r Report) Digest() string {
	sum := sha256.Sum256(r.Canonical())
	return hex.EncodeToString(sum[:])
}

// VerifyOutcome is the verdict on a report presented for verification.
type VerifyOutcome string

const (
	// VerifyValid — the signature matches this report's contents and the key
	// is the one this instance holds.
	VerifyValid VerifyOutcome = "valid"
	// VerifyAltered — a well-formed signature that does not match the
	// contents. Either the report was altered after it was signed, or the
	// signature belongs to a different report.
	VerifyAltered VerifyOutcome = "altered-or-wrong-signature"
	// VerifyOtherKey — the signature matches the report, but it was made with
	// a key this instance does not hold. That is what a key rotation looks
	// like, and also what an impostor's own key looks like, so it is reported
	// as neither valid nor altered.
	VerifyOtherKey VerifyOutcome = "signed-by-another-key"
	// VerifyUnreadable — the signature or key was not well-formed.
	VerifyUnreadable VerifyOutcome = "unreadable"
)

// VerifyResult is the verdict and the words to show with it.
type VerifyResult struct {
	Outcome     VerifyOutcome `json:"outcome"`
	OK          bool          `json:"ok"`
	Headline    string        `json:"headline"`
	Explanation string        `json:"explanation"`
	Fingerprint string        `json:"fingerprint"`
	Digest      string        `json:"digest"`
}

// VerifyReport checks a presented signature against a report's canonical form.
//
// signature is what arrived with the request — from the QR, not from the
// stored report — so a stored report whose signature field was tampered with
// cannot pass itself off as verified. expected is the public key this instance
// holds; pass nil if there is none.
func VerifyReport(report Report, signature string, expected ed25519.PublicKey) VerifyResult {
	raw, err := decodeSignature(signature)
	if err != nil {
		return VerifyResult{
			Outcome:     VerifyUnreadable,
			Headline:    "This link does not carry a readable signature.",
			Explanation: err.Error(),
			Digest:      report.Digest(),
		}
	}
	signedBy, err := base64.StdEncoding.DecodeString(strings.TrimSpace(report.PublicKey))
	if err != nil || len(signedBy) != ed25519.PublicKeySize {
		return VerifyResult{
			Outcome:     VerifyUnreadable,
			Headline:    "This report does not record a readable signing key.",
			Explanation: "The report's stored public key is missing or malformed, so nothing can be checked against it.",
			Digest:      report.Digest(),
		}
	}
	public := ed25519.PublicKey(signedBy)
	payload := report.Canonical()

	if !ed25519.Verify(public, payload, raw) {
		return VerifyResult{
			Outcome:  VerifyAltered,
			Headline: "This does NOT match the lab's record.",
			Explanation: "The signature in the link does not match the contents of the report stored under this number. " +
				"Either the report has been altered since it was signed, or the signature was copied from a different report. " +
				"Telephone the laboratory before acting on it.",
			Fingerprint: Fingerprint(public),
			Digest:      report.Digest(),
		}
	}

	if len(expected) == 0 || subtle.ConstantTimeCompare(expected, public) != 1 {
		return VerifyResult{
			Outcome:  VerifyOtherKey,
			Headline: "Signed, but by a key this laboratory does not currently hold.",
			Explanation: "The signature matches the contents of the report, so the report is internally consistent — but the key that signed it is not the key this instance holds. " +
				"That is what a laboratory's key rotation looks like, and it is also what somebody else's key looks like. " +
				"Compare the fingerprint below against the one the laboratory publishes before relying on it.",
			Fingerprint: Fingerprint(public),
			Digest:      report.Digest(),
		}
	}

	return VerifyResult{
		Outcome:  VerifyValid,
		OK:       true,
		Headline: "This report came from this laboratory and has not been altered.",
		Explanation: "The signature matches the contents of the report, character for character, and was made with the key this laboratory holds. " +
			"This proves where the report came from and that nothing in it has been changed. It does not prove the clinical content is correct.",
		Fingerprint: Fingerprint(public),
		Digest:      report.Digest(),
	}
}

// decodeSignature reads the signature from a URL, accepting both the unpadded
// base64url form the tool writes and ordinary base64 in case it has been
// copied through something that re-encoded it.
func decodeSignature(signature string) ([]byte, error) {
	s := strings.TrimSpace(signature)
	if s == "" {
		return nil, fmt.Errorf("no signature was presented with the report number")
	}
	for _, encoding := range []*base64.Encoding{
		base64.RawURLEncoding, base64.URLEncoding, base64.StdEncoding, base64.RawStdEncoding,
	} {
		if raw, err := encoding.DecodeString(s); err == nil && len(raw) == ed25519.SignatureSize {
			return raw, nil
		}
	}
	return nil, fmt.Errorf("the signature is not %d bytes of base64", ed25519.SignatureSize)
}
