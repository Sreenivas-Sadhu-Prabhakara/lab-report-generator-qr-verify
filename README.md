# Lab Report Generator &amp; QR Verify

A free, single-binary lab report generator for small diagnostic laboratories, with a QR that **actually verifies the report** — because it carries an Ed25519 signature over the report's contents, not just a web address.

It runs on your own machine, serves a small web interface from the binary itself, and stores everything in two local files. It makes **no outbound network call of any kind**.

Part of [Open MSME](https://sreenivas-sadhu-prabhakara.github.io/openmsme/) — free, open-source tools for micro and small businesses in India and the Philippines.
Explainer site: <https://sreenivas-sadhu-prabhakara.github.io/lab-report-generator-qr-verify/>

## What it does

A small laboratory types its reports in a word processor, with reference ranges copied from whatever was to hand, and a doctor holding one of those reports has no way to tell it from a forgery — a lab report is a letterhead and a table, and anyone can print both. Reports circulate as photographs on messaging apps, where a picture of a page can be edited in a minute.

So this tool does four things.

### 1. It signs every report, and the QR carries the signature

On first run it generates an **Ed25519** key pair into a key file of its own. Every issued report is signed over a canonical rendering of the *whole* report: the number, the issue time, the laboratory, the patient, every result with the reference range and the source it was measured against, the comment and the amendment link. The QR encodes the laboratory's own address, the report number and that signature.

The verification page checks the signature against the stored report, so verification does not rest on trusting whoever served the page:

- change one digit of one result in the stored data and the signature stops matching — the page says so and shows nothing;
- copy a genuine QR onto a different report and it will not match that report's contents;
- sign with your own key instead and the fingerprint is not the laboratory's — reported as its own answer, neither valid nor altered.

**What the signature proves:** the report came from the holder of that laboratory's signing key, and not one character has been altered since it was signed.
**What it does not prove:** that the result is clinically correct, that the right sample was tested, or that the reference ranges used were the right ones. It is a seal on the envelope, not a review of the letter — and the verification page says exactly that, every time.

You do not have to take this program's word for it either. `GET /api/verify?id=…&s=…` returns the exact bytes that were signed, the signature and the public key; `GET /api/public-key.pem` serves the key in standard PEM, so:

```sh
openssl pkeyutl -verify -rawin -pubin -inkey lab-public-key.pem \
    -sigfile signature.bin -in payload.bin
```

### 2. It ships no reference range for any test

A reference interval is not a fact about human biology that a program can look up. It is a property of a particular measurement on a particular analyser with a particular reagent lot, verified against a particular local population — which is why two laboratories on the same street legitimately print different ranges for the same test, and why a range must be re-verified when the method changes.

So this repository contains **no reference interval for any test**. The starter catalog is about forty-five common tests with their **names, units and print precisions** — matters of nomenclature, not clinical claims. You enter your own ranges, and **every band must name its source**; the tool refuses a band without one and prints the source beside the range on the report.

Until you do, every such test reports as `no range configured` in the reference-range column, on screen and on paper, with no high or low flag and a note at the foot of the report counting how many results are in that state. A blank cell reads as "within normal limits" to anybody looking at it. There is a test in this repository that fails if a result with no configured range is ever reported as normal.

### 3. The flagging engine

Deciding *which* band applies to *this* patient is where the errors hide. Every rule below is covered by table-driven tests in `internal/lab/flag_test.go`:

- **Age bands are half-open.** From is included, to is excluded, so bands written 0–1 year and 1–5 years meet exactly, with no overlap and no gap, and a child on their first birthday lands in the second band.
- **A newborn is not an unrecorded age.** Nought days old selects the neonatal band; an age nobody wrote down selects nothing, and every age-banded test on that report says so.
- **Limits are inclusive or exclusive, one end at a time.** `13.0 – 17.0` means 13.0 is normal; `< 200` means 200 is already out. It decides the flag on every patient sitting on the boundary.
- **A band for the patient's own sex beats an any-sex band**, and a sex nobody recorded cannot select a sex-specific band.
- **Two bands that both match is a catalog error, not a coin toss.** The engine names both and applies no flag.
- **A result that is not a number is never flagged.** Qualitative tests print beside the expected value; a numeric test given `trace` or `< 0.01` is reported as entered and marked not numeric.

Comparisons use **exact decimal arithmetic**, never binary floating point: a haemoglobin of exactly 13.0 against a lower limit of 13.0 comes out normal on every machine, every time.

### 4. Reports are records, so they are append-only

An issued report is never edited, never re-dated and never deleted — no code in this tool does any of those things. A correction is a **new report** that names the one it corrects and says why; the original stays in the register exactly as issued and still verifies.

Nothing is written onto the original when it is superseded, because that would itself be an edit. The relationship is read back out of the register, so the original's verification page shows, in red: *this report has been amended, a corrected report was issued on this date, do not act on this copy.* Whoever is holding the old photograph is the person who most needs to know.

The tool will not back-date either: the issue time comes from the machine's clock, and a clock that has gone behind the last report issued is an error the laboratory is told to correct.

## A worked example

A 47-year-old man. The laboratory has entered its own haemoglobin ranges from the analyser insert, and has not yet entered any for the leucocyte or platelet counts.

```
SLDC-2026-00001                          Sri Lakshmi Diagnostic Centre
Ramesh Kumar · OP-4417 · Male · 47 years · referred by Dr S Prakash
Collected 15 Dec 2026 at 08:15 · reported 15 Dec 2026

INVESTIGATION            RESULT   UNIT     FLAG   REFERENCE RANGE
Haemoglobin                11.2   g/dL     LOW    13.0 – 17.0
                                                  Male, 18 years and over
                                                  Source: Sysmex XN-550 reagent insert rev 2024-03
Total leucocyte count       9.4   10^9/L    —     no range configured
Platelet count              250   10^9/L    —     no range configured

NOTES
· 2 result(s) on this report have no reference range configured in the
  catalog and carry no high or low flag.
```

The same patient's 12.5 would read LOW against that male band and **normal** against the laboratory's female band, which is why band selection has to be explicit. A result of exactly 13.0 reads normal, because that laboratory marked its lower limit inclusive.

## Who it's for

Small diagnostic laboratories, collection centres and polyclinics in **India** and the **Philippines** — where the person entering results is also the person at the counter, and the reporting software is a word-processor template somebody copied from somewhere.

## The named rules it implements

Three real instruments govern this work. This tool **names them and stops there**: it does not reproduce their text, does not cite clause numbers, and does not certify that anything printed with it complies with them.

| Instrument | What it is | What this tool does about it |
| --- | --- | --- |
| **ISO 15189** (current edition ISO 15189:2022) | The international standard for medical laboratories — requirements for quality and competence. | Shapes why reference intervals are the laboratory's own to establish, verify and review. Nothing of it is quoted here; read the current edition. |
| **NABL 112** | The National Accreditation Board for Testing and Calibration Laboratories' specific criteria for medical laboratories, in India. | Named as where to look for what an accredited Indian laboratory's report must contain. The tool checks nothing and claims nothing on your behalf. |
| **DOH licensing of clinical laboratories** (Philippines) | Clinical laboratories are licensed by the Department of Health, which also runs the national reference laboratories. | The licence label and number are free-text fields you fill in. What must appear on a report is set by the Department's current issuances — **check current rules**. |

Every registration or accreditation label on the letterhead is a field you type, labelled *check current rules*, because what a laboratory may print about its accreditation is a matter between the laboratory and its regulator.

## Install and run

One binary, nothing outside the Go standard library. Go 1.25 or later:

```sh
# build it once, then run the binary anywhere
go build -o lab-report-generator-qr-verify .
./lab-report-generator-qr-verify

# or run it straight from the source directory
go run .

# choose a different port, data file or key file
./lab-report-generator-qr-verify -addr 127.0.0.1:8137 \
    -data ~/lab/reports.json -key ~/lab/signing-key.json

# the checks
gofmt -l .
go vet ./...
go test ./...
```

Then open <http://127.0.0.1:8080/>. It binds to the loopback address, so it is not reachable from your network unless you deliberately change `-addr`.

Start under **Laboratory details**: the name, the address, and the address this instance is reachable at — that last one goes into every QR, so it must be something the phone scanning it can reach. Then give your tests their reference ranges, one at a time or by exporting the catalog as a CSV, filling in the range columns from your inserts and importing it back.

## What it stores, and exactly who can read it

**Two files, deliberately.**

**The data file** (`-data`, default `./lab-report-generator-qr-verify-data.json`) holds the laboratory's details, its catalog and every report it has issued — patients' names and their results. That is health data about named people. It is written owner-only (mode `0600`), atomically, and never leaves the machine.

It can be read by:

- the operating-system account that runs this tool;
- anybody with administrator or root access to that machine;
- anybody who can open a terminal on that machine while that account is logged in;
- anybody holding a copy of a backup that includes the file.

**Nobody else.** There is no account, no server, no cloud, and no outbound connection of any kind: no telemetry, no analytics, no update check, no third-party script and no third-party font.

**The key file** (`-key`, default `./lab-signing-key.json`) holds the signing key. It is the laboratory's identity: anybody who copies it can issue reports that verify as yours. It is a separate file so it can be kept out of the backup that gets emailed around. Both files are in this repository's `.gitignore`.

The public half is meant to be published. Its fingerprint is printed on every report and shown in the interface — put it on your board, so a doctor can tell a report of yours from a report claiming to be yours.

**A link with a valid signature shows the report.** That is the point: a doctor scans the QR and reads the result. It also means anybody holding the QR can read it, exactly as anybody holding the paper can. Without a valid signature the page shows nothing at all, so report numbers cannot be walked on an instance that has been put on a network.

## Scope and accuracy — what it does NOT do

- **It ships no reference interval, for any test, in any population.** Not one. This is the point of the tool, not an omission.
- **No critical-value or panic-value limits.** A critical limit is even more laboratory-specific than a reference interval; shipping a plausible one would be the same mistake in a more dangerous place.
- **It does not interpret.** No "suggestive of", no diagnosis, no delta checks against a previous result, no calculated indices. It compares against the range you set.
- **It is not an analyser interface.** Results are typed in. No HL7, no ASTM, no LIS link, no instrument driver.
- **It does not write PDF files.** The report page prints through your browser, which is also how you save it as a PDF — the verification banner and navigation are left off the paper.
- **It does not check compliance with anything.** Naming ISO 15189, NABL 112 or DOH licensing is not a claim that a report printed from this tool satisfies them.
- **No users, roles or passwords.** It binds to loopback and trusts whoever is at the keyboard — right for a machine behind the counter, wrong for an instance on the open internet. The verification page is the exception: it shows nothing without a valid signature.
- **The QR encoder covers byte mode at error-correction level M, versions 1 to 20** (up to 666 bytes). It is not a general-purpose QR library.
- **Age conversions are conventional:** a year is 365 days, a month is 30 days, applied identically to the band and to the patient's age so the two always agree. A laboratory with bands that turn on an exact calendar age should write those bands in days.

> **The reference ranges are the laboratory's responsibility to set, verify and keep current.** This tool applies the ranges it is given, exactly as given, and says plainly when it has not been given any. It does not know what your analyser is, what reagent lot you are on, or what your local population looks like, and it will never guess.
>
> This is reporting software, not a clinical decision aid and not a medical device. A flag is an arithmetic comparison against a number somebody typed in, not an opinion. Every report must be reviewed and signed by the person your jurisdiction says may sign it, and interpreted by a physician in the clinical context.
>
> A valid signature proves provenance and integrity. It does not prove the result is right.

## How it is built

```
main.go                      flags, the listener, the embedded interface
server.go                    stdlib net/http JSON API, the report and verification page
store.go                     two local files, written atomically and owner-only
templates/report.html        one template: the printable report and the verification page
internal/lab/
  dec.go                     exact decimal arithmetic — never a binary float
  catalog.go                 tests, panels, bands, limits; the starter catalog with no ranges
  flag.go                    the flagging engine: band selection and boundary conditions
  report.go                  the append-only register, issuing and amendments
  sign.go                    the canonical payload, Ed25519 signing and verification
  qr.go                      a QR encoder in the standard library
  csv.go                     catalog import and export, dispatch register
  date.go                    calendar days, no clocks and no zones
web/                         the local interface
docs/                        the explainer site published on GitHub Pages
```

The QR encoder is checked three ways: its codeword tables are cross-checked against the module geometry for every supported version, every symbol the tests produce is read back by a decoder written independently from the standard's rules, and every Reed-Solomon block is verified by its syndromes. A real camera's decoder was also pointed at the output during development.

## Licence

MIT. See [LICENSE](LICENSE).
