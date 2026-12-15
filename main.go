// Command lab-report-generator-qr-verify is a lab report generator for a small
// diagnostic laboratory, with a verification QR that actually verifies
// something.
//
// Two problems from one tool. A small lab typing reports in a word processor
// has no reliable reference ranges and no sequence numbers; and a forged report
// circulating on a messaging app is indistinguishable from a real one, because
// a report is only a piece of paper with a letterhead on it.
//
// So: the lab keeps its own test catalog with its own reference ranges, entered
// and sourced by the lab, and the tool applies them with an engine that says
// "no range configured" rather than quietly calling a result normal. Every
// issued report is signed with the lab's own Ed25519 key over a canonical
// rendering of the whole report, and the QR carries that signature. The
// verification page checks the signature, so verification does not rest on
// trusting whoever served the page.
//
// It is one binary with nothing outside the Go standard library. It serves a
// small web interface on the loopback address and stores everything in a plain
// JSON file on the same machine. It makes no outbound network connection of
// any kind: no telemetry, no update check, no call to anybody's API.
//
// Patients' names and results are health data. They stay in that one file.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on; loopback only unless you deliberately change it")
	data := flag.String("data", "./lab-report-generator-qr-verify-data.json", "path to the local data file")
	key := flag.String("key", "./lab-signing-key.json", "path to the laboratory's signing key; keep it out of shared backups")
	flag.Parse()

	if err := run(*addr, *data, *key); err != nil {
		log.Fatalf("lab-report-generator-qr-verify: %v", err)
	}
}

func run(addr, data, key string) error {
	store, err := OpenStore(data, key)
	if err != nil {
		return err
	}

	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}

	handler, err := NewServer(store, ui)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}

	server := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	out := log.New(os.Stdout, "", 0)
	out.Printf("Lab report generator with QR verification")
	out.Printf("  open        http://%s", listener.Addr().String())
	out.Printf("  data file   %s", store.Path())
	out.Printf("  signing key %s", store.KeyPath())
	out.Printf("  key print   %s", store.Key().Fingerprint())
	out.Printf("  offline     nothing is sent anywhere; stop with Ctrl-C")

	if err := server.Serve(listener); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
