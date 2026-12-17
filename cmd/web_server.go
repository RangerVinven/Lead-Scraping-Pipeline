package main

import (
	"Lead-Automation-Pipeline/cmd/utils"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	DefaultHomeserverHost = "192.168.1.124"
	DefaultHomeserverUser = "daniel"
	SpeechToTextDir       = "/home/daniel/Documents/Projects/Speech-To-Text"
	SpeechToTextPython    = "/home/daniel/Documents/Projects/Speech-To-Text/venv/bin/python"
	SpeechToTextScript    = "main.py"
)

type WhisperStatus struct {
	Running       bool   `json:"running"`
	PID           int    `json:"pid,omitempty"`
	Command       string `json:"command,omitempty"`
	MemoryMB      int    `json:"memory_mb,omitempty"`
	GPUActive     bool   `json:"gpu_active"`
	VRAMTotalMB   int    `json:"vram_total_mb,omitempty"`
	VRAMUsedMB    int    `json:"vram_used_mb,omitempty"`
	VRAMFreeMB    int    `json:"vram_free_mb,omitempty"`
	VRAMWarning   bool   `json:"vram_warning"`
	LastCheckedAt string `json:"last_checked_at"`
}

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
	ID              string   `json:"id"`
	CompanyName     string   `json:"company_name"`
	Query           string   `json:"query,omitempty"`
	Category        string   `json:"category,omitempty"`
	Website         string   `json:"website"`
	Domain          string   `json:"domain"`
	Phone           string   `json:"phone"`
	Email           string   `json:"email"`
	SecondaryEmail  string   `json:"secondary_email,omitempty"`
	AllEmails       []string `json:"all_emails"`
	FirstName       string   `json:"first_name"`
	Icebreaker      string   `json:"icebreaker"`
	TemplateVariant string   `json:"template_variant,omitempty"`
	PagesScraped    int      `json:"pages_scraped"`
	Stage           JobStage `json:"stage"`
	MarkdownPages   []string `json:"markdown_pages,omitempty"`
}

type TemplateVariantItem struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Content  string `json:"content"`
	Examples string `json:"examples,omitempty"`
}

type OutreachTemplate struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Content     string    `json:"content"`
	Examples    string    `json:"examples,omitempty"`
	IsDefault   bool      `json:"is_default,omitempty"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type Job struct {
	ID               string                `json:"id"`
	Name             string                `json:"name"`
	CreatedAt        time.Time             `json:"created_at"`
	UpdatedAt        time.Time             `json:"updated_at"`
	Queries          []string              `json:"queries"`
	TargetStage      JobStage              `json:"target_stage"`
	CurrentStage     JobStage              `json:"current_stage"`
	Status           JobStatus             `json:"status"`
	Offload          string                `json:"offload"` // "none" or "maps"
	CustomTemplate   string                `json:"custom_template,omitempty"`
	CustomExamples   string                `json:"custom_examples,omitempty"`
	TemplateVariants []TemplateVariantItem `json:"template_variants,omitempty"`
	ProgressMsg      string                `json:"progress_msg"`
	ErrorMsg         string                `json:"error_msg,omitempty"`
	Logs             []string              `json:"logs"`
	Leads            []WebLead             `json:"leads"`
	mu               sync.Mutex            `json:"-"`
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
	data, err := json.Marshal(job)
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

type TemplateStore struct {
	mu        sync.RWMutex
	filePath  string
	templates map[string]*OutreachTemplate
}

var globalTemplateStore *TemplateStore

func NewTemplateStore(filePath string) *TemplateStore {
	store := &TemplateStore{
		filePath:  filePath,
		templates: make(map[string]*OutreachTemplate),
	}
	store.loadOrSeed()
	return store
}

func (s *TemplateStore) loadOrSeed() {
	_ = os.MkdirAll(filepath.Dir(s.filePath), 0755)
	data, err := os.ReadFile(s.filePath)
	if err == nil && len(data) > 0 {
		var list []*OutreachTemplate
		if err := json.Unmarshal(data, &list); err == nil {
			for _, t := range list {
				s.templates[t.ID] = t
			}
			if len(s.templates) > 0 {
				return
			}
		}
	}

	// Seed with default templates
	now := time.Now()
	defaults := []*OutreachTemplate{
		{
			ID:          "tpl_default",
			Name:        "Conversion Audit (Default)",
			Description: "Proven 2-paragraph conversion friction audit angle",
			Content: `Paragraph 1: {Love/Noticed} {conversational praise of service} - also a fan of {specific detail}. I was wondering if you'd be interested in something.
Paragraph 2: I hope you'll forgive me, but I checked out your site quite a bit. I can see that {priority/value} is important to you guys (given {concrete observation from site}). While I was on your website, I noticed some things that could be stopping it from turning some visitors into customers.`,
			IsDefault: true,
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "tpl_giveaway_prove",
			Name:        "Free Site: Prove Quality Upfront (Trades)",
			Description: "Prove craftsmanship first before ever asking for a single penny",
			Content: `Paragraph 1: {Love/Noticed} {conversational praise of trade service} - also a fan of {specific detail from site}. I was wondering if you'd be interested in something.
Paragraph 2: We're currently giving away 4 completely free custom websites to quality local trade businesses across the Aberdeen area (to prove what we can do upfront before ever asking for a penny). There are no setup fees or catches - if you'd like {company name} to grab one of the 4 spots, you can apply on the quick 60-second form here: https://aberdeenmarketingagency.co.uk/free-website/`,
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "tpl_giveaway_reputation",
			Name:        "Free Site: Word of Mouth & Reputation (Trades)",
			Description: "Build a solid reputation in the trade community through great work",
			Content: `Paragraph 1: {Love/Noticed} {conversational praise of trade service} - also a fan of {specific detail from site}. I was wondering if you'd be interested in something.
Paragraph 2: We're currently giving away 4 completely free custom websites to quality local trade businesses across the Aberdeen area (to build our reputation in the local trade community the right way - by delivering great work first). There are no setup fees or catches - if you'd like {company name} to grab one of the 4 spots, you can apply on the quick 60-second form here: https://aberdeenmarketingagency.co.uk/free-website/`,
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "tpl_giveaway_anti_agency",
			Name:        "Free Site: Anti-Agency Extortion (Trades)",
			Description: "Grow through word of mouth rather than charging crazy agency fees",
			Content: `Paragraph 1: {Love/Noticed} {conversational praise of trade service} - also a fan of {specific detail from site}. I was wondering if you'd be interested in something.
Paragraph 2: We're currently giving away 4 completely free custom websites to quality local trade businesses across the Aberdeen area (we’d rather prove our work upfront and build our reputation than charge extortionate agency fees). There are no setup fees or catches - if you'd like {company name} to grab one of the 4 spots, you can apply on the quick 60-second form here: https://aberdeenmarketingagency.co.uk/free-website/`,
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "tpl_giveaway_portfolio",
			Name:        "Free Site: Agency Showcase Portfolio (Trades)",
			Description: "Build out 2026 local trade showcase portfolio",
			Content: `Paragraph 1: {Love/Noticed} {conversational praise of trade service} - also a fan of {specific detail from site}. I was wondering if you'd be interested in something.
Paragraph 2: We're currently giving away 4 completely free custom websites to quality local trade businesses across the Aberdeen area (to build out our agency showcase portfolio). There are no setup fees or catches - if you'd like {company name} to grab one of the 4 spots, you can apply on the quick 60-second form here: https://aberdeenmarketingagency.co.uk/free-website/`,
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "tpl_redesign",
			Name:        "Modern Web & Mobile Redesign",
			Description: "Highlights dated mobile layouts costing calls and bookings",
			Content: `Paragraph 1: {Love/Noticed} {conversational praise of service} - especially impressed by {specific detail}. I had a quick question for your team.
Paragraph 2: I was checking out your website on my phone and noticed that while your services look fantastic (especially {concrete observation from site}), the mobile experience and layout feel a bit dated, which might be costing you calls and bookings from mobile users.`,
			CreatedAt: now,
			UpdatedAt: now,
		},
		{
			ID:          "tpl_seo",
			Name:        "Local SEO & Google Maps Visibility",
			Description: "Praise local reputation + highlight untapped Google Maps search volume",
			Content: `Paragraph 1: Noticed your stellar reputation and {positive mention about service/reviews} - really great work with {specific detail}. Wanted to reach out with a quick observation.
Paragraph 2: While researching top local services in your area, I noticed that despite having great testimonials (like {concrete observation from site}), your search visibility on Google Maps has plenty of room to overtake competitors and capture more local searchers.`,
			CreatedAt: now,
			UpdatedAt: now,
		},
	}

	for _, t := range defaults {
		s.templates[t.ID] = t
	}
	_ = s.saveLocked()
}

func (s *TemplateStore) saveLocked() error {
	var list []*OutreachTemplate
	for _, t := range s.templates {
		list = append(list, t)
	}
	slices.SortFunc(list, func(a, b *OutreachTemplate) int {
		if a.IsDefault && !b.IsDefault {
			return -1
		}
		if !a.IsDefault && b.IsDefault {
			return 1
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.filePath, data, 0644)
}

func (s *TemplateStore) List() []*OutreachTemplate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var list []*OutreachTemplate
	for _, t := range s.templates {
		list = append(list, t)
	}
	slices.SortFunc(list, func(a, b *OutreachTemplate) int {
		if a.IsDefault && !b.IsDefault {
			return -1
		}
		if !a.IsDefault && b.IsDefault {
			return 1
		}
		return a.CreatedAt.Compare(b.CreatedAt)
	})
	return list
}

func (s *TemplateStore) Get(id string) *OutreachTemplate {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.templates[id]
}

func (s *TemplateStore) Save(t *OutreachTemplate) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	t.UpdatedAt = time.Now()
	s.templates[t.ID] = t
	return s.saveLocked()
}

func (s *TemplateStore) Delete(id string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	t, exists := s.templates[id]
	if !exists {
		return false, nil
	}
	if t.IsDefault {
		return false, fmt.Errorf("cannot delete default template")
	}
	delete(s.templates, id)
	return true, s.saveLocked()
}

// StartWebServer initializes and serves the Lead Automation Pipeline Web UI
func StartWebServer(port int) {
	dataDir := "webdata/jobs"
	globalStore = NewJobStore(dataDir)
	globalTemplateStore = NewTemplateStore("webdata/templates.json")

	mux := http.NewServeMux()

	// API Routes
	mux.HandleFunc("/api/jobs", handleJobs)
	mux.HandleFunc("/api/jobs/", handleJobDetails)
	mux.HandleFunc("/api/jobs/combine", handleCombineJobs)
	mux.HandleFunc("/api/active_job", handleActiveJob)
	mux.HandleFunc("/api/templates/generate-examples", handleGenerateTemplateExamples)
	mux.HandleFunc("/api/templates/test", handleTestTemplatePrompt)
	mux.HandleFunc("/api/templates", handleTemplates)
	mux.HandleFunc("/api/templates/", handleTemplateDetails)
	mux.HandleFunc("/api/system/status", handleSystemStatus)
	mux.HandleFunc("/api/whisper/status", handleWhisperStatus)
	mux.HandleFunc("/api/whisper/start", handleWhisperStart)
	mux.HandleFunc("/api/whisper/stop", handleWhisperStop)
	mux.HandleFunc("/api/whisper/toggle", handleWhisperToggle)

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

func handleGenerateTemplateExamples(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Content string `json:"content"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Content) == "" {
		http.Error(w, "Template content is required", http.StatusBadRequest)
		return
	}

	examples, err := utils.GenerateTemplateExamples(req.Content)
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}

	_ = json.NewEncoder(w).Encode(map[string]string{"examples": examples})
}

type TestTemplateRequest struct {
	Template   string `json:"template"`
	Examples   string `json:"examples"`
	JobID      string `json:"job_id,omitempty"`
	SampleSize int    `json:"sample_size,omitempty"`
	Offset     int    `json:"offset,omitempty"`
}

type TestLeadResult struct {
	CompanyName string `json:"company_name"`
	Website     string `json:"website"`
	Email       string `json:"email"`
	FirstName   string `json:"first_name"`
	Icebreaker  string `json:"icebreaker"`
	DurationMs  int64  `json:"duration_ms"`
}

type TestTemplateResponse struct {
	Success       bool             `json:"success"`
	Results       []TestLeadResult `json:"results"`
	TotalFound    int              `json:"total_found"`
	NextOffset    int              `json:"next_offset"`
	SourceJob     string           `json:"source_job"`
	SourceJobName string           `json:"source_job_name"`
	Error         string           `json:"error,omitempty"`
}

var demoTestLeads = []WebLead{
	{
		CompanyName:    "Grampian Roofing Specialists",
		Query:          "roofing contractors Aberdeen",
		Category:       "Roofing contractor",
		Website:        "https://grampianroofing.co.uk",
		Email:          "callum@grampianroofing.co.uk",
		SecondaryEmail: "office@grampianroofing.co.uk",
		MarkdownPages: []string{
			"# Grampian Roofing Specialists Aberdeen\nHigh-quality slate roofing, chimney repairs, and flat roof rubber membrane installations across Aberdeen and Aberdeenshire.\n- 15-year insurance-backed guarantee on all re-roofs.\n- Free 4K drone roof inspection surveys before every quote.\n- 24/7 emergency storm damage and leak repair response.",
			"# About Us - Grampian Roofing\nFounded by Master Slater Callum Fraser, Grampian Roofing has served North East Scotland for over 18 years. We are an NFRC heritage-approved contractor dedicated to preserving traditional granite properties. We never charge callout fees.",
		},
	},
	{
		CompanyName:    "Aberdeen Premier Driving Academy",
		Query:          "driving schools Aberdeen",
		Category:       "Driving school",
		Website:        "https://aberdeenpremierdriving.co.uk",
		Email:          "stuart@aberdeenpremierdriving.co.uk",
		SecondaryEmail: "admin@aberdeenpremierdriving.co.uk",
		MarkdownPages: []string{
			"# Aberdeen Premier Driving Academy\nPatient and professional driving instruction in Aberdeen City and suburbs.\n- Dual-controlled hybrid training vehicles with built-in telemetry.\n- Calm teaching methods for nervous or first-time pupils.\n- 84% first-time practical test pass rate.",
			"# Meet Your Instructor\nHead instructor Stuart Reid has been DVSA certified for 12 years. We provide free access to Theory Test Pro for all registered students.",
		},
	},
	{
		CompanyName:    "Silver City Chartered Accountants",
		Query:          "accountants Aberdeen",
		Category:       "Chartered accountant",
		Website:        "https://silvercityaccountants.co.uk",
		Email:          "fiona@silvercityaccountants.co.uk",
		SecondaryEmail: "enquiries@silvercityaccountants.co.uk",
		MarkdownPages: []string{
			"# Silver City Accountants Aberdeen\nProactive tax planning, payroll, and cloud bookkeeping for independent Scottish businesses.\n- Fixed monthly transparent fee structure with zero surprise bills.\n- Platinum certified Xero and QuickBooks advisors.\n- Same-day response guarantee for client queries.",
			"# Leadership\nManaging partner Fiona MacLeod leads a dedicated team of 8 CPAs supporting local trade and engineering contractors.",
		},
	},
}

func handleTestTemplatePrompt(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}

	var req TestTemplateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(TestTemplateResponse{Error: "Invalid JSON request body"})
		return
	}

	templateToUse := strings.TrimSpace(req.Template)
	if templateToUse == "" {
		templateToUse = utils.DefaultIcebreakerTemplate
	}
	examplesToUse := strings.TrimSpace(req.Examples)

	sampleSize := req.SampleSize
	if sampleSize <= 0 {
		sampleSize = 2
	}
	if sampleSize > 10 {
		sampleSize = 10
	}

	type candidateLead struct {
		Lead    WebLead
		JobId   string
		JobName string
	}
	var candidates []candidateLead

	// 1. Check if user explicitly asked for built-in demo leads
	if req.JobID == "demo" {
		for _, dl := range demoTestLeads {
			candidates = append(candidates, candidateLead{Lead: dl, JobId: "demo", JobName: "Built-in Demo Leads"})
		}
	}

	// 2. Try requested JobID if provided and not "auto" or "demo"
	if len(candidates) == 0 && req.JobID != "" && req.JobID != "auto" {
		if j := globalStore.Get(req.JobID); j != nil {
			j.mu.Lock()
			for _, l := range j.Leads {
				if len(l.MarkdownPages) > 0 {
					candidates = append(candidates, candidateLead{Lead: l, JobId: j.ID, JobName: j.Name})
				}
			}
			j.mu.Unlock()
		}
	}

	// 3. Try active job if candidates empty
	if len(candidates) == 0 {
		activeData, _ := os.ReadFile("webdata/last_active_job.txt")
		activeId := strings.TrimSpace(string(activeData))
		if activeId != "" {
			if j := globalStore.Get(activeId); j != nil {
				j.mu.Lock()
				for _, l := range j.Leads {
					if len(l.MarkdownPages) > 0 {
						candidates = append(candidates, candidateLead{Lead: l, JobId: j.ID, JobName: j.Name})
					}
				}
				j.mu.Unlock()
			}
		}
	}

	// 4. Try scanning all jobs for any scraped leads
	if len(candidates) == 0 {
		for _, j := range globalStore.List() {
			j.mu.Lock()
			for _, l := range j.Leads {
				if len(l.MarkdownPages) > 0 {
					candidates = append(candidates, candidateLead{Lead: l, JobId: j.ID, JobName: j.Name})
				}
			}
			j.mu.Unlock()
			if len(candidates) >= 30 {
				break
			}
		}
	}

	// 5. Fallback: Use demo leads if no jobs have markdown pages
	if len(candidates) == 0 {
		for _, dl := range demoTestLeads {
			candidates = append(candidates, candidateLead{Lead: dl, JobId: "demo", JobName: "Built-in Demo Leads"})
		}
	}

	totalFound := len(candidates)
	offset := req.Offset
	if offset < 0 || offset >= totalFound {
		offset = 0
	}

	end := offset + sampleSize
	if end > totalFound {
		end = totalFound
	}

	selected := candidates[offset:end]
	nextOffset := end
	if nextOffset >= totalFound {
		nextOffset = 0
	}

	var results []TestLeadResult
	sourceJob := ""
	sourceJobName := ""
	if len(selected) > 0 {
		sourceJob = selected[0].JobId
		sourceJobName = selected[0].JobName
	}

	for _, c := range selected {
		start := time.Now()
		firstName, icebreaker := utils.GenerateIcebreakerCondensedWithTemplateAndExamples(
			c.Lead.MarkdownPages,
			c.Lead.Email,
			c.Lead.CompanyName,
			templateToUse,
			examplesToUse,
		)
		duration := time.Since(start).Milliseconds()

		results = append(results, TestLeadResult{
			CompanyName: c.Lead.CompanyName,
			Website:     c.Lead.Website,
			Email:       c.Lead.Email,
			FirstName:   firstName,
			Icebreaker:  icebreaker,
			DurationMs:  duration,
		})
	}

	resp := TestTemplateResponse{
		Success:       true,
		Results:       results,
		TotalFound:    totalFound,
		NextOffset:    nextOffset,
		SourceJob:     sourceJob,
		SourceJobName: sourceJobName,
	}
	_ = json.NewEncoder(w).Encode(resp)
}

func handleTemplates(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")

	if r.Method == http.MethodGet {
		list := globalTemplateStore.List()
		_ = json.NewEncoder(w).Encode(list)
		return
	}

	if r.Method == http.MethodPost {
		var req struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Content     string `json:"content"`
			Examples    string `json:"examples"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		name := strings.TrimSpace(req.Name)
		content := strings.TrimSpace(req.Content)
		if name == "" || content == "" {
			http.Error(w, "Template name and content are required", http.StatusBadRequest)
			return
		}

		tplID := fmt.Sprintf("tpl_%d", time.Now().UnixNano()/1e6)
		tpl := &OutreachTemplate{
			ID:          tplID,
			Name:        name,
			Description: strings.TrimSpace(req.Description),
			Content:     content,
			Examples:    strings.TrimSpace(req.Examples),
			IsDefault:   false,
			CreatedAt:   time.Now(),
			UpdatedAt:   time.Now(),
		}
		_ = globalTemplateStore.Save(tpl)

		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(tpl)
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
}

func handleTemplateDetails(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	path := strings.TrimPrefix(r.URL.Path, "/api/templates/")
	id := strings.Split(path, "/")[0]

	tpl := globalTemplateStore.Get(id)
	if tpl == nil {
		http.Error(w, "Template not found", http.StatusNotFound)
		return
	}

	if r.Method == http.MethodGet {
		_ = json.NewEncoder(w).Encode(tpl)
		return
	}

	if r.Method == http.MethodPut || r.Method == http.MethodPost {
		var req struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Content     string `json:"content"`
			Examples    string `json:"examples"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil {
			if req.Name != "" {
				tpl.Name = strings.TrimSpace(req.Name)
			}
			tpl.Description = strings.TrimSpace(req.Description)
			if req.Content != "" {
				tpl.Content = strings.TrimSpace(req.Content)
			}
			tpl.Examples = strings.TrimSpace(req.Examples)
			_ = globalTemplateStore.Save(tpl)
		}
		_ = json.NewEncoder(w).Encode(tpl)
		return
	}

	if r.Method == http.MethodDelete {
		deleted, err := globalTemplateStore.Delete(id)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"deleted": deleted})
		return
	}

	http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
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
			Name             string                `json:"name"`
			QueriesRaw       string                `json:"queries_raw"`
			Queries          []string              `json:"queries"`
			TargetStage      string                `json:"target_stage"`
			Offload          string                `json:"offload"`
			CustomTemplate   string                `json:"custom_template"`
			CustomExamples   string                `json:"custom_examples"`
			TemplateVariants []TemplateVariantItem `json:"template_variants"`
			AutoStart        bool                  `json:"auto_start"`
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
			ID:               jobID,
			Name:             name,
			CreatedAt:        time.Now(),
			UpdatedAt:        time.Now(),
			Queries:          queryList,
			TargetStage:      targetStage,
			CurrentStage:     StageCreated,
			Status:           StatusIdle,
			Offload:          offload,
			CustomTemplate:   strings.TrimSpace(req.CustomTemplate),
			CustomExamples:   strings.TrimSpace(req.CustomExamples),
			TemplateVariants: req.TemplateVariants,
			ProgressMsg:      "Created and ready to run",
			Logs:             []string{fmt.Sprintf("[%s] Job created with %d queries", time.Now().Format("15:04:05"), len(queryList))},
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
		_ = writer.Write([]string{"Company Name", "Search Query", "Category", "First Name", "Email", "Secondary Email (CC)", "Website", "Phone Number", "Icebreaker", "Template Variant", "Pages Scraped", "Stage"})
		for _, l := range job.Leads {
			secEmail := l.SecondaryEmail
			if secEmail == "" && len(l.AllEmails) > 1 {
				for _, em := range l.AllEmails {
					if !strings.EqualFold(em, l.Email) {
						secEmail = em
						break
					}
				}
			}
			_ = writer.Write([]string{
				l.CompanyName,
				l.Query,
				l.Category,
				l.FirstName,
				l.Email,
				secEmail,
				l.Website,
				l.Phone,
				l.Icebreaker,
				l.TemplateVariant,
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
			TargetStage      string                 `json:"target_stage"`
			Offload          string                 `json:"offload"`
			CustomTemplate   *string                `json:"custom_template"`
			CustomExamples   *string                `json:"custom_examples"`
			TemplateVariants *[]TemplateVariantItem `json:"template_variants"`
			ResetStage       string                 `json:"reset_stage"` // e.g. "created" to re-scrape from scratch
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
		if req.CustomExamples != nil {
			job.CustomExamples = strings.TrimSpace(*req.CustomExamples)
		}
		if req.TemplateVariants != nil {
			job.TemplateVariants = *req.TemplateVariants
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

	// Action: Update Config (Offload, TargetStage, CustomTemplate, TemplateVariants, Name)
	if r.Method == http.MethodPatch || (r.Method == http.MethodPost && len(parts) >= 2 && parts[1] == "config") {
		var req struct {
			TargetStage      *string                `json:"target_stage"`
			Offload          *string                `json:"offload"`
			CustomTemplate   *string                `json:"custom_template"`
			CustomExamples   *string                `json:"custom_examples"`
			TemplateVariants *[]TemplateVariantItem `json:"template_variants"`
			Name             *string                `json:"name"`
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
			if req.CustomExamples != nil {
				job.CustomExamples = strings.TrimSpace(*req.CustomExamples)
			}
			if req.TemplateVariants != nil {
				job.TemplateVariants = *req.TemplateVariants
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
	job.mu.Lock()
	for idx := range job.Leads {
		if job.Leads[idx].SecondaryEmail == "" && len(job.Leads[idx].AllEmails) > 1 {
			for _, em := range job.Leads[idx].AllEmails {
				if !strings.EqualFold(em, job.Leads[idx].Email) {
					job.Leads[idx].SecondaryEmail = em
					break
				}
			}
		}
	}
	job.mu.Unlock()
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
				if existing.Query == "" && l.Query != "" {
					existing.Query = l.Query
				}
				if existing.Category == "" && l.Category != "" {
					existing.Category = l.Category
				}
				if existing.Email == "" && l.Email != "" {
					existing.Email = l.Email
					existing.AllEmails = l.AllEmails
					existing.SecondaryEmail = l.SecondaryEmail
				}
				if existing.SecondaryEmail == "" && l.SecondaryEmail != "" {
					existing.SecondaryEmail = l.SecondaryEmail
				}
				if existing.FirstName == "" && l.FirstName != "" {
					existing.FirstName = l.FirstName
				}
				if existing.Icebreaker == "" && l.Icebreaker != "" {
					existing.Icebreaker = l.Icebreaker
					existing.TemplateVariant = l.TemplateVariant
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

	// Combine template variants across source jobs
	var combinedVariants []TemplateVariantItem
	variantSet := make(map[string]bool)
	for _, j := range sourceJobs {
		for _, v := range j.TemplateVariants {
			if !variantSet[v.Name] {
				variantSet[v.Name] = true
				combinedVariants = append(combinedVariants, v)
			}
		}
	}

	newJobID := fmt.Sprintf("%d", time.Now().UnixNano()/1e6)
	combinedJob := &Job{
		ID:               newJobID,
		Name:             name,
		CreatedAt:        time.Now(),
		UpdatedAt:        time.Now(),
		Queries:          allQueries,
		TargetStage:      overallStage,
		CurrentStage:     overallStage,
		Status:           StatusCompleted,
		Offload:          "none",
		TemplateVariants: combinedVariants,
		ProgressMsg:      fmt.Sprintf("Combined %d leads from %d jobs with deduplication", len(mergedLeads), len(sourceJobs)),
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

func handleActiveJob(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	filePath := filepath.Join("webdata", "last_active_job.txt")

	if r.Method == http.MethodPost {
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err == nil && req.ID != "" {
			_ = os.WriteFile(filePath, []byte(strings.TrimSpace(req.ID)), 0644)
		}
		_ = json.NewEncoder(w).Encode(map[string]bool{"ok": true})
		return
	}

	data, _ := os.ReadFile(filePath)
	_ = json.NewEncoder(w).Encode(map[string]string{"id": strings.TrimSpace(string(data))})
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

	whisperInfo := DetectWhisperProcess()

	status := map[string]interface{}{
		"homeserver_host":    DefaultHomeserverHost,
		"homeserver_user":    DefaultHomeserverUser,
		"homeserver_status":  serverHealth,
		"local_model":        "qwen2.5:7b (GTX 1660 SUPER 6GB)",
		"whisper":            whisperInfo,
		"active_jobs":        activeCount,
		"total_jobs":         len(jobs),
		"total_unique_leads": totalLeads,
		"total_emails_found": totalEmails,
		"total_icebreakers":  totalIcebreakers,
	}

	_ = json.NewEncoder(w).Encode(status)
}

func queryNvidiaSMI(status *WhisperStatus) {
	cmd := exec.Command("nvidia-smi", "--query-gpu=memory.total,memory.used,memory.free", "--format=csv,noheader,nounits")
	out, err := cmd.Output()
	if err != nil {
		return
	}
	parts := strings.Split(strings.TrimSpace(string(out)), ",")
	if len(parts) >= 3 {
		status.VRAMTotalMB, _ = strconv.Atoi(strings.TrimSpace(parts[0]))
		status.VRAMUsedMB, _ = strconv.Atoi(strings.TrimSpace(parts[1]))
		status.VRAMFreeMB, _ = strconv.Atoi(strings.TrimSpace(parts[2]))
	}
}

func DetectWhisperProcess() *WhisperStatus {
	status := &WhisperStatus{
		LastCheckedAt: time.Now().Format("15:04:05"),
	}

	queryNvidiaSMI(status)

	entries, err := os.ReadDir("/proc")
	if err != nil {
		return status
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}

		cmdlineBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
		if err != nil {
			continue
		}
		cmdline := string(cmdlineBytes)
		if strings.Contains(cmdline, "Speech-To-Text") && strings.Contains(cmdline, "main.py") {
			status.Running = true
			status.PID = pid
			cleanCmd := strings.ReplaceAll(cmdline, "\x00", " ")
			status.Command = strings.TrimSpace(cleanCmd)

			statusData, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", pid))
			if err == nil {
				for _, line := range strings.Split(string(statusData), "\n") {
					if strings.HasPrefix(line, "VmRSS:") {
						fields := strings.Fields(line)
						if len(fields) >= 2 {
							if kb, err := strconv.Atoi(fields[1]); err == nil {
								status.MemoryMB = kb / 1024
							}
						}
						break
					}
				}
			}
			break
		}
	}

	if status.Running && status.VRAMTotalMB > 0 {
		status.GPUActive = true
		if status.VRAMFreeMB < 4500 {
			status.VRAMWarning = true
		}
	}

	return status
}

func StopWhisperProcess() (bool, error) {
	wStatus := DetectWhisperProcess()
	if !wStatus.Running || wStatus.PID <= 0 {
		return true, nil
	}

	// Try systemctl user service stop first
	_ = exec.Command("systemctl", "--user", "stop", "speech-to-text.service").Run()
	time.Sleep(200 * time.Millisecond)
	check := DetectWhisperProcess()
	if !check.Running {
		return true, nil
	}

	proc, err := os.FindProcess(wStatus.PID)
	if err != nil {
		return false, err
	}

	_ = proc.Signal(syscall.SIGTERM)

	for i := 0; i < 15; i++ {
		time.Sleep(100 * time.Millisecond)
		check = DetectWhisperProcess()
		if !check.Running {
			return true, nil
		}
	}

	_ = proc.Signal(syscall.SIGKILL)
	time.Sleep(200 * time.Millisecond)
	check = DetectWhisperProcess()
	return !check.Running, nil
}

func StartWhisperProcess() (*WhisperStatus, error) {
	wStatus := DetectWhisperProcess()
	if wStatus.Running {
		return wStatus, nil
	}

	// Try starting via systemctl user service first
	_ = exec.Command("systemctl", "--user", "start", "speech-to-text.service").Run()
	for i := 0; i < 10; i++ {
		time.Sleep(300 * time.Millisecond)
		check := DetectWhisperProcess()
		if check.Running {
			return check, nil
		}
	}

	// Fallback to direct process execution
	if _, err := os.Stat(SpeechToTextPython); err != nil {
		return nil, fmt.Errorf("python interpreter not found at %s", SpeechToTextPython)
	}

	cmd := exec.Command(SpeechToTextPython, "-u", SpeechToTextScript)
	cmd.Dir = SpeechToTextDir

	display := os.Getenv("DISPLAY")
	if display == "" {
		display = ":0"
	}
	xauth := os.Getenv("XAUTHORITY")
	if xauth == "" {
		home, _ := os.UserHomeDir()
		xauth = filepath.Join(home, ".Xauthority")
	}

	cmd.Env = append(os.Environ(),
		"PYTHONUNBUFFERED=1",
		"DISPLAY="+display,
		"XAUTHORITY="+xauth,
	)

	logFile, err := os.OpenFile(filepath.Join(SpeechToTextDir, "whisper.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
	if err == nil {
		cmd.Stdout = logFile
		cmd.Stderr = logFile
	}

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("failed to start whisper process: %w", err)
	}

	_ = cmd.Process.Release()
	time.Sleep(400 * time.Millisecond)

	return DetectWhisperProcess(), nil
}

func handleWhisperStatus(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	status := DetectWhisperProcess()
	_ = json.NewEncoder(w).Encode(status)
}

func handleWhisperStart(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	status, err := StartWhisperProcess()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error(), "running": false})
		return
	}
	_ = json.NewEncoder(w).Encode(status)
}

func handleWhisperStop(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	stopped, err := StopWhisperProcess()
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"error": err.Error(), "running": !stopped})
		return
	}
	status := DetectWhisperProcess()
	_ = json.NewEncoder(w).Encode(status)
}

func handleWhisperToggle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	if r.Method != http.MethodPost {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	current := DetectWhisperProcess()
	if current.Running {
		_, err := StopWhisperProcess()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	} else {
		_, err := StartWhisperProcess()
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	updated := DetectWhisperProcess()
	_ = json.NewEncoder(w).Encode(updated)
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
		var formattedQueries []string
		for _, q := range job.Queries {
			q = strings.TrimSpace(q)
			if q == "" {
				continue
			}
			if strings.Contains(q, "#!#") {
				formattedQueries = append(formattedQueries, q)
			} else {
				formattedQueries = append(formattedQueries, fmt.Sprintf("%s #!# %s", q, q))
			}
		}
		_ = os.WriteFile(tempQueriesFile, []byte(strings.Join(formattedQueries, "\n")+"\n"), 0644)

		var scraperErr error
		if fi, err := os.Stat(tempOutputFile); err == nil && fi.Size() > 1000 {
			job.AppendLog(fmt.Sprintf("Found existing scraped places from %s (%.1f KB). Proceeding directly to lead parsing...", tempOutputFile, float64(fi.Size())/1024))
		} else if strings.EqualFold(job.Offload, "maps") {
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
				Query:       cl.Query,
				Category:    cl.Category,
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
		job.AppendLog(fmt.Sprintf("▶ Starting Stage 2: Web Pre-Scraping for %d leads (25 concurrent workers)...", len(job.Leads)))

		httpClient := &http.Client{Timeout: 10 * time.Second}
		sem := make(chan struct{}, 25)
		var wg sync.WaitGroup

		leadsToScrape := job.Leads
		for i := range leadsToScrape {
			if len(leadsToScrape[i].MarkdownPages) > 0 && leadsToScrape[i].Email != "" {
				continue // already scraped
			}
			if utils.IsBlockedDomain(leadsToScrape[i].Website) || utils.IsBlockedDomain(leadsToScrape[i].Domain) {
				continue // skip blocked client domains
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
					for _, em := range emails {
						if !strings.EqualFold(em, l.Email) {
							l.SecondaryEmail = em
							break
						}
					}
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
		wStatus := DetectWhisperProcess()
		if wStatus.Running {
			job.AppendLog(fmt.Sprintf("⚠️ Notice: Whisper Dictation is running on GPU (PID %d, %dMB RAM). If GPU memory runs low, turn it off via the website header.", wStatus.PID, wStatus.MemoryMB))
		}

		splitCount := len(job.TemplateVariants)
		if splitCount > 1 {
			job.AppendLog(fmt.Sprintf("▶ Starting Stage 3: Multivariate Split Testing across %d templates on local GPU...", splitCount))
		} else {
			job.AppendLog(fmt.Sprintf("▶ Starting Stage 3: AI Cold Outreach Generation on local GPU (Qwen 2.5 7B)..."))
		}

		aiIndex := 0
		for idx := range job.Leads {
			l := &job.Leads[idx]
			if l.Icebreaker != "" {
				continue // already generated
			}
			if len(l.MarkdownPages) == 0 {
				continue
			}
			if strings.TrimSpace(l.Email) == "" {
				continue // Skip leads without an email address for outreach generation
			}
			if utils.IsBlockedDomain(l.Website) || utils.IsBlockedDomain(l.Domain) {
				job.AppendLog(fmt.Sprintf("⏩ Skipping blocked client domain: %s (%s)", l.CompanyName, l.Website))
				continue
			}

			// Template selection: Single vs Multivariate Split Test
			var templateToUse string
			var variantTag string
			var examplesToUse string
			if splitCount > 1 {
				v := job.TemplateVariants[aiIndex%splitCount]
				templateToUse = v.Content
				variantTag = v.Name
				examplesToUse = v.Examples
				aiIndex++
			} else if splitCount == 1 {
				templateToUse = job.TemplateVariants[0].Content
				variantTag = job.TemplateVariants[0].Name
				examplesToUse = job.TemplateVariants[0].Examples
			} else {
				templateToUse = job.CustomTemplate
				variantTag = "Default"
				examplesToUse = job.CustomExamples
			}

			job.AppendLog(fmt.Sprintf("Generating outreach [%s] for [%d/%d] %s...", variantTag, idx+1, len(job.Leads), l.CompanyName))
			firstName, icebreaker := utils.GenerateIcebreakerCondensedWithTemplateAndExamples(l.MarkdownPages, l.Email, l.CompanyName, templateToUse, examplesToUse)
			l.FirstName = firstName
			l.Icebreaker = icebreaker
			l.TemplateVariant = variantTag
			l.Stage = StageAI

			if (idx+1)%10 == 0 || idx == len(job.Leads)-1 {
				_ = globalStore.Save(job)
			}
		}

		job.CurrentStage = StageAI
		job.Status = StatusCompleted
		job.AppendLog("🏆 Stage 3 complete! Entire pipeline finished successfully.")
		_ = globalStore.Save(job)
	}
}
