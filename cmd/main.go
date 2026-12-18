package main

import (
	"Lead-Automation-Pipeline/cmd/utils"
	"bufio"
	"context"
	"encoding/csv"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	htmltomarkdown "github.com/JohannesKaufmann/html-to-markdown/v2"
	"github.com/chromedp/chromedp"
	"github.com/joho/godotenv"
	"golang.org/x/net/html"
)

// Limit the number of concurrent headless browser instances to avoid crashing the system
var headlessSemaphore = make(chan struct{}, 3)

type SafeSeenLeadsWebsites struct {
	mu       sync.Mutex
	websites []string
}

type SafeAllProcessedLeads struct {
	mu    sync.Mutex
	leads []utils.Lead
}

// func main() {
// 	godotenv.Load()
// 	var start = time.Now()
//
// 	// Ensures the user passes in the queries file and the output file
// 	var args = os.Args
// 	if len(args) < 3 || len(args) > 4 {
// 		fmt.Errorf("Usage: go run . <keywords.txt> <output.csv> [optional_recovery_file.csv]")
// 	}
//
// 	// The websites of all the leads whos been seen so far
// 	var seenLeadsWebsites = SafeSeenLeadsWebsites{
// 		websites: []string{},
// 	}
// 	var allProcessedLeads = SafeAllProcessedLeads{}
//
// 	if len(args) == 4 {
// 		recoveryFileName := args[3]
// 		fmt.Println("Attempting to recover seen websites from:", recoveryFileName)
//
// 		recoveredWebsites, err := utils.LoadWebsitesFromRecoveryCSV(recoveryFileName)
// 		if err != nil {
// 			fmt.Errorf("Error loading recovery file: %v", err)
// 		}
//
// 		// Pre-populate the slice with the data from your old CSV.
// 		seenLeadsWebsites.websites = recoveredWebsites
// 		fmt.Printf("✅ Successfully recovered %d websites.\n", len(seenLeadsWebsites.websites))
// 	}
//
// 	fmt.Println("Splitting keywords into their own file...")
// 	// Split keywords into their own files
// 	var keywordFiles = splitKeywordsUp(args[1])
// 	err := os.Mkdir("temp/processedLeads/", 0755)
// 	if err != nil {
// 		fmt.Errorf("Failed to create the processedLeads directory. Recieved error:", err)
// 	}
//
// 	// Loop over the files, calling the runPipeline function()
// 	for _, keywordFile := range keywordFiles {
// 		var scraperOutputFile = strings.Replace(keywordFile, ".txt", ".csv", -1)
// 		var pipelineOutputFile = strings.Replace(scraperOutputFile, "temp/", "temp/processedLeads/", -1)
//
// 		fmt.Println("Running scraper on", keywordFile + "...")
// 		runScraper(keywordFile, scraperOutputFile)
//
// 		fmt.Println("Running the pipeline", keywordFile + "...")
// 		runPipeline(scraperOutputFile, pipelineOutputFile, &seenLeadsWebsites, &allProcessedLeads)
// 		fmt.Println("Finished the pipeline for", keywordFile + "!")
// 	}
//
// 	fmt.Println("Saving final results to", args[2] + "...")
// 	// Saves all the leads
// 	saveToCSVFile(allProcessedLeads.leads, args[2])
// 	fmt.Println("Complete!")
// 	var duration = time.Since(start)
// 	fmt.Println("Time elapsed:", duration)
// }

func main() {
	godotenv.Load()
	var start = time.Now()

	// 1. CLI FLAGS & ARGUMENTS
	webFlag := flag.Bool("web", false, "Start the interactive Web UI server (http://localhost:8088)")
	portFlag := flag.Int("port", 8088, "Port for the Web UI server")
	queriesFlag := flag.String("queries", "", "Path to input queries file (e.g. queries.txt)")
	outFlag := flag.String("out", "", "Path to output results CSV file (e.g. leads.csv)")
	offloadFlag := flag.String("offload", "none", "Offload strategy: 'none' (100% PC), 'maps' (run Google Maps in Docker on homeserver)")
	historyFlag := flag.String("history", "", "Optional path to previous master leads CSV for cross-run deduplication")
	mapsCSVFlag := flag.String("maps-csv", "", "Optional path to existing Google Maps CSV (skips Stage 1 Google Maps scraping)")
	scrapeOnlyFlag := flag.Bool("scrape-only", false, "Run Maps + website/email scraping only (skip GPU AI inference) and stream CSV + .scraped.jsonl sidecar")
	aiFromFlag := flag.String("ai-from", "", "Path to a .scraped.jsonl sidecar file to run Stage 3 GPU AI inference on (skips Maps & Web scraping)")
	serverHostFlag := flag.String("server-host", "192.168.1.124", "Homeserver IP or hostname")
	serverUserFlag := flag.String("server-user", "daniel", "Homeserver SSH user")
	flag.Parse()

	if *webFlag {
		StartWebServer(*portFlag)
		return
	}

	queriesFileName := *queriesFlag
	outputFileName := *outFlag

	// Support positional arguments as fallback (e.g. go run . queries.txt output.csv)
	posArgs := flag.Args()
	if queriesFileName == "" && len(posArgs) >= 1 && *aiFromFlag == "" {
		queriesFileName = posArgs[0]
	}
	if outputFileName == "" && len(posArgs) >= 2 && *aiFromFlag == "" {
		outputFileName = posArgs[1]
	}

	if outputFileName == "" || (queriesFileName == "" && *mapsCSVFlag == "" && *aiFromFlag == "") {
		if len(posArgs) == 0 && *queriesFlag == "" && *mapsCSVFlag == "" && *aiFromFlag == "" {
			fmt.Printf("🚀 Starting interactive Web UI server on port %d (run with -help for CLI options)...\n", *portFlag)
			StartWebServer(*portFlag)
			return
		}
		fmt.Println("Usage: ./pipeline -queries=<queries.txt> -out=<output.csv> [-offload=none|maps] [-history=master.csv] [-scrape-only] [-maps-csv=maps.csv]")
		fmt.Println("   Or: ./pipeline -ai-from=<scraped.jsonl> -out=<output.csv> [-history=master.csv]")
		fmt.Println("   Or: ./pipeline <queries.txt> <output.csv>")
		fmt.Println("   Or: ./pipeline -web [-port=8088]")
		return
	}

	var historyDomains map[string]bool
	if *historyFlag != "" {
		fmt.Printf("Loading historical domains from %s for cross-run deduplication...\n", *historyFlag)
		hist, err := utils.LoadHistoryDomains(*historyFlag)
		if err != nil {
			fmt.Printf("Warning: Failed to load history file: %v (continuing)\n", err)
		} else {
			historyDomains = hist
			fmt.Printf("Loaded %d historical domains to exclude.\n", len(historyDomains))
		}
	}

	// Mode A: Resume directly into Stage 3 GPU AI inference from a saved .scraped.jsonl sidecar
	if *aiFromFlag != "" {
		if err := runAIFromSidecar(*aiFromFlag, outputFileName, historyDomains); err != nil {
			fmt.Printf("Error running Stage 3 from %s: %v\n", *aiFromFlag, err)
			os.Exit(1)
		}
		fmt.Println("Complete! Time elapsed:", time.Since(start))
		return
	}

	// Ensure the temp directory exists
	if err := os.MkdirAll("temp", 0755); err != nil {
		fmt.Println("Failed to create the temp directory. Received error:", err)
	}

	scraperOutputFileName := *mapsCSVFlag
	if scraperOutputFileName == "" {
		scraperOutputFileName = fmt.Sprintf("temp/temp_scraper_results_%d.csv", time.Now().Unix())

		// Format queries with #!# delimiter so google-maps-scraper outputs the query string in input_id
		formattedQueriesFile := queriesFileName
		if rawQueries, err := os.ReadFile(queriesFileName); err == nil {
			lines := strings.Split(string(rawQueries), "\n")
			var formatted []string
			needsFormatting := false
			for _, l := range lines {
				l = strings.TrimSpace(l)
				if l == "" {
					continue
				}
				if strings.Contains(l, "#!#") {
					formatted = append(formatted, l)
				} else {
					needsFormatting = true
					formatted = append(formatted, fmt.Sprintf("%s #!# %s", l, l))
				}
			}
			if needsFormatting && len(formatted) > 0 {
				tempQ := fmt.Sprintf("temp/formatted_queries_%d.txt", time.Now().Unix())
				if err := os.WriteFile(tempQ, []byte(strings.Join(formatted, "\n")+"\n"), 0644); err == nil {
					formattedQueriesFile = tempQ
				}
			}
		}

		// 2. RUN SCRAPER WITH ROBUST HOMESERVER OFFLOAD & PC FALLBACK
		var scraperErr error
		useRemote := strings.EqualFold(*offloadFlag, "maps") || strings.EqualFold(*offloadFlag, "server")

		if useRemote {
			fmt.Printf("🔍 [Offload Check] Verifying homeserver (%s@%s) Docker availability...\n", *serverUserFlag, *serverHostFlag)
			if healthErr := utils.CheckHomeserverHealth(*serverUserFlag, *serverHostFlag); healthErr != nil {
				fmt.Printf("⚠️  [OFFLOAD WARNING] Homeserver Docker unavailable: %v\n", healthErr)
				fmt.Println("    ➡️  Gracefully falling back to LOCAL PC execution (Pipeline will continue without crashing).")
				scraperErr = runScraper(formattedQueriesFile, scraperOutputFileName)
			} else {
				fmt.Println("✅ [Offload Check] Homeserver & Docker are healthy! Running maps scraper in Docker container on homeserver...")
				scraperErr = utils.RunRemoteDockerMapsScraper(*serverUserFlag, *serverHostFlag, formattedQueriesFile, scraperOutputFileName)
				if scraperErr != nil {
					fmt.Printf("⚠️  [OFFLOAD WARNING] Remote execution failed: %v\n", scraperErr)
					fmt.Println("    ➡️  Gracefully falling back to LOCAL PC execution...")
					scraperErr = runScraper(formattedQueriesFile, scraperOutputFileName)
				}
			}
		} else {
			fmt.Println("Running scraper locally on PC queries from:", formattedQueriesFile)
			scraperErr = runScraper(formattedQueriesFile, scraperOutputFileName)
		}

		if scraperErr != nil {
			fmt.Printf("Error running scraper: %v\n", scraperErr)
			os.Exit(1)
		}
	} else {
		fmt.Println("Skipping Stage 1 Maps scraping; using existing Maps CSV:", scraperOutputFileName)
	}

	fmt.Println("Reading leads from:", scraperOutputFileName)

	// 3. READ & DEDUPLICATE LEADS (Domain Normalization + Cross-Run History)
	rawLeads := utils.ReadCSV(scraperOutputFileName)
	if len(rawLeads) == 0 {
		fmt.Println("No leads found from the scraper. Exiting.")
		return
	}
	fmt.Printf("Found %d raw leads from scraper.\n", len(rawLeads))

	leads, dupCount := utils.DeduplicateLeads(rawLeads, historyDomains)
	fmt.Printf("✅ Deduplicated leads: %d unique candidates to process (%d duplicates/historical skipped).\n", len(leads), dupCount)
	if len(leads) == 0 {
		fmt.Println("All leads were already processed in historical runs or duplicates. Nothing to do!")
		return
	}

	// Open streaming CSV writer (writes & flushes row-by-row so no work is lost on crash)
	csvStream, existingDomains, err := openStreamingCSV(outputFileName)
	if err != nil {
		fmt.Printf("Error opening output CSV %s: %v\n", outputFileName, err)
		os.Exit(1)
	}
	defer csvStream.Close()

	var sidecarStream *streamingSidecar
	if *scrapeOnlyFlag {
		sidecarPath := outputFileName + ".scraped.jsonl"
		sidecarStream, err = openStreamingSidecar(sidecarPath)
		if err != nil {
			fmt.Printf("Error opening scraped sidecar %s: %v\n", sidecarPath, err)
			os.Exit(1)
		}
		defer sidecarStream.Close()
		fmt.Printf("📝 Streaming scraped leads to %s (and markdown sidecar %s)...\n", outputFileName, sidecarPath)
	} else {
		fmt.Printf("📝 Streaming processed leads to %s as each lead completes...\n", outputFileName)
	}

	// Filter out any domains already present in outputFileName (safe resume)
	if len(existingDomains) > 0 {
		var remaining []utils.Lead
		resumedSkipped := 0
		for _, l := range leads {
			d := utils.NormalizeDomain(l.Website)
			if d != "" && existingDomains[d] {
				resumedSkipped++
				continue
			}
			remaining = append(remaining, l)
		}
		fmt.Printf("⏭️  Resume check: skipped %d leads already in %s (%d remaining).\n", resumedSkipped, outputFileName, len(remaining))
		leads = remaining
		if len(leads) == 0 {
			fmt.Println("All leads are already in the output CSV. Nothing left to do!")
			return
		}
	}

	var seenLeadsWebsites = SafeSeenLeadsWebsites{
		websites: []string{},
	}

	// 4. CONCURRENT PRODUCER-CONSUMER PIPELINE
	// Pre-scraping: 10 background workers scrape websites concurrently with a bounded buffer (cap 20) to keep RAM flat.
	type ScrapedJob struct {
		Lead           utils.Lead
		MarkdownPages  []string
		ScrapeDuration time.Duration
		Err            error
	}

	const maxBufferedScrapedJobs = 20
	scrapedJobs := make(chan ScrapedJob, maxBufferedScrapedJobs)

	fmt.Printf("[+] Pre-scraping %d websites concurrently (10 workers, buffer=%d)...\n", len(leads), maxBufferedScrapedJobs)
	go func() {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 10)
		httpClient := &http.Client{
			Timeout: 10 * time.Second,
		}

		for _, lead := range leads {
			seenLeadsWebsites.mu.Lock()
			if slices.Contains(seenLeadsWebsites.websites, lead.Website) {
				seenLeadsWebsites.mu.Unlock()
				continue
			}
			seenLeadsWebsites.websites = append(seenLeadsWebsites.websites, lead.Website)
			seenLeadsWebsites.mu.Unlock()

			wg.Add(1)
			go func(l utils.Lead) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				t0 := time.Now()
				emails, markdown, err := getEmailsAndMarkdown(l.Website, httpClient)
				if len(emails) > 0 {
					l.Email = getBestEmail(emails, l.Website, l.CompanyName)
					for _, em := range emails {
						if !strings.EqualFold(em, l.Email) {
							l.SecondaryEmail = em
							break
						}
					}
				}
				scrapedJobs <- ScrapedJob{
					Lead:           l,
					MarkdownPages:  markdown,
					ScrapeDuration: time.Since(t0),
					Err:            err,
				}
			}(lead)
		}
		wg.Wait()
		close(scrapedJobs)
	}()

	if *scrapeOnlyFlag {
		fmt.Println("Running in -scrape-only mode (0% GPU; skipping AI icebreaker generation)...")
	} else {
		fmt.Println("Starting AI lead processing on GPU...")
	}

	processedCount := 0
	attemptedCount := 0
	for job := range scrapedJobs {
		attemptedCount++
		lead := job.Lead
		if lead.Email == "" || len(job.MarkdownPages) == 0 {
			if attemptedCount%50 == 0 {
				fmt.Printf("    [Progress] Checked %d/%d websites (%d with emails saved)...\n", attemptedCount, len(leads), processedCount)
			}
			continue
		}
		processedCount++

		if *scrapeOnlyFlag {
			if err := sidecarStream.Write(ScrapedSidecarRecord{
				Lead:          lead,
				MarkdownPages: job.MarkdownPages,
			}); err != nil {
				fmt.Printf("Warning: failed to write sidecar for %s: %v\n", lead.CompanyName, err)
			}
			if err := csvStream.WriteLead(lead); err != nil {
				fmt.Printf("Warning: failed to write CSV row for %s: %v\n", lead.CompanyName, err)
			}
			fmt.Printf(">>> [%d] %s | %s | %s (Scraped in %s, %d pages)\n",
				processedCount, lead.CompanyName, lead.Website, lead.Email,
				job.ScrapeDuration.Round(time.Millisecond), len(job.MarkdownPages))
			continue
		}

		fmt.Printf("\n>>> [%d] %s (Scraped in %s)\n", processedCount, lead.CompanyName, job.ScrapeDuration.Round(time.Millisecond))
		fmt.Printf("    Website: %s | Email: %s\n", lead.Website, lead.Email)

		t0 := time.Now()
		firstName, icebreaker := utils.GenerateIcebreakerCondensed(job.MarkdownPages, lead.Email, lead.CompanyName)
		lead.FirstName = firstName
		lead.Icebreaker = icebreaker

		fmt.Printf("    Extracted Name: '%s' | Inference: %s\n", firstName, time.Since(t0).Round(time.Millisecond))
		fmt.Printf("    Greeting: %s\n", strings.Split(icebreaker, "\n")[0])

		if err := csvStream.WriteLead(lead); err != nil {
			fmt.Printf("Warning: failed to write CSV row for %s: %v\n", lead.CompanyName, err)
		}
	}

	fmt.Printf("\nComplete! Saved %d leads to %s\n", processedCount, outputFileName)
	fmt.Println("Time elapsed:", time.Since(start))
}

var csvHeaders = []string{
	"Company Name", "Search Query", "Category", "First Name",
	"Email", "Secondary Email (CC)", "Website", "Phone Number", "Icebreaker",
}

type streamingCSVWriter struct {
	file   *os.File
	writer *csv.Writer
}

// openStreamingCSV opens outputFileName for immediate row-by-row writing and returns any domains already saved.
func openStreamingCSV(outputFileName string) (*streamingCSVWriter, map[string]bool, error) {
	if dir := filepath.Dir(outputFileName); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, nil, err
		}
	}

	existing := make(map[string]bool)
	needsHeader := true
	if info, err := os.Stat(outputFileName); err == nil && info.Size() > 0 {
		needsHeader = false
		if hist, err := utils.LoadHistoryDomains(outputFileName); err == nil {
			existing = hist
		}
	}

	flags := os.O_CREATE | os.O_WRONLY
	if needsHeader {
		flags |= os.O_TRUNC
	} else {
		flags |= os.O_APPEND
	}

	f, err := os.OpenFile(outputFileName, flags, 0644)
	if err != nil {
		return nil, nil, err
	}

	w := csv.NewWriter(f)
	if needsHeader {
		if err := w.Write(csvHeaders); err != nil {
			f.Close()
			return nil, nil, err
		}
		w.Flush()
		if err := w.Error(); err != nil {
			f.Close()
			return nil, nil, err
		}
	}

	return &streamingCSVWriter{file: f, writer: w}, existing, nil
}

// WriteLead writes a single lead row and immediately flushes it to disk.
func (s *streamingCSVWriter) WriteLead(lead utils.Lead) error {
	row := []string{
		lead.CompanyName, lead.Query, lead.Category, lead.FirstName,
		lead.Email, lead.SecondaryEmail, lead.Website, lead.PhoneNumber, lead.Icebreaker,
	}
	if err := s.writer.Write(row); err != nil {
		return err
	}
	s.writer.Flush()
	return s.writer.Error()
}

func (s *streamingCSVWriter) Close() {
	if s.writer != nil {
		s.writer.Flush()
	}
	if s.file != nil {
		_ = s.file.Close()
	}
}

type ScrapedSidecarRecord struct {
	Lead          utils.Lead `json:"lead"`
	MarkdownPages []string   `json:"markdown_pages"`
}

type streamingSidecar struct {
	file *os.File
}

func openStreamingSidecar(path string) (*streamingSidecar, error) {
	if dir := filepath.Dir(path); dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0755); err != nil {
			return nil, err
		}
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err != nil {
		return nil, err
	}
	return &streamingSidecar{file: f}, nil
}

func (s *streamingSidecar) Write(rec ScrapedSidecarRecord) error {
	b, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	if _, err := s.file.Write(append(b, '\n')); err != nil {
		return err
	}
	return s.file.Sync()
}

func (s *streamingSidecar) Close() {
	if s.file != nil {
		_ = s.file.Close()
	}
}

const ollamaCacheResetInterval = 250

type aiGeneratorFunc func(markdownPages []string, email string, companyName string) (string, string, error)

// runAIFromSidecar runs Stage 3 GPU AI inference on a .scraped.jsonl sidecar and streams leads to outputFileName.
func runAIFromSidecar(sidecarPath, outputFileName string, historyDomains map[string]bool) error {
	return runAIFromSidecarWithConfig(sidecarPath, outputFileName, historyDomains, utils.GenerateIcebreakerCondensedChecked, 2*time.Second, utils.ResetOllamaCache, ollamaCacheResetInterval)
}

func runAIFromSidecarWithGenerator(sidecarPath, outputFileName string, historyDomains map[string]bool, generate aiGeneratorFunc, retryBaseDelay time.Duration) error {
	return runAIFromSidecarWithConfig(sidecarPath, outputFileName, historyDomains, generate, retryBaseDelay, nil, 0)
}

func runAIFromSidecarWithConfig(sidecarPath, outputFileName string, historyDomains map[string]bool, generate aiGeneratorFunc, retryBaseDelay time.Duration, resetCache func() error, resetInterval int) error {
	f, err := os.Open(sidecarPath)
	if err != nil {
		return err
	}
	defer f.Close()

	csvStream, existingDomains, err := openStreamingCSV(outputFileName)
	if err != nil {
		return err
	}
	defer csvStream.Close()

	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 64*1024), 16*1024*1024)

	seenDomains := make(map[string]bool)
	for k, v := range historyDomains {
		seenDomains[k] = v
	}
	for k, v := range existingDomains {
		seenDomains[k] = v
	}

	fmt.Printf("Starting Stage 3 AI inference from %s -> streaming to %s...\n", sidecarPath, outputFileName)
	processed := 0
	skipped := 0
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var rec ScrapedSidecarRecord
		if err := json.Unmarshal([]byte(line), &rec); err != nil {
			fmt.Printf("Warning: skipping malformed sidecar line: %v\n", err)
			continue
		}
		lead := rec.Lead
		if lead.Email == "" || len(rec.MarkdownPages) == 0 {
			continue
		}
		if utils.IsBlockedDomain(lead.Website) {
			skipped++
			continue
		}
		d := utils.NormalizeDomain(lead.Website)
		if d != "" && seenDomains[d] {
			skipped++
			continue
		}
		if d != "" {
			seenDomains[d] = true
		}

		processed++
		fmt.Printf("\n>>> [%d] %s\n", processed, lead.CompanyName)
		fmt.Printf("    Website: %s | Email: %s\n", lead.Website, lead.Email)

		t0 := time.Now()
		var firstName, icebreaker string
		var genErr error
		const maxAttempts = 3
		for attempt := 1; attempt <= maxAttempts; attempt++ {
			firstName, icebreaker, genErr = generate(rec.MarkdownPages, lead.Email, lead.CompanyName)
			if genErr == nil && strings.TrimSpace(icebreaker) != "" {
				break
			}
			if attempt < maxAttempts {
				delay := time.Duration(attempt) * retryBaseDelay
				fmt.Printf("    [!] Attempt %d/%d incomplete for %s (err=%v); retrying in %s...\n", attempt, maxAttempts, lead.CompanyName, genErr, delay)
				time.Sleep(delay)
			}
		}
		if genErr != nil {
			return fmt.Errorf("AI backend failed on lead %s (%s) after %d attempts: %w", lead.CompanyName, lead.Website, maxAttempts, genErr)
		}
		if strings.TrimSpace(icebreaker) == "" {
			fmt.Printf("    [!] Empty icebreaker for %s; skipping write so resume can retry later\n", lead.CompanyName)
			continue
		}
		lead.FirstName = firstName
		lead.Icebreaker = icebreaker

		fmt.Printf("    Extracted Name: '%s' | Inference: %s\n", firstName, time.Since(t0).Round(time.Millisecond))
		fmt.Printf("    Greeting: %s\n", strings.Split(icebreaker, "\n")[0])

		if err := csvStream.WriteLead(lead); err != nil {
			fmt.Printf("Warning: failed to write CSV row for %s: %v\n", lead.CompanyName, err)
		}

		if resetCache != nil && resetInterval > 0 && processed%resetInterval == 0 {
			fmt.Printf("    [~] Flushing Ollama prompt cache after %d leads to keep RAM bounded...\n", processed)
			if err := resetCache(); err != nil {
				fmt.Printf("    [!] Warning: failed to flush Ollama cache: %v\n", err)
			} else if retryBaseDelay >= 100*time.Millisecond {
				time.Sleep(1 * time.Second)
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	fmt.Printf("\nStage 3 complete! Processed %d leads (%d skipped/already done) -> %s\n", processed, skipped, outputFileName)
	return nil
}
func processLead(lead utils.Lead, seenLeadsWebsites *SafeSeenLeadsWebsites, client *http.Client) (utils.Lead, error) {
	var start = time.Now()

	// Checks if the lead has been processed before
	seenLeadsWebsites.mu.Lock()
	if slices.Contains(seenLeadsWebsites.websites, lead.Website) {
		seenLeadsWebsites.mu.Unlock()
		fmt.Println("Skipping website processed in a previous run:", lead.Website)
		return utils.Lead{}, nil
	}

	// Adds the lead to the seenLeadsWebsites slice
	seenLeadsWebsites.websites = append(seenLeadsWebsites.websites, lead.Website)
	seenLeadsWebsites.mu.Unlock()

	fmt.Println("Getting the emails and markdown for:", lead.CompanyName)
	emails, markdown, err := getEmailsAndMarkdown(lead.Website, client)
	if err != nil {
		fmt.Println("Error getting the emails and markdown. Recieved error:", err)
	}

	if len(emails) == 0 {
		fmt.Println("Found no emails for:", lead.CompanyName)
		return utils.Lead{}, nil
	}

	fmt.Println("Got the emails and markdown for", lead.CompanyName)
	lead.Email = getBestEmail(emails, lead.Website, lead.CompanyName)
	for _, em := range emails {
		if !strings.EqualFold(em, lead.Email) {
			lead.SecondaryEmail = em
			break
		}
	}

	println("Generating icebreaker for", lead.CompanyName)
	firstName, icebreaker := utils.GenerateIcebreakerCondensed(markdown, lead.Email, lead.CompanyName)
	lead.FirstName = firstName
	lead.Icebreaker = icebreaker

	var duration = time.Since(start)
	fmt.Println(lead.CompanyName + " took: " + duration.String())
	return lead, nil
}

// Splits the lead array up into multiple chunks
func splitLeadsUp(leads []utils.Lead, numOfChunks int) [][]utils.Lead {
	var leadChunks [][]utils.Lead
	total := len(leads)

	if numOfChunks <= 0 {
		return nil // or return the whole slice as one chunk
	}
	if numOfChunks > total {
		numOfChunks = total
	}

	chunkSize := total / numOfChunks
	remainder := total % numOfChunks

	start := 0
	for i := 0; i < numOfChunks; i++ {
		// Add 1 to the chunk size for the first 'remainder' chunks to spread leftovers evenly
		size := chunkSize
		if i < remainder {
			size++
		}
		end := start + size
		leadChunks = append(leadChunks, leads[start:end])
		start = end
	}

	return leadChunks
}

func getEmailsAndMarkdown(website string, client *http.Client) ([]string, []string, error) {

	var emails = []string{}
	var markdown = []string{}

	// Gets the homepage's HTML
	var homepageHTML, err = getWebsiteHTML(website, client)
	if err != nil {
		fmt.Println("Failed to get homepage's HTML:", err)
	}

	emails = append(emails, getEmailsFromHTML(homepageHTML, website)...)
	markdown = append(markdown, convertHTMLToMarkdown(homepageHTML))

	// Gets 10 internal links from the website (exluding blog and post pages)
	links, err := getInternalLinks(website, homepageHTML)
	if err != nil {
		fmt.Println("Failed to get internal links:", err)
	}

	for _, link := range links {
		var pageHTML, err = getWebsiteHTML(link, client)
		if err != nil {
			fmt.Printf("Failed to get page to %s. Recieved error: %v\n", link, err)
		}

		emails = append(emails, getEmailsFromHTML(pageHTML, link)...)
		markdown = append(markdown, convertHTMLToMarkdown(pageHTML))
	}

	return emails, markdown, nil
}

func getWebsiteHTML(reqURL string, client *http.Client) (string, error) {
	// 1. Try the "Fast" mode (direct HTTP request)
	req, err := http.NewRequest("GET", reqURL, nil)
	if err != nil {
		return "", fmt.Errorf("Failed to create request: %w", err)
	}
	// Add a common User-Agent to avoid being blocked by simple anti-bot measures
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/91.0.4472.124 Safari/537.36")

	resp, err := client.Do(req)

	isJSOnly := false
	var bodyBytes []byte
	if err == nil {
		defer resp.Body.Close()
		bodyBytes, _ = io.ReadAll(resp.Body)
		html := string(bodyBytes)

		// If the page is too small, or contains common JS-only signatures, we might need a browser
		if len(html) < 1500 || strings.Contains(html, "<div id=\"app\">") || strings.Contains(html, "<div id=\"root\">") || (strings.Contains(html, "javascript") && !strings.Contains(html, "<body")) {
			isJSOnly = true
		}
	}

	// 2. Fallback to "Headless" mode if Fast mode failed or returned an empty/JS-only page
	if err != nil || isJSOnly {
		headlessHTML, headlessErr := getWebsiteHTMLHeadless(reqURL)
		if headlessErr == nil {
			return headlessHTML, nil
		}
		// If both fail, return the original error from Fast mode (or headless error if Fast mode didn't even have one)
		if err != nil {
			return "", err
		}
		return string(bodyBytes), nil // Return what we got from Fast mode even if it was short
	}

	return string(bodyBytes), nil
}

func getWebsiteHTMLHeadless(reqURL string) (string, error) {
	// Acquire semaphore
	headlessSemaphore <- struct{}{}
	defer func() { <-headlessSemaphore }()

	// Create context with timeout
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	// Create chrome instance
	ctx, cancel = chromedp.NewContext(ctx)
	defer cancel()

	var html string
	err := chromedp.Run(ctx,
		chromedp.Navigate(reqURL),
		// Wait for body to be visible or a short sleep to allow JS to run
		chromedp.Sleep(3*time.Second),
		chromedp.OuterHTML("html", &html),
	)

	if err != nil {
		return "", err
	}

	return html, nil
}

func getInternalLinks(homepageURL string, htmlContent string) ([]string, error) {
	var priorityLinks []string
	var otherLinks []string

	baseURL, err := url.Parse(homepageURL)
	if err != nil {
		fmt.Println("Invalid base URL:", err)
		return nil, err
	}

	doc, err := html.Parse(strings.NewReader(htmlContent))
	if err != nil {
		return nil, fmt.Errorf("HTML parse error: %w", err)
	}

	// Keywords to prioritize (Contact, About, Team info usually has the best emails/story)
	priorityKeywords := []string{"contact", "about", "team", "staff", "story", "services", "legal", "privacy", "home"}

	// Determine the root homepage to compare against
	rootURL := baseURL.Scheme + "://" + baseURL.Host
	rootURLWithSlash := rootURL + "/"

	// Traverses the HTML
	var traverse func(*html.Node)
	traverse = func(node *html.Node) {
		if node.Type == html.ElementNode && node.Data == "a" {
			for _, attr := range node.Attr {
				if attr.Key == "href" {
					href := strings.TrimSpace(attr.Val)
					if href == "" || strings.HasPrefix(href, "mailto:") || strings.HasPrefix(href, "javascript:") || strings.HasPrefix(href, "tel:") {
						continue
					}

					parsed, err := url.Parse(href)
					if err != nil {
						continue
					}

					resolved := baseURL.ResolveReference(parsed)

					// Only collect links from the same domain
					if resolved.Host == baseURL.Host {
						link := resolved.String()
						linkLower := strings.ToLower(link)

						// Skip if it's the EXACT page we are currently on
						if link == homepageURL || link == homepageURL+"/" {
							continue
						}

						// Skip duplicates already in our lists
						if slices.Contains(priorityLinks, link) || slices.Contains(otherLinks, link) {
							continue
						}

						// Check if it's a priority link
						isPriority := false
						// If this link points to the root homepage and our starting URL wasn't the root, prioritize it
						if (link == rootURL || link == rootURLWithSlash) && (homepageURL != rootURL && homepageURL != rootURLWithSlash) {
							isPriority = true
						} else {
							for _, keyword := range priorityKeywords {
								if strings.Contains(linkLower, keyword) {
									isPriority = true
									break
								}
							}
						}

						if isPriority {
							priorityLinks = append(priorityLinks, link)
						} else {
							otherLinks = append(otherLinks, link)
						}
					}
				}
			}
		}

		for child := node.FirstChild; child != nil; child = child.NextSibling {
			traverse(child)
		}
	}
	traverse(doc)

	// Combine them, putting priority links first
	allLinks := append(priorityLinks, otherLinks...)

	// Limit to the first 10 unique links
	if len(allLinks) > 10 {
		return allLinks[:10], nil
	}
	return allLinks, nil
}

func getEmailsFromHTML(htmlStr string, websiteURL string) []string {
	var emailRegex = `[a-zA-Z0-9.\-+]+@[a-zA-Z0-9.\-+]+\.[a-zA-Z]+`

	re := regexp.MustCompile(emailRegex)
	matches := re.FindAllString(htmlStr, -1)

	unique := make(map[string]bool)
	var result []string

	for _, email := range matches {
		email = strings.ToLower(email)
		// Filter out file extensions that match the email regex
		if strings.HasSuffix(email, ".png") || strings.HasSuffix(email, ".jpg") || strings.HasSuffix(email, ".jpeg") || strings.HasSuffix(email, ".gif") || strings.HasSuffix(email, ".webp") || strings.HasSuffix(email, ".svg") {
			continue
		}
		// Filter out common web development or internal tools emails
		if strings.Contains(email, "sentry") || strings.HasPrefix(email, "no-reply") || strings.HasPrefix(email, "noreply") {
			continue
		}

		if !unique[email] {
			unique[email] = true
			result = append(result, email)
		}
	}
	return result
}

func getBestEmail(emails []string, websiteURL string, companyName string) string {
	if len(emails) == 0 {
		return ""
	}

	baseURL, err := url.Parse(websiteURL)
	domain := ""
	if err == nil && baseURL != nil {
		domain = baseURL.Hostname()
	}
	domainWithoutWWW := strings.TrimPrefix(domain, "www.")
	baseName := strings.Split(domainWithoutWWW, ".")[0]

	companyNameLower := strings.ToLower(companyName)
	companyWords := strings.Fields(companyNameLower)

	// 1. Prioritize emails that match the domain
	for _, email := range emails {
		if domainWithoutWWW != "" && strings.Contains(email, domainWithoutWWW) {
			return email
		}
		if baseName != "" && strings.Contains(email, baseName) {
			return email
		}
	}

	// 2. Prioritize emails that contain a significant word from the company name
	for _, email := range emails {
		for _, word := range companyWords {
			if len(word) > 3 && strings.Contains(email, word) {
				return email
			}
		}
	}

	// 3. Prioritize common mail providers (gmail, yahoo, etc.)
	for _, email := range emails {
		if isDomainFromCommonProvider(email) {
			return email
		}
	}

	// 4. If none of the above match, just return the first email found
	return emails[0]
}

func convertHTMLToMarkdown(html string) string {
	markdown, err := htmltomarkdown.ConvertString(html)
	if err != nil {
		fmt.Println("Couldn't convert HTML to markdown. Recieved error:", err)
	}

	// Limits the markdown to 10,000 characters to not use too many tokens
	if len(markdown) > 10000 {
		return markdown[:10000]
	}
	return markdown
}

func isDomainFromCommonProvider(email string) bool {
	var commonMailProviders = []string{
		"gmail.com", "yahoo.com", "outlook.com", "hotmail.com", "icloud.com",
		"btinternet.com", "btconnect.com", "gmail.co.uk", "yahoo.co.uk",
		"outlook.co.uk", "hotmail.co.uk", "icloud.co.uk", "btinternet.co.uk",
		"btconnect.co.uk", "live.co.uk", "live.com", "mail.com", "mail.co.uk",
		"aol.com", "aol.co.uk",
	}

	for _, provider := range commonMailProviders {
		if strings.Contains(email, provider) {
			return true
		}

	}

	return false
}

func saveToCSVFile(processedLeads []utils.Lead, outputFileName string) error {
	file, err := os.Create(outputFileName)
	if err != nil {
		fmt.Println("Couldn't create output file. Recieved error:", err)
		return err
	}
	defer file.Close()

	writer := csv.NewWriter(file)
	defer writer.Flush()

	// Writes the headers
	writer.Write([]string{"Company Name", "Search Query", "Category", "First Name", "Email", "Secondary Email (CC)", "Website", "Phone Number", "Icebreaker"})

	// Writes each lead as a row
	for _, lead := range processedLeads {
		var row = []string{lead.CompanyName, lead.Query, lead.Category, lead.FirstName, lead.Email, lead.SecondaryEmail, lead.Website, lead.PhoneNumber, lead.Icebreaker}
		writer.Write(row)
	}

	return nil
}

func splitKeywordsUp(keywordsFileName string) []string {
	// Gets the epoch time
	var epochTime = time.Now().Unix()
	var fileNames = []string{}

	err := os.Mkdir("temp", 0755)
	if err != nil {
		fmt.Println("Failed to create the temp directory. Recieved error:", err)
	}

	file, err := os.Open(keywordsFileName)
	if err != nil {
		fmt.Println("Failed to keywords file. Recieved error:", err)
	}
	defer file.Close()

	// Scans the file
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		filename := "temp/" + line + "_" + strconv.Itoa(int(epochTime)) + ".txt"
		filename = strings.Replace(filename, " ", "_", -1)

		formattedLine := line
		if !strings.Contains(line, "#!#") {
			formattedLine = fmt.Sprintf("%s #!# %s", line, line)
		}

		err := os.WriteFile(filename, []byte(formattedLine), 0644)
		if err != nil {
			fmt.Println("Failed to create keyword file", filename+". Recieved error:", err)
			continue
		}

		fileNames = append(fileNames, filename)
	}

	if err := scanner.Err(); err != nil {
		fmt.Println("Error when reading keywords file. Recieved error:", err)
	}

	return fileNames
}

func runScraper(keywordFileName string, outputFileName string) error {
	// output, err := exec.Command("google-maps-scraper", "-input", keywordFileName, "-results", outputFileName, "-c", "10", "-exit-on-inactivity", "3m").CombinedOutput()
	//
	// stdout, err := cmd.StdoutPipe()
	//
	//    if len(outputAsString) > 0 {
	//        fmt.Println("--- Scraper Live Output ---")
	//        fmt.Println(outputAsString)
	//        fmt.Println("--------------------------")
	//    }
	//
	// if err != nil {
	// 	fmt.Println(err.Error())
	// 	fmt.Errorf("scraper error: %v\nOutput:\n%s", err)
	// }
	//
	// return nil

	// 1. Create the command object with its arguments and process group isolation.
	cmd := exec.Command("google-maps-scraper",
		"-input", keywordFileName,
		"-results", outputFileName,
		"-c", "10",
		"-exit-on-inactivity", "1m",
	)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	// Ensure any orphaned child processes (like node or headless_shell) are cleaned up on exit
	defer func() {
		if cmd.Process != nil && cmd.Process.Pid > 0 {
			_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	}()

	// 2. Create pipes to capture the command's stdout and stderr.
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("error creating stdout pipe: %v", err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("error creating stderr pipe: %v", err)
	}

	// 3. Start the command. This runs it in the background.
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("error starting command: %v", err)
	}

	fmt.Println("--- Scraper Live Output ---")

	var sawScrapemateExited atomic.Bool
	var sawInactivityExit atomic.Bool
	exitSignalCh := make(chan struct{}, 2)

	notifyExitMarker := func(line string) {
		if strings.Contains(line, "scrapemate exited") {
			if sawScrapemateExited.CompareAndSwap(false, true) {
				select {
				case exitSignalCh <- struct{}{}:
				default:
				}
			}
		} else if strings.Contains(line, "exiting because of inactivity") {
			if sawInactivityExit.CompareAndSwap(false, true) {
				select {
				case exitSignalCh <- struct{}{}:
				default:
				}
			}
		}
	}

	// 4. Read stdout/stderr without blocking on large JSON log lines.
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			fmt.Println(line)
			notifyExitMarker(line)
		}
	}()

	go func() {
		scanner := bufio.NewScanner(stderr)
		scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
		for scanner.Scan() {
			line := scanner.Text()
			fmt.Fprintln(os.Stderr, line)
			notifyExitMarker(line)
		}
	}()

	// 5. Wait for the command to finish, with automatic Playwright hang recovery after exit markers.
	waitDone := make(chan error, 1)
	go func() {
		waitDone <- cmd.Wait()
	}()

	forcedCleanup := false
	select {
	case err = <-waitDone:
	case <-exitSignalCh:
		select {
		case err = <-waitDone:
		case <-time.After(20 * time.Second):
			fmt.Println("⚠️  Scraper hung on exit after completion marker; terminating Playwright process group...")
			forcedCleanup = true
			if cmd.Process != nil && cmd.Process.Pid > 0 {
				_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			}
			err = <-waitDone
		}
	}

	fmt.Println("--------------------------")

	if err != nil {
		if forcedCleanup && sawScrapemateExited.Load() {
			if info, statErr := os.Stat(outputFileName); statErr == nil && info.Size() > 0 {
				fmt.Println("Scraper results verified on disk after Playwright cleanup.")
				return nil
			}
		}
		return fmt.Errorf("scraper command finished with error: %v", err)
	}

	fmt.Println("Scraper finished successfully.")
	return nil
}

func runPipeline(keywordFileName string, outputFileName string, seenLeadsWebsites *SafeSeenLeadsWebsites, allProcessedLeads *SafeAllProcessedLeads) {
	// Reads the email, phone number, and website from the results
	var leads = utils.ReadCSV(keywordFileName)
	if len(leads) == 0 {
		return
	}

	var wg sync.WaitGroup
	// var numOfGoroutines = 5
	var numOfGoroutines = 130
	client := http.Client{
		Timeout: 10 * time.Second,
	}

	// Splits the leads into chunks, one chunk per goroutine
	var leadChunks = splitLeadsUp(leads, numOfGoroutines)
	var keywordProcessedLeads SafeAllProcessedLeads

	// Starts a goroutine for each chunk
	for _, chunk := range leadChunks {
		wg.Add(1)

		// This anonymous function stops you from needing
		// to loop over the chunk inside the processLead() function
		go func(c []utils.Lead) {
			defer wg.Done()

			for _, lead := range chunk {
				processedLead, err := processLead(lead, seenLeadsWebsites, &client)
				if err != nil {
					fmt.Println("Error processing", lead.CompanyName, "Recieved Error:", err)
					continue
				}

				if processedLead.Email != "" {
					allProcessedLeads.mu.Lock()
					allProcessedLeads.leads = append(allProcessedLeads.leads, processedLead)
					allProcessedLeads.mu.Unlock()

					keywordProcessedLeads.mu.Lock()
					keywordProcessedLeads.leads = append(keywordProcessedLeads.leads, processedLead)
					keywordProcessedLeads.mu.Unlock()
				}
			}
		}(chunk)
	}

	wg.Wait()

	fmt.Println("Saving results to the CSV...")
	// Saves the final results in the output file specified by the user
	saveToCSVFile(keywordProcessedLeads.leads, outputFileName)
	fmt.Println("Complete!")
}
