package utils

import (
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
