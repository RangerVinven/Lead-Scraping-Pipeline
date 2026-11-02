package utils

import (
	"testing"
)

func TestNormalizeDomain(t *testing.T) {
	tests := []struct {
		input    string
		expected string
	}{
		{"https://www.AbcCleaning.co.uk/", "abccleaning.co.uk"},
		{"http://abccleaning.co.uk/services?id=123", "abccleaning.co.uk"},
		{"www.my-site.com/contact", "my-site.com"},
		{"https://my-site.com:8080/page", "my-site.com"},
		{"", ""},
		{"{}", ""},
	}

	for _, tt := range tests {
		got := NormalizeDomain(tt.input)
		if got != tt.expected {
			t.Errorf("NormalizeDomain(%q) = %q; expected %q", tt.input, got, tt.expected)
		}
	}
}

func TestDeduplicateLeads(t *testing.T) {
	history := map[string]bool{
		"old-client.co.uk": true,
	}

	leads := []Lead{
		{CompanyName: "Old Business", Website: "https://www.old-client.co.uk/about"},
		{CompanyName: "New Business 1", Website: "http://newbiz1.co.uk"},
		{CompanyName: "New Business 1 Duplicate", Website: "https://www.newbiz1.co.uk/services?utm=gmb"},
		{CompanyName: "New Business 2", Website: "https://newbiz2.com"},
	}

	unique, dupCount := DeduplicateLeads(leads, history)
	if len(unique) != 2 {
		t.Fatalf("Expected 2 unique leads, got %d", len(unique))
	}
	if dupCount != 2 {
		t.Errorf("Expected 2 duplicates filtered, got %d", dupCount)
	}
	if unique[0].CompanyName != "New Business 1" {
		t.Errorf("Expected first lead 'New Business 1', got %s", unique[0].CompanyName)
	}
	if unique[1].CompanyName != "New Business 2" {
		t.Errorf("Expected second lead 'New Business 2', got %s", unique[1].CompanyName)
	}
}
