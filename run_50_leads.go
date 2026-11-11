package main

import (
	"Lead-Automation-Pipeline/cmd/utils"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type LeadData struct {
	ID            string   `json:"id"`
	CompanyName   string   `json:"company_name"`
	Website       string   `json:"website"`
	Email         string   `json:"email"`
	MarkdownPages []string `json:"markdown_pages"`
}

type JobData struct {
	Name  string     `json:"name"`
	Leads []LeadData `json:"leads"`
}

type TestResult struct {
	Index       int     `json:"index"`
	CompanyName string  `json:"company_name"`
	Website     string  `json:"website"`
	Email       string  `json:"email"`
	FirstName   string  `json:"first_name"`
	Icebreaker  string  `json:"icebreaker"`
	FullEmail   string  `json:"full_email"`
	DurationSec float64 `json:"duration_sec"`
}

const GrittingContinuation = `With freezing weather expected over the coming weeks, we're currently setting up seasonal commercial winter gritting contracts across the local area.

We automatically track Met Office Road Surface Temperature (RST) alerts overnight and grit your car park, loading bays, and pedestrian paths before 6:30 AM whenever sub-zero ice is forecast. You get complete duty of care compliance and a digital visit log for your insurance, with zero panic or having to remember to call on freezing mornings.

Would it be worth sending over a quick 1-page breakdown of how our local gritting packages work for your site?`

func main() {
	jobFiles, err := filepath.Glob("webdata/jobs/*.json")
	if err != nil || len(jobFiles) == 0 {
		fmt.Printf("No job files found in webdata/jobs\n")
		return
	}

	seenWebsites := make(map[string]bool)
	var allValidLeads []LeadData

	for _, file := range jobFiles {
		data, err := os.ReadFile(file)
		if err != nil {
			continue
		}
		var job JobData
		if err := json.Unmarshal(data, &job); err != nil {
			continue
		}
		for _, l := range job.Leads {
			normSite := strings.ToLower(strings.TrimSpace(l.Website))
			if normSite == "" || seenWebsites[normSite] {
				continue
			}
			emailLower := strings.ToLower(l.Email)
			if strings.Contains(normSite, "webd.pl") || strings.Contains(normSite, "sedo") || strings.Contains(emailLower, "diversity@") {
				continue
			}
			if strings.TrimSpace(l.Email) != "" && len(l.MarkdownPages) > 0 {
				seenWebsites[normSite] = true
				allValidLeads = append(allValidLeads, l)
			}
		}
	}

	targetCount := 50
	if len(allValidLeads) < targetCount {
		targetCount = len(allValidLeads)
	}
	leadsToRun := allValidLeads[:targetCount]

	fmt.Printf("========================================================================\n")
	fmt.Printf("Running Test on %d Unique Leads with Paragraph 1 Icebreaker + Gritting Offer\n", len(leadsToRun))
	fmt.Printf("Local Model: qwen2.5:7b on GPU via Ollama\n")
	fmt.Printf("========================================================================\n\n")

	var results []TestResult
	totalStart := time.Now()

	for idx, lead := range leadsToRun {
		start := time.Now()
		fmt.Printf(">>> [%d/%d] Generating icebreaker for: %s (%s)...\n", idx+1, len(leadsToRun), lead.CompanyName, lead.Email)

		firstName, icebreaker := utils.GenerateIcebreakerCondensed(lead.MarkdownPages, lead.Email, lead.CompanyName)
		dur := time.Since(start).Seconds()

		fullEmail := icebreaker + "\n\n" + GrittingContinuation

		res := TestResult{
			Index:       idx + 1,
			CompanyName: lead.CompanyName,
			Website:     lead.Website,
			Email:       lead.Email,
			FirstName:   firstName,
			Icebreaker:  icebreaker,
			FullEmail:   fullEmail,
			DurationSec: dur,
		}
		results = append(results, res)

		cleanSummary := strings.ReplaceAll(strings.Split(icebreaker, "\n\n")[len(strings.Split(icebreaker, "\n\n"))-1], "\n", " ")
		fmt.Printf("    Extracted Name: '%s' | Time: %.2fs\n", firstName, dur)
		fmt.Printf("    Generated Line: %s\n\n", cleanSummary)
	}

	totalDur := time.Since(totalStart).Seconds()
	fmt.Printf("========================================================================\n")
	fmt.Printf("Finished %d leads in %.2fs (Avg: %.2fs/lead)\n", len(leadsToRun), totalDur, totalDur/float64(len(leadsToRun)))
	fmt.Printf("========================================================================\n")

	// Save JSON
	outJSON, _ := json.MarshalIndent(results, "", "  ")
	_ = os.WriteFile("test_results_50_leads.json", outJSON, 0644)

	// Save Markdown
	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("# %d Lead Test Results: Single Paragraph Icebreaker + Winter Gritting Offer\n\n", len(results)))
	sb.WriteString(fmt.Sprintf("**Total Leads**: %d  \n", len(results)))
	sb.WriteString(fmt.Sprintf("**Model**: `qwen2.5:7b` (Local GPU via Ollama)  \n"))
	sb.WriteString(fmt.Sprintf("**Total Runtime**: %.2f seconds (Avg %.2fs / lead)  \n\n", totalDur, totalDur/float64(len(results))))
	sb.WriteString("## Universal Continuation / Offer Body\n")
	sb.WriteString("```text\n" + GrittingContinuation + "\n```\n\n---\n\n")

	for _, r := range results {
		sb.WriteString(fmt.Sprintf("### Lead %d: %s\n", r.Index, r.CompanyName))
		sb.WriteString(fmt.Sprintf("- **Website**: [%s](%s)\n", r.Website, r.Website))
		sb.WriteString(fmt.Sprintf("- **Contact Email**: `%s`\n", r.Email))
		sb.WriteString(fmt.Sprintf("- **Extracted First Name**: `%s`\n", r.FirstName))
		sb.WriteString(fmt.Sprintf("- **Inference Duration**: `%.2fs`\n\n", r.DurationSec))
		sb.WriteString("#### Generated Full Email Preview:\n")
		sb.WriteString("```text\n")
		sb.WriteString(r.FullEmail)
		sb.WriteString("\n```\n\n---\n\n")
	}

	_ = os.WriteFile("test_results_50_leads.md", []byte(sb.String()), 0644)
	fmt.Println("Saved results to test_results_50_leads.json and test_results_50_leads.md")
}
