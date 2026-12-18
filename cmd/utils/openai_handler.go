package utils

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
)

var blockedNames = map[string]bool{
	"aberdeen": true, "ayr": true, "dundee": true, "glasgow": true, "edinburgh": true,
	"info": true, "sales": true, "admin": true, "office": true, "contact": true,
	"support": true, "enquiries": true, "mail": true, "team": true, "help": true,
	"gold": true, "rand": true, "win": true, "mk": true, "m&k": true,
}

// Global semaphore ensuring only 1 LLM inference runs on GPU at a time
var llmSemaphore = make(chan struct{}, 1)

const (
	defaultOllamaURL   = "http://localhost:11434/v1/"
	defaultOllamaModel = "qwen2.5:7b"
	ollamaNumCtx       = 3072
	ollamaNumGPU       = 99
)

var ollamaHTTPClient = &http.Client{
	Timeout: 180 * time.Second,
}

type ollamaChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ollamaChatOptions struct {
	Temperature float64 `json:"temperature"`
	NumCtx      int     `json:"num_ctx"`
	NumGPU      *int    `json:"num_gpu,omitempty"`
	NumPredict  int     `json:"num_predict,omitempty"`
}

type ollamaChatRequest struct {
	Model    string              `json:"model"`
	Messages []ollamaChatMessage `json:"messages"`
	Stream   bool                `json:"stream"`
	Format   string              `json:"format,omitempty"`
	Options  ollamaChatOptions   `json:"options"`
}

type ollamaChatResponse struct {
	Message ollamaChatMessage `json:"message"`
	Error   string            `json:"error,omitempty"`
}

func resolveOllamaConfig() (string, string) {
	baseURL := strings.TrimSpace(os.Getenv("OLLAMA_BASE_URL"))
	if baseURL == "" {
		baseURL = defaultOllamaURL
	}
	model := strings.TrimSpace(os.Getenv("OLLAMA_MODEL"))
	if model == "" {
		model = defaultOllamaModel
	}
	return baseURL, model
}

func ollamaBaseRoot(baseURL string) string {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	trimmed = strings.TrimSuffix(trimmed, "/v1")
	return strings.TrimRight(trimmed, "/")
}

// GetLLMClient returns an OpenAI-compatible client and model name.
// Defaults to local Ollama (http://localhost:11434/v1/, qwen2.5:7b).
// Set USE_OPENAI=true in environment or .env to route to OpenAI Cloud.
func GetLLMClient() (openai.Client, string) {
	if strings.EqualFold(os.Getenv("USE_OPENAI"), "true") {
		client := openai.NewClient(
			option.WithAPIKey(os.Getenv("OPENAI_API_KEY")),
		)
		return client, string(openai.ChatModelGPT4_1Nano)
	}

	baseURL, model := resolveOllamaConfig()
	client := openai.NewClient(
		option.WithBaseURL(baseURL),
		option.WithAPIKey("ollama"),
	)
	return client, model
}

// callChatCompletion executes a chat completion against OpenAI or Ollama's native /api/chat.
// Using /api/chat ensures Ollama respects num_ctx and num_gpu (100% VRAM offload without CPU spill).
func callChatCompletion(systemPrompt string, userPrompt string, temperature float64, maxTokens int, jsonMode bool) (string, error) {
	if strings.EqualFold(os.Getenv("USE_OPENAI"), "true") {
		client, model := GetLLMClient()
		var messages []openai.ChatCompletionMessageParamUnion
		if strings.TrimSpace(systemPrompt) != "" {
			messages = append(messages, openai.SystemMessage(systemPrompt))
		}
		messages = append(messages, openai.UserMessage(userPrompt))
		params := openai.ChatCompletionNewParams{
			Messages:    messages,
			Model:       openai.ChatModel(model),
			Temperature: openai.Float(temperature),
		}
		if maxTokens > 0 {
			params.MaxTokens = openai.Int(int64(maxTokens))
		}
		chatCompletion, err := client.Chat.Completions.New(context.Background(), params)
		if err != nil {
			return "", err
		}
		if len(chatCompletion.Choices) == 0 {
			return "", fmt.Errorf("empty completion choices from OpenAI")
		}
		return chatCompletion.Choices[0].Message.Content, nil
	}

	baseURL, model := resolveOllamaConfig()
	var messages []ollamaChatMessage
	if strings.TrimSpace(systemPrompt) != "" {
		messages = append(messages, ollamaChatMessage{Role: "system", Content: systemPrompt})
	}
	messages = append(messages, ollamaChatMessage{Role: "user", Content: userPrompt})

	endpoint := ollamaBaseRoot(baseURL) + "/api/chat"
	postOnce := func(numGPU *int) (string, error) {
		reqBody := ollamaChatRequest{
			Model:    model,
			Messages: messages,
			Stream:   false,
			Options: ollamaChatOptions{
				Temperature: temperature,
				NumCtx:      ollamaNumCtx,
				NumGPU:      numGPU,
				NumPredict:  maxTokens,
			},
		}
		if jsonMode {
			reqBody.Format = "json"
		}

		payload, err := json.Marshal(reqBody)
		if err != nil {
			return "", err
		}

		resp, err := ollamaHTTPClient.Post(endpoint, "application/json", bytes.NewReader(payload))
		if err != nil {
			return "", err
		}
		defer resp.Body.Close()

		body, err := io.ReadAll(resp.Body)
		if err != nil {
			return "", err
		}
		if resp.StatusCode >= http.StatusBadRequest {
			return "", fmt.Errorf("ollama /api/chat returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
		}

		var parsed ollamaChatResponse
		if err := json.Unmarshal(body, &parsed); err != nil {
			return "", fmt.Errorf("failed to parse ollama /api/chat response: %w", err)
		}
		if parsed.Error != "" {
			return "", fmt.Errorf("ollama error: %s", parsed.Error)
		}
		return parsed.Message.Content, nil
	}

	numGPU := ollamaNumGPU
	content, err := postOnce(&numGPU)
	if err != nil && (strings.Contains(err.Error(), "cudaMalloc failed") || strings.Contains(err.Error(), "out of memory")) {
		fmt.Println("        [!] Full GPU allocation failed; falling back to Ollama auto GPU layer fit...")
		return postOnce(nil)
	}
	return content, err
}

// ResetOllamaCache unloads the active Ollama model (keep_alive: 0) so llama-server drops its
// host-RAM prompt cache before accumulating gigabytes across large lead batches.
func ResetOllamaCache() error {
	if strings.EqualFold(os.Getenv("USE_OPENAI"), "true") {
		return nil
	}

	baseURL, model := resolveOllamaConfig()
	payload, err := json.Marshal(struct {
		Model     string `json:"model"`
		KeepAlive int    `json:"keep_alive"`
	}{
		Model:     model,
		KeepAlive: 0,
	})
	if err != nil {
		return err
	}

	endpoint := ollamaBaseRoot(baseURL) + "/api/generate"
	resp, err := ollamaHTTPClient.Post(endpoint, "application/json", bytes.NewReader(payload))
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode >= http.StatusBadRequest {
		body, _ := io.ReadAll(resp.Body)
		return fmt.Errorf("ollama /api/generate keep_alive=0 returned %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

// BACKUP: Original 2-paragraph template (Website Conversion Audit):
// const DefaultIcebreakerTemplate = `Paragraph 1: {Love/Noticed} {conversational praise of service}—also a fan of {specific detail}. I was wondering if you'd be interested in something.
// Paragraph 2: I hope you'll forgive me, but I checked out your site quite a bit. I can see that {priority/value} is important to you guys (given {concrete observation from site}). While I was on your website, I noticed some things that could be stopping it from turning some visitors into customers.`

// Paragraph 1 ONLY: Focuses purely on personalized praise / operational hook.
// Pitch and call-to-action continuation are handled consistently in Instantly campaigns.
const DefaultIcebreakerTemplate = `Paragraph 1: {Love/Noticed} {conversational praise of service} - also a fan of {specific detail}. Wanted to reach out with a quick question.`

const DefaultIcebreakerExamples = `Example 1 (Local Service / Trade):
- BAD (Stiff / Corporate): "Love Aberdeen's best rated service - also a fan of award-winning solutions."
- GOOD (Natural / Human): "Love that you guys do free drone roof inspections before quoting - also a fan of your 15-year guarantee on slate repairs. Wanted to reach out with a quick question."

Example 2 (Commercial Business):
- BAD (Stiff / Corporate): "Love top-rated facilities and customer satisfaction."
- GOOD (Natural / Human): "Love how straightforward your online booking and live tracking is - also a fan of your transparent fixed-fee structure. Wanted to reach out with a quick question."`

// GenerateIcebreakerCondensed performs single-call condensed inference with Qwen 2.5 7B using the default template and default examples.
func GenerateIcebreakerCondensed(markdownPages []string, email string, companyName string) (string, string) {
	return GenerateIcebreakerCondensedWithTemplateAndExamples(markdownPages, email, companyName, "", "")
}

// GenerateIcebreakerCondensedChecked runs default condensed inference and surfaces transport/LLM errors to callers.
func GenerateIcebreakerCondensedChecked(markdownPages []string, email string, companyName string) (string, string, error) {
	return GenerateIcebreakerCondensedWithTemplateAndExamplesChecked(markdownPages, email, companyName, "", "")
}

// GenerateIcebreakerCondensedWithTemplate allows specifying a custom icebreaker template while defaulting to standard examples.
func GenerateIcebreakerCondensedWithTemplate(markdownPages []string, email string, companyName string, customTemplate string) (string, string) {
	return GenerateIcebreakerCondensedWithTemplateAndExamples(markdownPages, email, companyName, customTemplate, "")
}

// buildIcebreakerPrompts constructs a static, KV-cacheable system prompt and a per-lead user message.
func buildIcebreakerPrompts(markdownPages []string, email string, companyName string, customTemplate string, customExamples string) (string, string, bool) {
	templateToUse := DefaultIcebreakerTemplate
	isCustom := false
	if strings.TrimSpace(customTemplate) != "" {
		templateToUse = strings.TrimSpace(customTemplate)
		isCustom = true
	}

	examplesToUse := DefaultIcebreakerExamples
	if strings.TrimSpace(customExamples) != "" {
		examplesToUse = strings.TrimSpace(customExamples)
	}

	// Keep SystemMessage 100% constant across leads so Ollama reuses the prompt KV cache.
	systemPrompt := fmt.Sprintf(`We scraped the website for a business. Your task is two-fold:
1. Identify the First Name of the owner/contact using the Email and Company Name provided in the user message, cross-referenced with the website content.
2. Complete the outreach icebreaker following the template format below.

Template format:
%s

CRITICAL TONE & HUMAN FLOW RULES:
- Write like a down-to-earth human having a casual 1-on-1 chat, NOT a corporate marketer.
- NEVER copy SEO taglines, awards, or marketing slogans verbatim (e.g. NEVER write "Love Aberdeen's best rated cleaning service" or "Love award-winning solutions").
- Frame praise naturally: Use "Love how you focus on...", "Love that you guys offer...", "Love how you handle...", or "Noticed your focus on...".
- Praise an actual operational practice or standout feature from the business's website.
- NEVER praise legal terms of service, disclaimers, cancellation policies, or refund criteria.
- NEVER use markdown formatting like bold asterisks (**) in your output.
- ALWAYS end Paragraph 1 cleanly with: "Wanted to reach out with a quick question."
- NEVER guess, invent, or mention what we are selling, offering, or partnering on. Do NOT mention special packages, products, joint ventures, or pretend to be a customer/student/pupil.
- The examples below are ONLY illustrative patterns. Do NOT copy their specific subjects unless this specific business actually provides them. Ground your praise strictly in this business's real services.

EXAMPLES OF WHAT WE ARE AFTER:
%s

Name Extraction Rules:
- First, cross-reference email prefix with website bio/owner names.
- If email is generic but company contains a human name (e.g. "Stuart's Plumbing", "David Wood Heating"), use that name.
- If email prefix itself is a human name (e.g. 'sara@'), use 'Sara'.
- Never return system words (Info, Sales, Admin) or town names (Aberdeen, Ayr). If unknown, return "Unknown".

Return your response strictly in JSON format:
{
  "firstName": "Name or Unknown",
  "paragraph1": "First paragraph of the outreach following the template..."
}`, templateToUse, examplesToUse)

	var sb strings.Builder
	sb.WriteString(fmt.Sprintf("Email: %s\nCompany Name: %s\n\nWebsite Content:", email, companyName))
	for idx, page := range markdownPages {
		if idx >= 3 {
			break
		}
		sb.WriteString(fmt.Sprintf("\n--- Page %d ---\n", idx+1))
		sb.WriteString(CleanMarkdown(page, 1500))
	}

	return systemPrompt, sb.String(), isCustom
}

// GenerateIcebreakerCondensedWithTemplateAndExamplesChecked runs inference with custom template/examples and returns any LLM error.
func GenerateIcebreakerCondensedWithTemplateAndExamplesChecked(markdownPages []string, email string, companyName string, customTemplate string, customExamples string) (string, string, error) {
	llmSemaphore <- struct{}{}
	defer func() { <-llmSemaphore }()

	systemPrompt, userPrompt, isCustom := buildIcebreakerPrompts(markdownPages, email, companyName, customTemplate, customExamples)
	content, err := callChatCompletion(systemPrompt, userPrompt, 0.3, 220, true)
	if err != nil {
		fmt.Printf("        [!] Error generating icebreaker: %v\n", err)
		return "", "", err
	}

	data := parseJSON(content)
	firstName, icebreaker := AssembleIcebreakerWithTemplate(data["firstName"], data["paragraph1"], data["paragraph2"], data["icebreaker"], isCustom)
	return firstName, icebreaker, nil
}

// GenerateIcebreakerCondensedWithTemplateAndExamples allows specifying both a custom template and custom few-shot examples.
func GenerateIcebreakerCondensedWithTemplateAndExamples(markdownPages []string, email string, companyName string, customTemplate string, customExamples string) (string, string) {
	firstName, icebreaker, _ := GenerateIcebreakerCondensedWithTemplateAndExamplesChecked(markdownPages, email, companyName, customTemplate, customExamples)
	return firstName, icebreaker
}

// GenerateTemplateExamples generates 2 realistic few-shot examples for a cold outreach template using the local LLM.
// This is an isolated utility function that does not touch the core outreach pipeline or name extraction.
func GenerateTemplateExamples(templateContent string) (string, error) {
	if strings.TrimSpace(templateContent) == "" {
		return "", fmt.Errorf("template content cannot be empty")
	}

	llmSemaphore <- struct{}{}
	defer func() { <-llmSemaphore }()

	prompt := fmt.Sprintf(`You are an expert cold email copywriter.
Given the following cold outreach template with variables/placeholders in curly braces:
---
%s
---
Your task is to write 2 realistic few-shot completed examples showing how this template should be filled out for two different UK local businesses:
- Example 1: A trade service (such as a roofing, plumbing, or electrical business)
- Example 2: A commercial or local service (such as a driving school, accountant, or fitness studio)

RULES:
1. Show how the placeholders are naturally filled with conversational, human praise and specific realistic details.
2. Maintain the exact paragraph structure and tone of the template.
3. Write casually and down-to-earth, NOT like a stiff corporate marketer.
4. Output ONLY the two examples in the format below:

Example 1 (Trade - e.g. Roofing):
Paragraph 1: ...
Paragraph 2: ...

Example 2 (Service - e.g. Driving School):
Paragraph 1: ...
Paragraph 2: ...`, strings.TrimSpace(templateContent))

	content, err := callChatCompletion("", prompt, 0.5, 512, false)
	if err != nil {
		return "", err
	}

	return strings.TrimSpace(content), nil
}

// AssembleIcebreaker stitches salutation and paragraphs deterministically with safety nets
func AssembleIcebreaker(name string, p1 string, p2 string, legacy string) (string, string) {
	return AssembleIcebreakerWithTemplate(name, p1, p2, legacy, false)
}

// AssembleIcebreakerWithTemplate handles assembling with or without custom template constraints
func AssembleIcebreakerWithTemplate(name string, p1 string, p2 string, legacy string, isCustom bool) (string, string) {
	cleanName := strings.TrimSpace(name)
	if strings.EqualFold(cleanName, "Unknown") || strings.EqualFold(cleanName, "Name or Unknown") || blockedNames[strings.ToLower(cleanName)] {
		cleanName = ""
	}

	p1Clean := SanitizeIcebreaker(p1)
	p2Clean := SanitizeIcebreaker(p2)

	// Normalize curly apostrophes for robust pattern matching
	p1Clean = strings.ReplaceAll(p1Clean, "’", "'")
	p1Clean = strings.ReplaceAll(p1Clean, "‘", "'")
	p2Clean = strings.ReplaceAll(p2Clean, "’", "'")
	p2Clean = strings.ReplaceAll(p2Clean, "‘", "'")

	// Clean out any accidental greeting line from paragraph1 if the model included it
	lines1 := strings.Split(p1Clean, "\n")
	var keptLines []string
	for _, l := range lines1 {
		tl := strings.ToLower(strings.TrimSpace(l))
		if strings.HasPrefix(tl, "hey") || strings.HasPrefix(tl, "hi") || strings.HasPrefix(tl, "hello") {
			continue
		}
		keptLines = append(keptLines, l)
	}
	p1Clean = strings.TrimSpace(strings.Join(keptLines, "\n"))

	// Safeguard against prompt example hallucination leaks
	lowerP1 := strings.ToLower(p1Clean)
	if strings.Contains(lowerP1, "single-origin farms") || strings.Contains(lowerP1, "heritage grains") ||
		strings.Contains(lowerP1, "grooming van") || strings.Contains(lowerP1, "precision bike fitting") ||
		strings.Contains(lowerP1, "to the client's doorstep") || strings.Contains(lowerP1, "to the client doorstep") {
		p1Clean = "Love how dedicated you are to delivering quality service - also a fan of your straightforward customer experience. I was wondering if you'd be interested in something."
	}

	// Normalize any product-guessing variations back to canonical "interested in something."
	lowerP1 = strings.ToLower(p1Clean)
	if idx := strings.Index(lowerP1, "wondering if you'd be interested in "); idx != -1 {
		p1Clean = p1Clean[:idx] + "wondering if you'd be interested in something."
	} else if idx := strings.Index(lowerP1, "wondering if you would be interested in "); idx != -1 {
		p1Clean = p1Clean[:idx] + "wondering if you'd be interested in something."
	}

	if !isCustom {
		// Ensure pitch transition is cleanly present in paragraph 1 without duplicates
		lowerP1 = strings.ToLower(p1Clean)
		hasTransition := strings.Contains(lowerP1, "wondering if you'd be interested") ||
			strings.Contains(lowerP1, "wondering if you would be interested") ||
			strings.Contains(lowerP1, "quick question") ||
			strings.Contains(lowerP1, "wanted to reach out")

		if !hasTransition && p1Clean != "" {
			p1Clean = strings.TrimRight(p1Clean, " .!?,") + ". I was wondering if you'd be interested in something."
		}

		// Ensure paragraph 2 strictly terminates at canonical sentence (if paragraph 2 is used)
		targetEnd := "stopping it from turning some visitors into customers."
		if idx := strings.Index(strings.ToLower(p2Clean), targetEnd); idx != -1 {
			p2Clean = p2Clean[:idx+len(targetEnd)]
		} else if p2Clean != "" {
			p2Clean = strings.TrimSuffix(p2Clean, " into customers.")
			p2Clean = strings.TrimSuffix(p2Clean, "into customers.")
			p2Clean = strings.TrimRight(p2Clean, " .!?,") + ". While I was on your website, I noticed some things that could be stopping it from turning some visitors into customers."
		}
	}

	// Fallback to legacy single-string if paragraph1 is missing
	if p1Clean == "" && legacy != "" {
		return cleanName, SanitizeIcebreaker(legacy)
	}

	var greeting string
	if cleanName != "" {
		greeting = "Hey " + cleanName + ","
	} else {
		greeting = "Hey,"
	}

	if p2Clean != "" {
		return cleanName, greeting + "\n\n" + p1Clean + "\n\n" + p2Clean
	}
	return cleanName, greeting + "\n\n" + p1Clean
}

// SanitizeIcebreaker strips unwanted sign-offs, closing CTAs, and markdown formatting
func SanitizeIcebreaker(raw string) string {
	cleaned := strings.TrimSpace(raw)
	// Strip markdown bold/italics asterisks (e.g. **7 days a week** -> 7 days a week)
	cleaned = strings.ReplaceAll(cleaned, "**", "")
	cleaned = strings.ReplaceAll(cleaned, "*", "")

	lines := strings.Split(cleaned, "\n")
	var kept []string
	for _, line := range lines {
		l := strings.TrimSpace(strings.ToLower(line))
		if strings.HasPrefix(l, "best regards") || strings.HasPrefix(l, "kind regards") ||
			strings.HasPrefix(l, "best,") || strings.HasPrefix(l, "regards,") ||
			strings.HasPrefix(l, "[your name]") || strings.HasPrefix(l, "looking forward to") ||
			strings.HasPrefix(l, "thanks for considering") || strings.HasPrefix(l, "feel free to") ||
			strings.HasPrefix(l, "would love the chance") {
			continue
		}
		kept = append(kept, line)
	}
	return strings.TrimSpace(strings.Join(kept, "\n"))
}

// CleanMarkdown strips URLs, images, and excessive whitespace
func CleanMarkdown(md string, maxChars int) string {
	spaceRe := regexp.MustCompile(`\n{3,}`)
	cleaned := spaceRe.ReplaceAllString(md, "\n\n")

	linkRe := regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
	cleaned = linkRe.ReplaceAllString(cleaned, "$1")

	imgRe := regexp.MustCompile(`!\[([^\]]*)\]\([^)]+\)`)
	cleaned = imgRe.ReplaceAllString(cleaned, "")

	cleaned = strings.TrimSpace(cleaned)
	if maxChars > 0 && len(cleaned) > maxChars {
		return cleaned[:maxChars]
	}
	return cleaned
}

// Robust JSON extraction supporting raw JSON, markdown fences, and regex fallbacks
func parseJSON(raw string) map[string]string {
	data := make(map[string]string)
	trimmed := strings.TrimSpace(raw)

	// Direct attempt
	if err := json.Unmarshal([]byte(trimmed), &data); err == nil && len(data) > 0 {
		return data
	}

	// Substring between first { and last }
	first := strings.Index(trimmed, "{")
	last := strings.LastIndex(trimmed, "}")
	if first != -1 && last != -1 && last > first {
		sub := trimmed[first : last+1]
		if err := json.Unmarshal([]byte(sub), &data); err == nil && len(data) > 0 {
			return data
		}
	}

	// Regex fallbacks
	nameRe := regexp.MustCompile(`(?s)"(?:firstName|first_name)"\s*:\s*"([^"]+)"`)
	if m := nameRe.FindStringSubmatch(trimmed); len(m) > 1 {
		data["firstName"] = m[1]
	}

	p1Re := regexp.MustCompile(`(?s)"(?:paragraph1|paragraph_1)"\s*:\s*"((?:[^"\\]|\\.)*)"`)
	if m := p1Re.FindStringSubmatch(trimmed); len(m) > 1 {
		var unescaped string
		if err := json.Unmarshal([]byte(`"`+m[1]+`"`), &unescaped); err == nil {
			data["paragraph1"] = unescaped
		} else {
			data["paragraph1"] = m[1]
		}
	}

	p2Re := regexp.MustCompile(`(?s)"(?:paragraph2|paragraph_2)"\s*:\s*"((?:[^"\\]|\\.)*)"`)
	if m := p2Re.FindStringSubmatch(trimmed); len(m) > 1 {
		var unescaped string
		if err := json.Unmarshal([]byte(`"`+m[1]+`"`), &unescaped); err == nil {
			data["paragraph2"] = unescaped
		} else {
			data["paragraph2"] = m[1]
		}
	}

	iceRe := regexp.MustCompile(`(?s)"icebreaker"\s*:\s*"((?:[^"\\]|\\.)*)"`)
	if m := iceRe.FindStringSubmatch(trimmed); len(m) > 1 {
		var unescaped string
		if err := json.Unmarshal([]byte(`"`+m[1]+`"`), &unescaped); err == nil {
			data["icebreaker"] = unescaped
		} else {
			data["icebreaker"] = m[1]
		}
	}

	return data
}

// GenerateAbstracts provides backwards compatibility if needed
func GenerateAbstracts(markdownPages []string) []string {
	var abstracts []string
	prompt := `You are provided a Markdown scrape of a website page. Provide a two-paragraph abstract of what this page is about.
Return in JSON format: {"abstract":"your abstract goes here"}`

	for _, markdown := range markdownPages {
		content, err := callChatCompletion(prompt, CleanMarkdown(markdown, 2000), 0.3, 512, true)
		if err != nil {
			fmt.Printf("Abstract generation error: %v\n", err)
			continue
		}
		abstracts = append(abstracts, content)
	}
	return abstracts
}

// GenerateIcebreaker provides backwards compatibility if needed
func GenerateIcebreaker(abstracts []string, email string, companyName string) (string, string) {
	return GenerateIcebreakerCondensed(abstracts, email, companyName)
}
