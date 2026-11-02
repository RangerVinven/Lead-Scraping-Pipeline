package main

import (
	"Lead-Automation-Pipeline/cmd/utils"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	DefaultHomeserverHost = "192.168.1.124"
	DefaultHomeserverUser = "daniel"
)

type JobStage string

const (
	StageCreated JobStage = "created"
	StageMaps    JobStage = "maps_scraped"
	StageWeb     JobStage = "web_scraped"
	StageAI      JobStage = "completed"
)

type JobStatus string

const (
	StatusIdle      JobStatus = "idle"
	StatusRunning   JobStatus = "running"
	StatusCompleted JobStatus = "completed"
	StatusFailed    JobStatus = "failed"
)

type WebLead struct {
	ID            string   `json:"id"`
	CompanyName   string   `json:"company_name"`
	Website       string   `json:"website"`
	Domain        string   `json:"domain"`
	Phone         string   `json:"phone"`
	Email         string   `json:"email"`
	AllEmails     []string `json:"all_emails"`
	FirstName     string   `json:"first_name"`
	Icebreaker    string   `json:"icebreaker"`
	PagesScraped  int      `json:"pages_scraped"`
	Stage         JobStage `json:"stage"`
	MarkdownPages []string `json:"markdown_pages,omitempty"`
}

type Job struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	CreatedAt    time.Time `json:"created_at"`
	UpdatedAt    time.Time `json:"updated_at"`
	Queries      []string  `json:"queries"`
	TargetStage  JobStage  `json:"target_stage"`
	CurrentStage JobStage  `json:"current_stage"`
	Status       JobStatus `json:"status"`
	Offload      string    `json:"offload"` // "none" or "maps"
	CustomTemplate string  `json:"custom_template,omitempty"`
	ProgressMsg  string    `json:"progress_msg"`
	ErrorMsg     string    `json:"error_msg,omitempty"`
	Logs         []string  `json:"logs"`
	Leads        []WebLead `json:"leads"`
	mu           sync.Mutex `json:"-"`
}

func (j *Job) AppendLog(msg string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	entry := fmt.Sprintf("[%s] %s", time.Now().Format("15:04:05"), msg)
	j.Logs = append(j.Logs, entry)
	j.ProgressMsg = msg
	j.UpdatedAt = time.Now()
}

type JobStore struct {
	mu      sync.RWMutex
	jobs    map[string]*Job
	dataDir string
}

var globalStore *JobStore

func NewJobStore(dataDir string) *JobStore {
	_ = os.MkdirAll(dataDir, 0755)
	store := &JobStore{
		jobs:    make(map[string]*Job),
		dataDir: dataDir,
	}
	store.loadAll()
	return store
}

func (s *JobStore) loadAll() {
	files, err := os.ReadDir(s.dataDir)
	if err != nil {
		return
	}
	for _, f := range files {
		if strings.HasSuffix(f.Name(), ".json") {
			path := filepath.Join(s.dataDir, f.Name())
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			var job Job
			if err := json.Unmarshal(data, &job); err == nil {
				if job.Status == StatusRunning {
					job.Status = StatusIdle // Reset interrupted jobs
					job.ProgressMsg = "Interrupted (ready to resume)"
				}
				s.jobs[job.ID] = &job
			}
		}
	}
}

func (s *JobStore) Save(job *Job) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	job.UpdatedAt = time.Now()
	data, err := json.MarshalIndent(job, "", "  ")
	if err != nil {
		return err
	}
	path := filepath.Join(s.dataDir, fmt.Sprintf("job_%s.json", job.ID))
	return os.WriteFile(path, data, 0644)
}

func (s *JobStore) Get(id string) *Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.jobs[id]
}

func (s *JobStore) List() []*Job {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var list []*Job
	for _, j := range s.jobs {
		list = append(list, j)
	}
	// Sort newest first
	slices.SortFunc(list, func(a, b *Job) int {
		return b.CreatedAt.Compare(a.CreatedAt)
	})
	return list
}

func (s *JobStore) Delete(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.jobs, id)
	path := filepath.Join(s.dataDir, fmt.Sprintf("job_%s.json", id))
	_ = os.Remove(path)
}

// StartWebServer initializes and serves the Lead Automation Pipeline Web UI
func StartWebServer(port int) {
	dataDir := "webdata/jobs"
	globalStore = NewJobStore(dataDir)

	mux := http.NewServeMux()

	// API Routes
	mux.HandleFunc("/api/jobs", handleJobs)
	mux.HandleFunc("/api/jobs/", handleJobDetails)
	mux.HandleFunc("/api/jobs/combine", handleCombineJobs)
	mux.HandleFunc("/api/system/status", handleSystemStatus)

	// Single Page App UI
	mux.HandleFunc("/", handleIndexHTML)

	addr := fmt.Sprintf(":%d", port)
	fmt.Printf("\n=======================================================\n")
	fmt.Printf("🚀 Lead Automation Web UI listening on http://localhost:%d\n", port)
	fmt.Printf("   Homeserver Target: %s@%s\n", DefaultHomeserverUser, DefaultHomeserverHost)
	fmt.Printf("   Local AI Model:    qwen2.5:7b (Ollama on GPU)\n")
	fmt.Printf("=======================================================\n\n")

	if err := http.ListenAndServe(addr, mux); err != nil {
		fmt.Printf("Web server error: %v\n", err)
	}
}

func handleJobs(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		jobs := globalStore.List()
		// Return light version without heavy lead markdown for index list
		type LightJob struct {
			ID           string    `json:"id"`
			Name         string    `json:"name"`
			CreatedAt    time.Time `json:"created_at"`
			UpdatedAt    time.Time `json:"updated_at"`
			Queries      []string  `json:"queries"`
			TargetStage  JobStage  `json:"target_stage"`
			CurrentStage JobStage  `json:"current_stage"`
			Status       JobStatus `json:"status"`
			Offload      string    `json:"offload"`
			ProgressMsg  string    `json:"progress_msg"`
			LeadCount    int       `json:"lead_count"`
			EmailCount   int       `json:"email_count"`
			AICount      int       `json:"ai_count"`
		}

		var summary []LightJob
		for _, j := range jobs {
			j.mu.Lock()
			emails := 0
			ais := 0
			for _, l := range j.Leads {
				if l.Email != "" {
					emails++
				}
				if l.Icebreaker != "" {
					ais++
				}
			}
			summary = append(summary, LightJob{
				ID:           j.ID,
				Name:         j.Name,
				CreatedAt:    j.CreatedAt,
				UpdatedAt:    j.UpdatedAt,
				Queries:      j.Queries,
				TargetStage:  j.TargetStage,
				CurrentStage: j.CurrentStage,
				Status:       j.Status,
				Offload:      j.Offload,
				ProgressMsg:  j.ProgressMsg,
				LeadCount:    len(j.Leads),
				EmailCount:   emails,
				AICount:      ais,
			})
			j.mu.Unlock()
		}
		_ = json.NewEncoder(w).Encode(summary)
		return
	}

	if r.Method == http.MethodPost {
		var req struct {
			Name           string   `json:"name"`
			QueriesRaw     string   `json:"queries_raw"`
			Queries        []string `json:"queries"`
			TargetStage    string   `json:"target_stage"`
			Offload        string   `json:"offload"`
			CustomTemplate string   `json:"custom_template"`
			AutoStart      bool     `json:"auto_start"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}

		var queryList []string
		if len(req.Queries) > 0 {
			queryList = req.Queries
		} else if req.QueriesRaw != "" {
			lines := strings.Split(req.QueriesRaw, "\n")
			for _, l := range lines {
				trimmed := strings.TrimSpace(l)
				if trimmed != "" {
					queryList = append(queryList, trimmed)
				}
			}
		}

		if len(queryList) == 0 {
			http.Error(w, "At least one search query is required", http.StatusBadRequest)
			return
		}

		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = queryList[0]
			if len(queryList) > 1 {
				name += fmt.Sprintf(" (+%d more)", len(queryList)-1)
			}
		}

		targetStage := JobStage(req.TargetStage)
		if targetStage == "" {
			targetStage = StageAI
		}

		offload := req.Offload
		if offload == "" {
			offload = "none"
		}

		jobID := fmt.Sprintf("%d", time.Now().UnixNano()/1e6)
		job := &Job{
			ID:             jobID,
			Name:           name,
			CreatedAt:      time.Now(),
			UpdatedAt:      time.Now(),
			Queries:        queryList,
			TargetStage:    targetStage,
			CurrentStage:   StageCreated,
			Status:         StatusIdle,
			Offload:        offload,
			CustomTemplate: strings.TrimSpace(req.CustomTemplate),
			ProgressMsg:    "Created and ready to run",
			Logs:           []string{fmt.Sprintf("[%s] Job created with %d queries", time.Now().Format("15:04:05"), len(queryList))},
		}

		globalStore.mu.Lock()
		globalStore.jobs[job.ID] = job
		globalStore.mu.Unlock()
		_ = globalStore.Save(job)

		if req.AutoStart {
			go executeJob(job, targetStage)
		}

		_ = json.NewEncoder(w).Encode(job)
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func handleJobDetails(w http.ResponseWriter, r *http.Request) {
	// Path format: /api/jobs/{id} or /api/jobs/{id}/run or /api/jobs/{id}/export
	path := strings.TrimPrefix(r.URL.Path, "/api/jobs/")
	parts := strings.Split(path, "/")
	id := parts[0]

	job := globalStore.Get(id)
	if job == nil {
		http.Error(w, "Job not found", http.StatusNotFound)
		return
	}

	// Action: Export
	if len(parts) >= 2 && parts[1] == "export" {
		format := r.URL.Query().Get("format")
		if format == "json" {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"leads_%s.json\"", job.ID))
			_ = json.NewEncoder(w).Encode(job.Leads)
			return
		}

		// CSV default
		w.Header().Set("Content-Type", "text/csv")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"leads_%s.csv\"", job.ID))
		writer := csv.NewWriter(w)
		_ = writer.Write([]string{"Company Name", "First Name", "Email", "Website", "Phone Number", "Icebreaker", "Pages Scraped", "Stage"})
		for _, l := range job.Leads {
			_ = writer.Write([]string{
				l.CompanyName,
				l.FirstName,
				l.Email,
				l.Website,
				l.Phone,
				l.Icebreaker,
				strconv.Itoa(l.PagesScraped),
				string(l.Stage),
			})
		}
		writer.Flush()
		return
	}

	// Action: Run / Resume
	if len(parts) >= 2 && parts[1] == "run" && r.Method == http.MethodPost {
		if job.Status == StatusRunning {
			http.Error(w, "Job is already running", http.StatusConflict)
			return
		}

		var req struct {
			TargetStage    string  `json:"target_stage"`
			Offload        string  `json:"offload"`
			CustomTemplate *string `json:"custom_template"`
			ResetStage     string  `json:"reset_stage"` // e.g. "created" to re-scrape from scratch
		}
		_ = json.NewDecoder(r.Body).Decode(&req)

		targetStage := JobStage(req.TargetStage)
		if targetStage != "" {
			job.TargetStage = targetStage
		}
		if req.Offload != "" {
			job.Offload = req.Offload
		}
		if req.CustomTemplate != nil {
			job.CustomTemplate = strings.TrimSpace(*req.CustomTemplate)
		}
		if req.ResetStage == "created" {
			job.CurrentStage = StageCreated
			job.Leads = nil
			job.AppendLog("Job reset to Stage 1 per user request")
		}
		job.UpdatedAt = time.Now()
		_ = globalStore.Save(job)

		go executeJob(job, job.TargetStage)

		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"status": "started", "job_id": job.ID})
		return
	}

	// Action: Update Config (Offload, TargetStage, CustomTemplate, Name)
	if r.Method == http.MethodPatch || (r.Method == http.MethodPost && len(parts) >= 2 && parts[1] == "config") {
		var req struct {
			TargetStage    *string `json:"target_stage"`
			Offload        *string `json:"offload"`
			CustomTemplate *string `json:"custom_template"`
			Name           *string `json:"name"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			if req.TargetStage != nil && *req.TargetStage != "" {
				job.TargetStage = JobStage(*req.TargetStage)
			}
			if req.Offload != nil && *req.Offload != "" {
				job.Offload = *req.Offload
			}
			if req.CustomTemplate != nil {
				job.CustomTemplate = strings.TrimSpace(*req.CustomTemplate)
			}
			if req.Name != nil && *req.Name != "" {
				job.Name = *req.Name
			}
			job.UpdatedAt = time.Now()
			_ = globalStore.Save(job)
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(job)
		return
	}

	// Action: Delete
	if r.Method == http.MethodDelete {
		globalStore.Delete(id)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]bool{"deleted": true})
		return
	}

	// Default: GET job details
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(job)
}

func handleCombineJobs(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req struct {
		JobIDs  []string `json:"job_ids"`
		NewName string   `json:"new_name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	if len(req.JobIDs) < 2 {
		http.Error(w, "At least 2 jobs are required to combine", http.StatusBadRequest)
		return
	}

	var sourceJobs []*Job
	for _, id := range req.JobIDs {
		if j := globalStore.Get(id); j != nil {
			sourceJobs = append(sourceJobs, j)
		}
	}

	if len(sourceJobs) < 2 {
		http.Error(w, "Could not find at least 2 valid jobs to combine", http.StatusBadRequest)
		return
	}

	// Deduplication across all jobs by normalized domain
	seenDomains := make(map[string]*WebLead)
	var allQueries []string
	querySet := make(map[string]bool)

	for _, j := range sourceJobs {
		j.mu.Lock()
		for _, q := range j.Queries {
			if !querySet[q] {
				querySet[q] = true
				allQueries = append(allQueries, q)
			}
		}

		for _, l := range j.Leads {
			norm := utils.NormalizeDomain(l.Website)
			if norm == "" {
				continue
			}

			existing, found := seenDomains[norm]
			if !found {
				leadCopy := l
				leadCopy.Domain = norm
				seenDomains[norm] = &leadCopy
			} else {
				// Merge best data: if incoming has email or icebreaker, prefer it
				if existing.Email == "" && l.Email != "" {
					existing.Email = l.Email
					existing.AllEmails = l.AllEmails
				}
				if existing.FirstName == "" && l.FirstName != "" {
					existing.FirstName = l.FirstName
				}
				if existing.Icebreaker == "" && l.Icebreaker != "" {
					existing.Icebreaker = l.Icebreaker
				}
				if len(existing.MarkdownPages) == 0 && len(l.MarkdownPages) > 0 {
					existing.MarkdownPages = l.MarkdownPages
				}
				if l.Stage == StageAI {
					existing.Stage = StageAI
				} else if l.Stage == StageWeb && existing.Stage == StageMaps {
					existing.Stage = StageWeb
				}
			}
		}
		j.mu.Unlock()
	}

	var mergedLeads []WebLead
	for _, l := range seenDomains {
		mergedLeads = append(mergedLeads, *l)
	}

	name := strings.TrimSpace(req.NewName)
	if name == "" {
		name = fmt.Sprintf("Combined (%d jobs)", len(sourceJobs))
	}

	// Determine overall stage
	overallStage := StageMaps
	hasWeb := false
	hasAI := false
	for _, l := range mergedLeads {
		if l.Stage == StageWeb {
			hasWeb = true
		}
		if l.Stage == StageAI {
			hasAI = true
		}
	}
	if hasAI {
		overallStage = StageAI
	} else if hasWeb {
		overallStage = StageWeb
	}

	newJobID := fmt.Sprintf("%d", time.Now().UnixNano()/1e6)
	combinedJob := &Job{
		ID:           newJobID,
		Name:         name,
		CreatedAt:    time.Now(),
		UpdatedAt:    time.Now(),
		Queries:      allQueries,
		TargetStage:  overallStage,
		CurrentStage: overallStage,
		Status:       StatusCompleted,
		Offload:      "none",
		ProgressMsg:  fmt.Sprintf("Combined %d leads from %d jobs with deduplication", len(mergedLeads), len(sourceJobs)),
		Logs: []string{
			fmt.Sprintf("[%s] Merged %d jobs into unified dataset. Unique leads: %d", time.Now().Format("15:04:05"), len(sourceJobs), len(mergedLeads)),
		},
		Leads: mergedLeads,
	}

	globalStore.mu.Lock()
	globalStore.jobs[combinedJob.ID] = combinedJob
	globalStore.mu.Unlock()
	_ = globalStore.Save(combinedJob)

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(combinedJob)
}

func handleSystemStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	// Check Homeserver health
	serverHealth := "Available"
	serverErr := utils.CheckHomeserverHealth(DefaultHomeserverUser, DefaultHomeserverHost)
	if serverErr != nil {
		serverHealth = fmt.Sprintf("Unavailable (%v)", serverErr)
	}

	// Count active jobs
	jobs := globalStore.List()
	activeCount := 0
	totalLeads := 0
	totalEmails := 0
	totalIcebreakers := 0
	for _, j := range jobs {
		if j.Status == StatusRunning {
			activeCount++
		}
		totalLeads += len(j.Leads)
		for _, l := range j.Leads {
			if l.Email != "" {
				totalEmails++
			}
			if l.Icebreaker != "" {
				totalIcebreakers++
			}
		}
	}

	status := map[string]interface{}{
		"homeserver_host":    DefaultHomeserverHost,
		"homeserver_user":    DefaultHomeserverUser,
		"homeserver_status":  serverHealth,
		"local_model":        "qwen2.5:7b (GTX 1660 SUPER 6GB)",
		"active_jobs":        activeCount,
		"total_jobs":         len(jobs),
		"total_unique_leads": totalLeads,
		"total_emails_found": totalEmails,
		"total_icebreakers":  totalIcebreakers,
	}

	_ = json.NewEncoder(w).Encode(status)
}

// Background Job Execution Engine with Stage Gates
func executeJob(job *Job, targetStage JobStage) {
	job.Status = StatusRunning
	job.TargetStage = targetStage
	_ = globalStore.Save(job)

	defer func() {
		if r := recover(); r != nil {
			job.Status = StatusFailed
			job.ErrorMsg = fmt.Sprintf("Panic caught: %v", r)
			job.AppendLog(fmt.Sprintf("FATAL: %v", r))
			_ = globalStore.Save(job)
		}
	}()

	// ----------------------------------------------------
	// STAGE 1: GOOGLE MAPS SCRAPING
	// ----------------------------------------------------
	if job.CurrentStage == StageCreated || len(job.Leads) == 0 {
		job.AppendLog(fmt.Sprintf("▶ Starting Stage 1: Google Maps Scraping for %d queries...", len(job.Queries)))

		tempQueriesFile := fmt.Sprintf("temp/job_%s_queries.txt", job.ID)
		tempOutputFile := fmt.Sprintf("temp/job_%s_scraper_out.csv", job.ID)
		_ = os.WriteFile(tempQueriesFile, []byte(strings.Join(job.Queries, "\n")+"\n"), 0644)

		var scraperErr error
		if strings.EqualFold(job.Offload, "maps") {
			job.AppendLog("Checking homeserver Docker availability...")
			if err := utils.CheckHomeserverHealth(DefaultHomeserverUser, DefaultHomeserverHost); err != nil {
				job.AppendLog(fmt.Sprintf("Homeserver unavailable (%v). Falling back to local PC execution...", err))
				scraperErr = runScraper(tempQueriesFile, tempOutputFile)
			} else {
				job.AppendLog("Offloading Maps scraper to homeserver Docker container...")
				scraperErr = utils.RunRemoteDockerMapsScraper(DefaultHomeserverUser, DefaultHomeserverHost, tempQueriesFile, tempOutputFile)
				if scraperErr != nil {
					job.AppendLog(fmt.Sprintf("Remote container error: %v. Falling back to local PC...", scraperErr))
					scraperErr = runScraper(tempQueriesFile, tempOutputFile)
				}
			}
		} else {
			job.AppendLog("Running Google Maps scraper locally on PC...")
			scraperErr = runScraper(tempQueriesFile, tempOutputFile)
		}

		if scraperErr != nil {
			job.Status = StatusFailed
			job.ErrorMsg = scraperErr.Error()
			job.AppendLog(fmt.Sprintf("Maps scraping failed: %v", scraperErr))
			_ = globalStore.Save(job)
			return
		}

		// Parse results
		rawLeads := utils.ReadCSV(tempOutputFile)
		job.AppendLog(fmt.Sprintf("Extracted %d raw places from Google Maps.", len(rawLeads)))

		// Deduplicate leads by domain
		cleanLeads, dups := utils.DeduplicateLeads(rawLeads, nil)
		job.AppendLog(fmt.Sprintf("Deduplicated: %d unique business domains (%d duplicates skipped).", len(cleanLeads), dups))

		job.mu.Lock()
		job.Leads = nil
		for idx, cl := range cleanLeads {
			job.Leads = append(job.Leads, WebLead{
				ID:          fmt.Sprintf("%s_%d", job.ID, idx+1),
				CompanyName: cl.CompanyName,
				Website:     cl.Website,
				Domain:      utils.NormalizeDomain(cl.Website),
				Phone:       cl.PhoneNumber,
				Stage:       StageMaps,
			})
		}
		job.CurrentStage = StageMaps
		job.mu.Unlock()
		_ = globalStore.Save(job)

		// Check if target stage was only Maps
		if targetStage == StageMaps {
			job.Status = StatusCompleted
			job.AppendLog("✅ Stage 1 complete! Stopped at Stage 1 as requested.")
			_ = globalStore.Save(job)
			return
		}
	}

	// ----------------------------------------------------
	// STAGE 2: WEBSITE PRE-SCRAPING & EMAIL DISCOVERY
	// ----------------------------------------------------
	if job.CurrentStage == StageMaps || (job.CurrentStage == StageWeb && targetStage == StageAI) {
		job.AppendLog(fmt.Sprintf("▶ Starting Stage 2: Web Pre-Scraping for %d leads (10 concurrent workers)...", len(job.Leads)))

		httpClient := &http.Client{Timeout: 10 * time.Second}
		sem := make(chan struct{}, 10)
		var wg sync.WaitGroup

		leadsToScrape := job.Leads
		for i := range leadsToScrape {
			if len(leadsToScrape[i].MarkdownPages) > 0 && leadsToScrape[i].Email != "" {
				continue // already scraped
			}

			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()

				l := &leadsToScrape[idx]
				emails, markdown, err := getEmailsAndMarkdown(l.Website, httpClient)
				if err != nil {
					return
				}
				l.MarkdownPages = markdown
				l.PagesScraped = len(markdown)
				if len(emails) > 0 {
					l.AllEmails = emails
					l.Email = getBestEmail(emails, l.Website, l.CompanyName)
				}
				l.Stage = StageWeb
			}(i)
		}
		wg.Wait()

		job.mu.Lock()
		job.Leads = leadsToScrape
		job.CurrentStage = StageWeb
		foundEmails := 0
		for _, l := range job.Leads {
			if l.Email != "" {
				foundEmails++
			}
		}
		job.mu.Unlock()
		job.AppendLog(fmt.Sprintf("Web pre-scraping finished. Emails discovered for %d/%d leads.", foundEmails, len(job.Leads)))
		_ = globalStore.Save(job)

		if targetStage == StageWeb {
			job.Status = StatusCompleted
			job.AppendLog("✅ Stage 2 complete! Stopped at Stage 2 as requested.")
			_ = globalStore.Save(job)
			return
		}
	}

	// ----------------------------------------------------
	// STAGE 3: AI OUTREACH GENERATION (Qwen 2.5 7B GPU)
	// ----------------------------------------------------
	if job.CurrentStage == StageWeb || targetStage == StageAI {
		job.AppendLog(fmt.Sprintf("▶ Starting Stage 3: AI Cold Outreach Generation on local GPU (Qwen 2.5 7B)..."))

		for idx := range job.Leads {
			l := &job.Leads[idx]
			if l.Icebreaker != "" {
				continue // already generated
			}
			if len(l.MarkdownPages) == 0 {
				continue
			}

			job.AppendLog(fmt.Sprintf("Generating outreach for [%d/%d] %s...", idx+1, len(job.Leads), l.CompanyName))
			firstName, icebreaker := utils.GenerateIcebreakerCondensedWithTemplate(l.MarkdownPages, l.Email, l.CompanyName, job.CustomTemplate)
			l.FirstName = firstName
			l.Icebreaker = icebreaker
			l.Stage = StageAI

			_ = globalStore.Save(job)
		}

		job.CurrentStage = StageAI
		job.Status = StatusCompleted
		job.AppendLog("🏆 Stage 3 complete! Entire pipeline finished successfully.")
		_ = globalStore.Save(job)
	}
}
