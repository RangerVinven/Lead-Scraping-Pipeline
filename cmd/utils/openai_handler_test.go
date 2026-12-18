package utils

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAssembleIcebreaker(t *testing.T) {
	tests := []struct {
		name          string
		inputName     string
		p1            string
		p2            string
		expectedGreet string
		expectedInP1  string
		expectedEndP2 string
	}{
		{
			name:          "Valid human name with pitch transition",
			inputName:     "Dorothy",
			p1:            "Love how thorough you are with floor maintenance services.",
			p2:            "I hope you'll forgive me, but I checked out your site quite a bit. I can see that reliability is important to you guys. While I was on your website, I noticed some things that could be stopping it from turning some visitors into customers.",
			expectedGreet: "Hey Dorothy,",
			expectedInP1:  "I was wondering if you'd be interested in something.",
			expectedEndP2: "stopping it from turning some visitors into customers.",
		},
		{
			name:          "Blocked town name defaults to generic Hey,",
			inputName:     "Aberdeen",
			p1:            "Love how you handle domestic cleans. I was wondering if you'd be interested in something.",
			p2:            "I hope you'll forgive me, but I checked out your site quite a bit. I can see that quality is important to you guys. While I was on your website, I noticed some things that could be stopping it from turning some visitors into customers.",
			expectedGreet: "Hey,",
			expectedInP1:  "I was wondering if you'd be interested in something.",
			expectedEndP2: "stopping it from turning some visitors into customers.",
		},
		{
			name:          "Missing sentence 2 in P2 is stitched automatically",
			inputName:     "David",
			p1:            "Love how you focus on water-fed pole equipment.",
			p2:            "I hope you'll forgive me, but I checked out your site quite a bit. I can see that customer satisfaction is important to you guys.",
			expectedGreet: "Hey David,",
			expectedInP1:  "I was wondering if you'd be interested in something.",
			expectedEndP2: "stopping it from turning some visitors into customers.",
		},
		{
			name:          "Unknown name defaults to generic Hey,",
			inputName:     "Unknown",
			p1:            "Love how you handle exterior cleaning. I was wondering if you'd be interested in something.",
			p2:            "I hope you'll forgive me, but I checked out your site quite a bit. I can see that safety is important to you guys. While I was on your website, I noticed some things that could be stopping it from turning some visitors into customers.",
			expectedGreet: "Hey,",
			expectedInP1:  "I was wondering if you'd be interested in something.",
			expectedEndP2: "stopping it from turning some visitors into customers.",
		},
		{
			name:          "Prompt example leak is detected and neutralized",
			inputName:     "Connor",
			p1:            "Love how transparent you are about sourcing directly from single-origin farms—also a fan of your flexible letterbox delivery model.",
			p2:            "I hope you'll forgive me, but I checked out your site quite a bit. I can see that customer experience is important to you guys. While I was on your website, I noticed some things that could be stopping it from turning some visitors into customers.",
			expectedGreet: "Hey Connor,",
			expectedInP1:  "Love how dedicated you are to delivering quality service",
			expectedEndP2: "stopping it from turning some visitors into customers.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			extractedName, icebreaker := AssembleIcebreaker(tt.inputName, tt.p1, tt.p2, "")
			lines := strings.Split(icebreaker, "\n")
			greeting := lines[0]

			if greeting != tt.expectedGreet {
				t.Errorf("Expected greeting '%s', got '%s'", tt.expectedGreet, greeting)
			}

			if !strings.Contains(icebreaker, tt.expectedInP1) {
				t.Errorf("Expected paragraph 1 to contain '%s', got:\n%s", tt.expectedInP1, icebreaker)
			}

			if !strings.HasSuffix(strings.TrimSpace(icebreaker), tt.expectedEndP2) {
				t.Errorf("Expected paragraph 2 to end with '%s', got:\n%s", tt.expectedEndP2, icebreaker)
			}

			if tt.inputName == "Aberdeen" && extractedName != "" {
				t.Errorf("Expected blocked name to return empty, got '%s'", extractedName)
			}
		})
	}
}

func TestAssembleIcebreakerWithTemplate(t *testing.T) {
	// Test custom template without stopping-it termination check
	customTemplate := "Paragraph 1: Praise service. Paragraph 2: Note SEO opportunities."
	extractedName, icebreaker := AssembleIcebreakerWithTemplate("Sarah", "Praise service.", "Note SEO opportunities.", "", true)
	if extractedName != "Sarah" {
		t.Errorf("Expected Sarah, got %s", extractedName)
	}
	if !strings.HasPrefix(icebreaker, "Hey Sarah,\n\nPraise service.") {
		t.Errorf("Unexpected icebreaker format: %s", icebreaker)
	}
	if strings.Contains(icebreaker, "stopping it from turning some visitors into customers.") {
		t.Errorf("Custom template should not enforce conversion audit ending if not present in input")
	}

	// Test default template preserves canonical ending
	_, defaultIce := AssembleIcebreakerWithTemplate("John", "Praise.", "Observation.", "", false)
	if !strings.HasSuffix(strings.TrimSpace(defaultIce), "stopping it from turning some visitors into customers.") {
		t.Errorf("Default template must enforce canonical ending, got: %s", defaultIce)
	}
	_ = customTemplate
}

func TestCleanMarkdown(t *testing.T) {
	input := "## Title\n\nCheck out [Our Services](https://example.com/services)!\n\n![Logo](https://example.com/logo.png)\n\n\n\nParagraph text."
	cleaned := CleanMarkdown(input, 1000)

	if strings.Contains(cleaned, "https://example.com/services") {
		t.Errorf("Expected link URL to be stripped, got: %s", cleaned)
	}
	if strings.Contains(cleaned, "https://example.com/logo.png") {
		t.Errorf("Expected image tag to be stripped, got: %s", cleaned)
	}
	if strings.Contains(cleaned, "\n\n\n") {
		t.Errorf("Expected excessive linebreaks to be collapsed, got: %s", cleaned)
	}
}

func TestBuildIcebreakerPromptsStaticSystemAndClean(t *testing.T) {
	sys1, user1, isCustom1 := buildIcebreakerPrompts([]string{"Page one content"}, "sarah@alpha.co.uk", "Alpha Growers", "", "")
	sys2, user2, isCustom2 := buildIcebreakerPrompts([]string{"Page two content"}, "info@beta.co.uk", "Beta Farms", "", "")

	if isCustom1 || isCustom2 {
		t.Fatalf("Expected default templates to have isCustom=false")
	}
	if sys1 != sys2 {
		t.Errorf("System prompt must remain byte-identical across leads for Ollama KV cache reuse")
	}
	if strings.Contains(sys1, "BACKUP:") || strings.Contains(sys1, "paragraph2") {
		t.Errorf("System prompt should not contain stale BACKUP 2-paragraph instructions")
	}
	if !strings.Contains(user1, "Email: sarah@alpha.co.uk") || !strings.Contains(user1, "Company Name: Alpha Growers") {
		t.Errorf("User prompt missing Email/Company context: %s", user1)
	}
	if !strings.Contains(user2, "Email: info@beta.co.uk") || !strings.Contains(user2, "Company Name: Beta Farms") {
		t.Errorf("User prompt missing Email/Company context: %s", user2)
	}
}

func TestOllamaBaseRoot(t *testing.T) {
	cases := map[string]string{
		"http://localhost:11434/v1/": "http://localhost:11434",
		"http://localhost:11434/v1":  "http://localhost:11434",
		"http://localhost:11434/":    "http://localhost:11434",
		"http://localhost:11434":     "http://localhost:11434",
	}
	for input, want := range cases {
		if got := ollamaBaseRoot(input); got != want {
			t.Errorf("ollamaBaseRoot(%q) = %q, want %q", input, got, want)
		}
	}
}

func TestCallChatCompletionOllamaOptions(t *testing.T) {
	var capturedPath string
	var capturedReq ollamaChatRequest

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&capturedReq); err != nil {
			t.Fatalf("decode error: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"{\"firstName\":\"Sarah\",\"paragraph1\":\"Love how you focus on rainwater harvesting. Wanted to reach out with a quick question.\"}"}}`))
	}))
	defer srv.Close()

	t.Setenv("USE_OPENAI", "false")
	t.Setenv("OLLAMA_BASE_URL", srv.URL+"/v1/")
	t.Setenv("OLLAMA_MODEL", "qwen2.5:7b")

	firstName, icebreaker := GenerateIcebreakerCondensed([]string{"We use rainwater harvesting."}, "sarah@growers.co.uk", "Growers Ltd")
	if capturedPath != "/api/chat" {
		t.Errorf("Expected Ollama native path /api/chat, got %s", capturedPath)
	}
	if capturedReq.Options.NumGPU == nil || *capturedReq.Options.NumGPU != ollamaNumGPU || capturedReq.Options.NumCtx != ollamaNumCtx {
		t.Errorf("Expected num_gpu=%d num_ctx=%d, got num_gpu=%v num_ctx=%d", ollamaNumGPU, ollamaNumCtx, capturedReq.Options.NumGPU, capturedReq.Options.NumCtx)
	}
	if capturedReq.Format != "json" {
		t.Errorf("Expected JSON format mode, got %q", capturedReq.Format)
	}
	if firstName != "Sarah" || !strings.HasPrefix(icebreaker, "Hey Sarah,") {
		t.Errorf("Unexpected result firstName=%q icebreaker=%q", firstName, icebreaker)
	}
}

func TestResetOllamaCache(t *testing.T) {
	var capturedPath string
	var body map[string]any

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		capturedPath = r.URL.Path
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decode error: %v", err)
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"done":true}`))
	}))
	defer srv.Close()

	t.Setenv("USE_OPENAI", "false")
	t.Setenv("OLLAMA_BASE_URL", srv.URL+"/v1/")
	t.Setenv("OLLAMA_MODEL", "qwen2.5:7b")

	if err := ResetOllamaCache(); err != nil {
		t.Fatalf("ResetOllamaCache failed: %v", err)
	}
	if capturedPath != "/api/generate" {
		t.Errorf("expected /api/generate, got %s", capturedPath)
	}
	if body["model"] != "qwen2.5:7b" {
		t.Errorf("expected model qwen2.5:7b, got %v", body["model"])
	}
	if ka, ok := body["keep_alive"].(float64); !ok || ka != 0 {
		t.Errorf("expected keep_alive=0, got %v", body["keep_alive"])
	}
}

func TestCallChatCompletionFallsBackOnCudaMallocOOM(t *testing.T) {
	var seenNumGPU []*int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req ollamaChatRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Fatalf("decode error: %v", err)
		}
		seenNumGPU = append(seenNumGPU, req.Options.NumGPU)
		w.Header().Set("Content-Type", "application/json")
		if len(seenNumGPU) == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"error":"cudaMalloc failed: out of memory"}`))
			return
		}
		_, _ = w.Write([]byte(`{"message":{"role":"assistant","content":"{\"firstName\":\"Unknown\",\"paragraph1\":\"Love your team. Wanted to reach out with a quick question.\"}"}}`))
	}))
	defer srv.Close()

	t.Setenv("USE_OPENAI", "false")
	t.Setenv("OLLAMA_BASE_URL", srv.URL+"/v1/")
	t.Setenv("OLLAMA_MODEL", "qwen2.5:7b")

	out, err := callChatCompletion("sys", "user", 0.3, 220, true)
	if err != nil {
		t.Fatalf("expected auto-fit fallback to succeed, got err: %v", err)
	}
	if len(seenNumGPU) != 2 || seenNumGPU[0] == nil || *seenNumGPU[0] != ollamaNumGPU || seenNumGPU[1] != nil {
		t.Fatalf("unexpected num_gpu sequence: %#v", seenNumGPU)
	}
	if !strings.Contains(out, "Love your team") {
		t.Errorf("unexpected response: %s", out)
	}
}
