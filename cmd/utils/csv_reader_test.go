package utils

import (
	"os"
	"path/filepath"
	"testing"
)

func TestReadCSV(t *testing.T) {
	// Look for temp/test_results.csv or create a mock scraper CSV
	testCSV := filepath.Join("..", "..", "temp", "test_results.csv")
	if _, err := os.Stat(testCSV); os.IsNotExist(err) {
		t.Skip("temp/test_results.csv not found, skipping live scraper CSV test")
	}

	leads := ReadCSV(testCSV)
	if len(leads) == 0 {
		t.Fatalf("Expected ReadCSV to return leads from %s, got 0", testCSV)
	}

	t.Logf("Successfully read %d leads from scraper CSV", len(leads))
	for idx, lead := range leads {
		if lead.CompanyName == "" {
			t.Errorf("Lead #%d has empty CompanyName", idx)
		}
		if lead.Website == "" {
			t.Errorf("Lead #%d has empty Website", idx)
		}
		t.Logf("Lead #%d: %s | %s | %s", idx+1, lead.CompanyName, lead.Website, lead.PhoneNumber)
	}
}
