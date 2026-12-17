package utils

import (
	"encoding/csv"
	"net/url"
	"os"
	"strings"
)

// NormalizeDomain extracts a canonical root domain for deduplication.
// Example: "https://www.Abc-Cleaning.co.uk/services?utm=123" -> "abc-cleaning.co.uk"
func NormalizeDomain(rawURL string) string {
	raw := strings.TrimSpace(rawURL)
	if raw == "" || raw == "{}" {
		return ""
	}

	// Ensure scheme exists for url.Parse
	if !strings.HasPrefix(raw, "http://") && !strings.HasPrefix(raw, "https://") {
		raw = "http://" + raw
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		// Fallback simple string manipulation
		clean := strings.ToLower(raw)
		clean = strings.TrimPrefix(clean, "https://")
		clean = strings.TrimPrefix(clean, "http://")
		clean = strings.TrimPrefix(clean, "www.")
		parts := strings.Split(clean, "/")
		return strings.TrimSpace(parts[0])
	}

	host := strings.ToLower(parsed.Hostname())
	host = strings.TrimPrefix(host, "www.")
	return strings.TrimSpace(host)
}

// LoadHistoryDomains reads a CSV and extracts normalized domains from website columns
func LoadHistoryDomains(filePath string) (map[string]bool, error) {
	domains := make(map[string]bool)
	if filePath == "" {
		return domains, nil
	}

	f, err := os.Open(filePath)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	reader := csv.NewReader(f)
	records, err := reader.ReadAll()
	if err != nil {
		return nil, err
	}

	for _, row := range records {
		for _, col := range row {
			if strings.HasPrefix(col, "http://") || strings.HasPrefix(col, "https://") {
				norm := NormalizeDomain(col)
				if norm != "" {
					domains[norm] = true
				}
			}
		}
	}

	return domains, nil
}

// BlockedClientDomains contains existing client domains to always exclude from scraping and icebreakers.
var BlockedClientDomains = map[string]bool{
	"gariochfishbar.com":            true,
	"canopyworksarb.co.uk":          true,
	"rwlandscaping.co.uk":           true,
	"harthillhospitality.com":       true,
	"inveruriewestchurch.org":       true,
	"eyeconicbeautybyanya.co.uk":    true,
	"inveruriecommunitycouncil.org": true,
}

// IsBlockedDomain checks if a URL matches any blocked client domain regardless of scheme (http/https), www, path, or case.
func IsBlockedDomain(rawURL string) bool {
	raw := strings.TrimSpace(rawURL)
	if raw == "" || raw == "{}" {
		return false
	}

	norm := NormalizeDomain(raw)
	if norm != "" && BlockedClientDomains[norm] {
		return true
	}

	lowerRaw := strings.ToLower(raw)
	for blocked := range BlockedClientDomains {
		if strings.Contains(lowerRaw, blocked) {
			return true
		}
	}

	return false
}

// DeduplicateLeads filters out leads that match existing historical domains, blocked client domains, or duplicates within the current run
func DeduplicateLeads(leads []Lead, historyDomains map[string]bool) ([]Lead, int) {
	seen := make(map[string]bool)
	if historyDomains != nil {
		for k, v := range historyDomains {
			seen[k] = v
		}
	}

	var unique []Lead
	duplicatesCount := 0

	for _, lead := range leads {
		if IsBlockedDomain(lead.Website) {
			duplicatesCount++
			continue
		}

		domain := NormalizeDomain(lead.Website)
		if domain == "" {
			continue
		}

		if seen[domain] {
			duplicatesCount++
			continue
		}

		seen[domain] = true
		unique = append(unique, lead)
	}

	return unique, duplicatesCount
}
