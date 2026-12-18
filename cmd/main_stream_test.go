package main

import (
	"Lead-Automation-Pipeline/cmd/utils"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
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

func TestRunAIFromSidecarAbortsWithoutWritingOnError(t *testing.T) {
	tmpDir := t.TempDir()
	sidecarPath := filepath.Join(tmpDir, "in.scraped.jsonl")
	outPath := filepath.Join(tmpDir, "out.csv")

	sc, err := openStreamingSidecar(sidecarPath)
	if err != nil {
		t.Fatalf("openStreamingSidecar failed: %v", err)
	}
	_ = sc.Write(ScrapedSidecarRecord{
		Lead:          utils.Lead{CompanyName: "Good Co", Email: "a@good.co.uk", Website: "https://good.co.uk"},
		MarkdownPages: []string{"Good company info"},
	})
	_ = sc.Write(ScrapedSidecarRecord{
		Lead:          utils.Lead{CompanyName: "Fail Co", Email: "b@fail.co.uk", Website: "https://fail.co.uk"},
		MarkdownPages: []string{"Fail company info"},
	})
	sc.Close()

	calls := 0
	mockGen := func(pages []string, email, company string) (string, string, error) {
		calls++
		if company == "Good Co" {
			return "Alex", "Hey Alex,\n\nLove your work. Wanted to reach out with a quick question.", nil
		}
		return "", "", fmt.Errorf("connection refused")
	}

	err = runAIFromSidecarWithGenerator(sidecarPath, outPath, map[string]bool{}, mockGen, time.Millisecond)
	if err == nil {
		t.Fatalf("expected error when AI backend fails, got nil")
	}
	if calls != 4 {
		t.Fatalf("expected 1 good call + 3 retry attempts = 4 calls, got %d", calls)
	}

	f, err := os.Open(outPath)
	if err != nil {
		t.Fatalf("open out.csv failed: %v", err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatalf("csv read failed: %v", err)
	}
	if len(rows) != 2 {
		t.Fatalf("expected only header + 1 valid lead (not failed blank lead), got %d rows", len(rows))
	}
}

func TestRunAIFromSidecarRetriesAndSucceeds(t *testing.T) {
	tmpDir := t.TempDir()
	sidecarPath := filepath.Join(tmpDir, "in.scraped.jsonl")
	outPath := filepath.Join(tmpDir, "out.csv")

	sc, err := openStreamingSidecar(sidecarPath)
	if err != nil {
		t.Fatalf("openStreamingSidecar failed: %v", err)
	}
	_ = sc.Write(ScrapedSidecarRecord{
		Lead:          utils.Lead{CompanyName: "Flaky Co", Email: "sam@flaky.co.uk", Website: "https://flaky.co.uk"},
		MarkdownPages: []string{"Flaky company info"},
	})
	sc.Close()

	attempts := 0
	mockGen := func(pages []string, email, company string) (string, string, error) {
		attempts++
		if attempts < 2 {
			return "", "", fmt.Errorf("temporary EOF")
		}
		return "Sam", "Hey Sam,\n\nLove your craft. Wanted to reach out with a quick question.", nil
	}

	err = runAIFromSidecarWithGenerator(sidecarPath, outPath, map[string]bool{}, mockGen, time.Millisecond)
	if err != nil {
		t.Fatalf("expected retry to recover cleanly, got err: %v", err)
	}
	if attempts != 2 {
		t.Fatalf("expected 2 attempts, got %d", attempts)
	}
}

func TestRunAIFromSidecarResetsCachePeriodically(t *testing.T) {
	tmpDir := t.TempDir()
	sidecarPath := filepath.Join(tmpDir, "in.scraped.jsonl")
	outPath := filepath.Join(tmpDir, "out.csv")

	sc, err := openStreamingSidecar(sidecarPath)
	if err != nil {
		t.Fatalf("openStreamingSidecar failed: %v", err)
	}
	for i := 1; i <= 5; i++ {
		_ = sc.Write(ScrapedSidecarRecord{
			Lead: utils.Lead{
				CompanyName: fmt.Sprintf("Co %d", i),
				Email:       fmt.Sprintf("a@co%d.co.uk", i),
				Website:     fmt.Sprintf("https://co%d.co.uk", i),
			},
			MarkdownPages: []string{"Company info"},
		})
	}
	sc.Close()

	resets := 0
	mockGen := func(pages []string, email, company string) (string, string, error) {
		return "Dan", "Hey Dan,\n\nLove your team. Wanted to reach out with a quick question.", nil
	}
	mockReset := func() error {
		resets++
		return nil
	}

	err = runAIFromSidecarWithConfig(sidecarPath, outPath, map[string]bool{}, mockGen, time.Millisecond, mockReset, 2)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if resets != 2 {
		t.Fatalf("expected 2 periodic resets across 5 leads (interval=2), got %d", resets)
	}
}
