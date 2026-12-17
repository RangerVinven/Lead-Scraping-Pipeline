package main

import (
	"Lead-Automation-Pipeline/cmd/utils"
	"encoding/csv"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestStreamingCSVAndResume(t *testing.T) {
	tmpDir := t.TempDir()
	csvPath := filepath.Join(tmpDir, "out.csv")

	stream, existing, err := openStreamingCSV(csvPath)
	if err != nil {
		t.Fatalf("openStreamingCSV create failed: %v", err)
	}
	if len(existing) != 0 {
		t.Fatalf("expected 0 existing domains, got %d", len(existing))
	}

	lead1 := utils.Lead{
		CompanyName: "Acme Growers",
		Query:       "flower growers in Baston, Lincolnshire",
		Category:    "Florist",
		Email:       "hello@acmegrowers.co.uk",
		Website:     "https://www.acmegrowers.co.uk/",
		PhoneNumber: "01778 123456",
	}
	if err := stream.WriteLead(lead1); err != nil {
		t.Fatalf("WriteLead failed: %v", err)
	}

	// Verify row is immediately readable on disk BEFORE Close()
	f, err := os.Open(csvPath)
	if err != nil {
		t.Fatalf("open while streaming failed: %v", err)
	}
	rows, err := csv.NewReader(f).ReadAll()
	f.Close()
	if err != nil {
		t.Fatalf("csv read while streaming failed: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected 2 CSV rows immediately after WriteLead, got %d", len(rows))
	}
	stream.Close()

	// Re-open in resume mode and verify existing domain is detected and row appends cleanly
	stream2, existing2, err := openStreamingCSV(csvPath)
	if err != nil {
		t.Fatalf("openStreamingCSV resume failed: %v", err)
	}
	defer stream2.Close()

	if !existing2["acmegrowers.co.uk"] {
		t.Fatalf("expected acmegrowers.co.uk in existing domains, got %v", existing2)
	}

	lead2 := utils.Lead{
		CompanyName: "Fenland Packhouse",
		Query:       "produce packhouse in Spalding, Lincolnshire",
		Category:    "Agricultural service",
		Email:       "ops@fenlandpack.co.uk",
		Website:     "https://fenlandpack.co.uk",
	}
	if err := stream2.WriteLead(lead2); err != nil {
		t.Fatalf("WriteLead append failed: %v", err)
	}

	f2, err := os.Open(csvPath)
	if err != nil {
		t.Fatalf("reopen csv failed: %v", err)
	}
	rows2, err := csv.NewReader(f2).ReadAll()
	f2.Close()
	if err != nil {
		t.Fatalf("csv read after append failed: %v", err)
	}
	if len(rows2) != 3 {
		t.Fatalf("expected 3 CSV rows (1 header + 2 leads), got %d", len(rows2))
	}
}

func TestStreamingSidecarRoundTrip(t *testing.T) {
	tmpDir := t.TempDir()
	sidecarPath := filepath.Join(tmpDir, "out.csv.scraped.jsonl")

	sc, err := openStreamingSidecar(sidecarPath)
	if err != nil {
		t.Fatalf("openStreamingSidecar failed: %v", err)
	}

	rec := ScrapedSidecarRecord{
		Lead: utils.Lead{
			CompanyName: "Baston Plastics Ltd",
			Website:     "https://bastonplastics.co.uk",
			Email:       "sales@bastonplastics.co.uk",
		},
		MarkdownPages: []string{"# Baston Plastics\nRotomoulded tanks"},
	}
	if err := sc.Write(rec); err != nil {
		t.Fatalf("sidecar Write failed: %v", err)
	}
	sc.Close()

	data, err := os.ReadFile(sidecarPath)
	if err != nil {
		t.Fatalf("read sidecar failed: %v", err)
	}
	var decoded ScrapedSidecarRecord
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatalf("unmarshal sidecar failed: %v", err)
	}
	if decoded.Lead.Email != rec.Lead.Email || len(decoded.MarkdownPages) != 1 {
		t.Fatalf("unexpected decoded record: %+v", decoded)
	}
}
