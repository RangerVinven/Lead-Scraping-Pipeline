package main

import (
	"os"
	"path/filepath"
	"testing"
	"Lead-Automation-Pipeline/cmd/utils"
)

func TestLiveScraper(t *testing.T) {
	if os.Getenv("RUN_LIVE_SCRAPER_TEST") == "" {
		t.Skip("Skipping live Google Maps scraper test. Set RUN_LIVE_SCRAPER_TEST=1 to run.")
	}
	tempDir := filepath.Join("..", "temp")
	if err := os.MkdirAll(tempDir, 0755); err != nil {
		t.Fatalf("Failed to create temp dir: %v", err)
	}

	testQueryFile := filepath.Join(tempDir, "test_query_live.txt")
	testOutputFile := filepath.Join(tempDir, "test_output_live.csv")

	// 1 single niche query
	query := "florists in aberdeen city, scotland\n"
	if err := os.WriteFile(testQueryFile, []byte(query), 0644); err != nil {
		t.Fatalf("Failed to write test query file: %v", err)
	}
	defer os.Remove(testQueryFile)
	defer os.Remove(testOutputFile)

	t.Logf("Running scraper with input: %s and output: %s", testQueryFile, testOutputFile)
	err := runScraper(testQueryFile, testOutputFile)
	if err != nil {
		t.Fatalf("runScraper failed: %v", err)
	}

	// Verify CSV exists and has content
	info, err := os.Stat(testOutputFile)
	if err != nil {
		t.Fatalf("Scraper output file does not exist: %v", err)
	}
	if info.Size() == 0 {
		t.Fatalf("Scraper output file is empty")
	}

	// Verify ReadCSV parses the leads
	leads := utils.ReadCSV(testOutputFile)
	if len(leads) == 0 {
		t.Fatalf("ReadCSV parsed 0 valid leads with websites from %s", testOutputFile)
	}

	t.Logf("Successfully parsed %d valid leads from Google Maps scraper output!", len(leads))
	for i, l := range leads {
		t.Logf("[%d] %s | Web: %s | Phone: %s", i+1, l.CompanyName, l.Website, l.PhoneNumber)
	}
}
