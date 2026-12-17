package utils

import (
	"encoding/csv"
	"log"
	"os"
	"strings"
)

type Lead struct {
	CompanyName    string
	Query          string
	Category       string
	FirstName      string
	Email          string
	SecondaryEmail string
	Website        string
	PhoneNumber    string
	Icebreaker     string
}

func ReadCSV(fileName string) []Lead {
	scraperOutput, err := os.Open(fileName)
	if err != nil {
		log.Printf("Couldn't read the output CSV file (%s): %v\n", fileName, err)
		return nil
	}
	defer scraperOutput.Close()

	csvReader := csv.NewReader(scraperOutput)
	records, err := csvReader.ReadAll()
	if err != nil {
		log.Printf("Couldn't parse the output CSV file (%s): %v\n", fileName, err)
		return nil
	}

	// Automatically extract and preserve non-website leads (No Website & Facebook/social only)
	ExportSpecialLeads(records, "leads_no_website.csv", "leads_facebook_only.csv")

	return getRequiredColumns(records)
}

// Gets the company's name, query, category, phone number, and website (only returns results with websites)
func getRequiredColumns(scraperResults [][]string) []Lead {
	var leads []Lead

	// Loops over the scraperResults (from the csv file), skipping index 0 (header)
	for i, lead := range scraperResults {
		if i == 0 {
			continue
		}
		if len(lead) > 7 && hasValidWebsite(lead[7]) {
			query := ""
			if len(lead) > 0 {
				rawID := strings.TrimSpace(lead[0])
				if !isUUID(rawID) {
					query = rawID
				}
			}
			category := ""
			if len(lead) > 3 {
				category = strings.TrimSpace(lead[3])
			}
			phone := ""
			if len(lead) > 8 {
				phone = lead[8]
			}
			company := ""
			if len(lead) > 2 {
				company = lead[2]
			}
			leads = append(leads, Lead{
				CompanyName: company,
				Query:       query,
				Category:    category,
				PhoneNumber: phone,
				Website:     lead[7],
			})
		}
	}

	return leads
}

func isUUID(s string) bool {
	if len(s) != 36 {
		return false
	}
	for i, c := range s {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else {
			if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
				return false
			}
		}
	}
	return true
}

func hasValidWebsite(websiteLink string) bool {
	websiteLink = strings.TrimSpace(websiteLink)
	if websiteLink == "" || websiteLink == "{}" {
		return false
	}

	var invalid_domains = []string{
		// Social Media
		"facebook.com", "fb.com", "instagram.com", "twitter.com", "x.com",
		"linkedin.com", "tiktok.com", "youtube.com", "pinterest.com",
		"facebook.co.uk", "fb.co.uk", "instagram.co.uk", "twitter.co.uk",
		"linkedin.co.uk", "tiktok.co.uk", "youtube.co.uk",

		// Major Business Directories
		"yell.com", "yelp.com", "yelp.co.uk", "thomsonlocal.com",
		"cylex-uk.co.uk", "cylex.com", "192.com", "freeindex.co.uk",
		"scoot.co.uk", "centralindex.com", "businessmagnet.co.uk",
		"lacartes.com", "showmelocal.com", "brownbook.net",
		"hotfrog.co.uk", "hotfrog.com", "europages.co.uk",
		"kompass.com", "bark.com", "gumtree.com", "misterwhat.co.uk",
		"approvedbusiness.co.uk", "finder.com", "localdatacompany.com",
		"near.co.uk", "118118.com", "localstore.co.uk", "allbiz.co.uk",
		"nearest.com", "local-life.co.uk",

		// Trade/Niche Directories
		"checkatrade.com", "trustatrader.com", "mybuilder.com",
		"ratedpeople.com", "houzz.co.uk", "houzz.com", "directory.thesun.co.uk",
		"directory.independent.co.uk", "directory.mirror.co.uk",

		// Booking/Review Portals
		"fresha.com", "fresha.co.uk", "phorest.com", "treatwell.co.uk",
		"tripadvisor.com", "tripadvisor.co.uk", "booking.com", "expedia.co.uk",
		"zomato.com", "just-eat.co.uk", "deliveroo.co.uk", "ubereats.com",
		"opentable.co.uk",

		// Domain Parking & Registrar Placeholders
		"webd.pl", "sedoparking.com", "sedo.com", "bodis.com", "dan.com",
		"godaddy.com/park", "domainmarket.com", "afternic.com", "hugedomains.com",
		"parkingcrew.net", "parklogic.com",
	}

	
	for _, domain := range invalid_domains {
		if strings.Contains(strings.ToLower(websiteLink), domain) {
			return false
		}
	}

	return true
}

func isFacebookUrl(urlStr string) bool {
	lower := strings.ToLower(urlStr)
	return strings.Contains(lower, "facebook.com") ||
		strings.Contains(lower, "fb.com") ||
		strings.Contains(lower, "facebook.co.uk") ||
		strings.Contains(lower, "fb.me") ||
		strings.Contains(lower, "instagram.com")
}

// ExportSpecialLeads extracts leads with No Website and Facebook/social-only websites into separate CSV files.
func ExportSpecialLeads(scraperResults [][]string, noWebsitePath string, fbOnlyPath string) (int, int) {
	if len(scraperResults) <= 1 {
		return 0, 0
	}

	existingNoWeb := make(map[string]bool)
	existingFB := make(map[string]bool)

	var noWebRows [][]string
	var fbRows [][]string

	// Load existing rows if files exist to enable clean append/deduplication across runs
	if f, err := os.Open(noWebsitePath); err == nil {
		r := csv.NewReader(f)
		if existingRecords, err := r.ReadAll(); err == nil {
			for i, row := range existingRecords {
				if i > 0 && len(row) > 0 {
					key := strings.ToLower(strings.TrimSpace(row[0])) + "|" + strings.TrimSpace(row[2])
					existingNoWeb[key] = true
					noWebRows = append(noWebRows, row)
				}
			}
		}
		f.Close()
	}

	if f, err := os.Open(fbOnlyPath); err == nil {
		r := csv.NewReader(f)
		if existingRecords, err := r.ReadAll(); err == nil {
			for i, row := range existingRecords {
				if i > 0 && len(row) > 0 {
					key := strings.ToLower(strings.TrimSpace(row[0])) + "|" + strings.TrimSpace(row[3])
					existingFB[key] = true
					fbRows = append(fbRows, row)
				}
			}
		}
		f.Close()
	}

	newNoWebCount := 0
	newFBCount := 0

	for i, lead := range scraperResults {
		if i == 0 || len(lead) < 8 {
			continue
		}

		query := ""
		if len(lead) > 0 {
			rawID := strings.TrimSpace(lead[0])
			if !isUUID(rawID) {
				query = rawID
			}
		}
		mapsLink := ""
		if len(lead) > 1 {
			mapsLink = lead[1]
		}
		company := ""
		if len(lead) > 2 {
			company = strings.TrimSpace(lead[2])
		}
		category := ""
		if len(lead) > 3 {
			category = strings.TrimSpace(lead[3])
		}
		address := ""
		if len(lead) > 4 {
			address = strings.TrimSpace(lead[4])
		}
		rawWeb := strings.TrimSpace(lead[7])
		phone := ""
		if len(lead) > 8 {
			phone = strings.TrimSpace(lead[8])
		}
		reviews := ""
		if len(lead) > 10 {
			reviews = strings.TrimSpace(lead[10])
		}
		rating := ""
		if len(lead) > 11 {
			rating = strings.TrimSpace(lead[11])
		}

		if company == "" || IsBlockedDomain(rawWeb) {
			continue
		}

		// 1. Facebook / Social media only
		if isFacebookUrl(rawWeb) {
			key := strings.ToLower(company) + "|" + phone
			if !existingFB[key] {
				existingFB[key] = true
				fbRows = append(fbRows, []string{
					company, category, rawWeb, phone, address, rating, reviews, mapsLink, query,
				})
				newFBCount++
			}
			continue
		}

		// 2. No Website
		if rawWeb == "" || rawWeb == "{}" {
			key := strings.ToLower(company) + "|" + phone
			if !existingNoWeb[key] {
				existingNoWeb[key] = true
				noWebRows = append(noWebRows, []string{
					company, category, phone, address, rating, reviews, mapsLink, query,
				})
				newNoWebCount++
			}
			continue
		}
	}

	// Write No Website file if any rows exist
	if len(noWebRows) > 0 {
		if f, err := os.Create(noWebsitePath); err == nil {
			w := csv.NewWriter(f)
			_ = w.Write([]string{"Company Name", "Category / Trade", "Phone Number", "Address", "Rating", "Review Count", "Google Maps Link", "Search Query"})
			_ = w.WriteAll(noWebRows)
			w.Flush()
			f.Close()
		}
	}

	// Write Facebook file if any rows exist
	if len(fbRows) > 0 {
		if f, err := os.Create(fbOnlyPath); err == nil {
			w := csv.NewWriter(f)
			_ = w.Write([]string{"Company Name", "Category / Trade", "Facebook URL", "Phone Number", "Address", "Rating", "Review Count", "Google Maps Link", "Search Query"})
			_ = w.WriteAll(fbRows)
			w.Flush()
			f.Close()
		}
	}

	if newNoWebCount > 0 || newFBCount > 0 {
		log.Printf("[Offline Leads] Saved %d new leads to %s, and %d new leads to %s\n",
			newNoWebCount, noWebsitePath, newFBCount, fbOnlyPath)
	}

	return newNoWebCount, newFBCount
}

// In package utils

// LoadWebsitesFromRecoveryCSV reads a CSV file and returns a slice containing
// the data from the 4th column (index 3), which is expected to be the website URL.
func LoadWebsitesFromRecoveryCSV(fileName string) ([]string, error) {
	// Attempt to open the specified recovery file.
	file, err := os.Open(fileName)
	if err != nil {
		// If the file simply doesn't exist, it's not an error.
		// It just means we have no state to recover, so we return an empty slice.
		if os.IsNotExist(err) {
			return []string{}, nil
		}
		// For any other error (e.g., permissions), return the error.
		return nil, err
	}
	defer file.Close()

	// Read all the records from the CSV.
	csvReader := csv.NewReader(file)
	records, err := csvReader.ReadAll()
	if err != nil {
		return nil, err
	}

	var websites []string
	if len(records) < 2 {
		// If the file is empty or only has a header, there's nothing to load.
		return websites, nil
	}

	// Loop over the records, skipping the header row (index 0).
	for _, record := range records[1:] {
		// Ensure the row has enough columns to prevent a crash. The 4th column is index 3.
		if len(record) > 3 {
			website := record[3]
			// Add the website to our slice, as long as it's not an empty string.
			if website != "" {
				websites = append(websites, website)
			}
		}
	}

	return websites, nil
}
