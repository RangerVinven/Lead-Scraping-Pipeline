package utils

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultHomeserverUser = "daniel"
	DefaultHomeserverHost = "192.168.1.124"
	DefaultDockerImage    = "gosom/google-maps-scraper:latest"
	DefaultConnectTimeout = "4" // 4 seconds
)

// GetAntigravitySSHKey finds the SSH key with "antigravity" in its name in ~/.ssh
func GetAntigravitySSHKey() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	exact := filepath.Join(home, ".ssh", "id_ed25519_antigravity")
	if _, err := os.Stat(exact); err == nil {
		return exact
	}

	matches, _ := filepath.Glob(filepath.Join(home, ".ssh", "*antigravity*"))
	for _, m := range matches {
		if !strings.HasSuffix(m, ".pub") {
			return m
		}
	}
	return exact
}

// CheckHomeserverHealth verifies that the homeserver is online, reachable via SSH, and either Docker or the native scraper binary is functional
func CheckHomeserverHealth(user, host string) error {
	keyPath := GetAntigravitySSHKey()
	if keyPath == "" {
		return fmt.Errorf("antigravity SSH key not found in ~/.ssh")
	}

	target := fmt.Sprintf("%s@%s", user, host)
	// Quick check via SSH: accept either functional Docker OR extracted native google-maps-scraper binary
	cmd := exec.Command("ssh",
		"-i", keyPath,
		"-o", "ConnectTimeout="+DefaultConnectTimeout,
		"-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=accept-new",
		target,
		"(docker info >/dev/null 2>&1 && docker run --rm alpine true >/dev/null 2>&1) || test -x \"$HOME/.local/share/lead-scraper/google-maps-scraper\"",
	)

	out, err := cmd.CombinedOutput()
	if err != nil {
		errMsg := strings.TrimSpace(string(out))
		if errMsg == "" {
			errMsg = err.Error()
		}
		return fmt.Errorf("homeserver connection check failed: %s", errMsg)
	}

	return nil
}

// RunRemoteDockerMapsScraper uploads queries to the homeserver, executes google-maps-scraper inside Docker,
// streams the live output back, and downloads the resulting CSV.
func RunRemoteDockerMapsScraper(user, host, localQueryFile, localOutputFile string) error {
	keyPath := GetAntigravitySSHKey()
	target := fmt.Sprintf("%s@%s", user, host)

	timestamp := time.Now().Unix()
	remoteDir := fmt.Sprintf("/tmp/lead_pipeline_%d", timestamp)
	remoteQueryFile := fmt.Sprintf("%s/queries.txt", remoteDir)
	remoteOutputFile := fmt.Sprintf("%s/results.csv", remoteDir)

	fmt.Printf("[Remote] Creating working directory %s on %s...\n", remoteDir, target)
	mkdirCmd := exec.Command("ssh",
		"-i", keyPath,
		"-o", "ConnectTimeout="+DefaultConnectTimeout,
		"-o", "BatchMode=yes",
		target,
		fmt.Sprintf("mkdir -p %s", remoteDir),
	)
	if out, err := mkdirCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to create remote directory: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	fmt.Printf("[Remote] Transferring %s to homeserver...\n", localQueryFile)
	scpUpCmd := exec.Command("scp",
		"-i", keyPath,
		"-o", "ConnectTimeout="+DefaultConnectTimeout,
		"-o", "BatchMode=yes",
		localQueryFile,
		fmt.Sprintf("%s:%s", target, remoteQueryFile),
	)
	if out, err := scpUpCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to upload query file: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	// Use Docker if container creation works; otherwise automatically fall back to the extracted native binary on the homeserver
	remoteCommand := fmt.Sprintf(
		"if docker run --rm alpine true >/dev/null 2>&1; then "+
			"docker run --rm -v %s:/data %s -input /data/queries.txt -results /data/results.csv -c 10 -exit-on-inactivity 1m; "+
			"else "+
			"PLAYWRIGHT_BROWSERS_PATH=\"$HOME/.local/share/lead-scraper/browsers\" "+
			"PLAYWRIGHT_DRIVER_PATH=\"$HOME/.local/share/lead-scraper/ms-playwright-go\" "+
			"\"$HOME/.local/share/lead-scraper/google-maps-scraper\" -input %s -results %s -c 10 -exit-on-inactivity 1m; "+
			"fi",
		remoteDir, DefaultDockerImage, remoteQueryFile, remoteOutputFile,
	)

	fmt.Printf("[Remote Homeserver] Executing Maps Scraper on %s...\n", target)
	fmt.Println("--- Remote Scraper Live Output ---")

	runCmd := exec.Command("ssh",
		"-i", keyPath,
		"-o", "BatchMode=yes",
		target,
		remoteCommand,
	)

	stdout, err := runCmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("error creating stdout pipe: %v", err)
	}
	stderr, err := runCmd.StderrPipe()
	if err != nil {
		return fmt.Errorf("error creating stderr pipe: %v", err)
	}

	if err := runCmd.Start(); err != nil {
		return fmt.Errorf("error starting remote docker process: %v", err)
	}

	go func() {
		scanner := bufio.NewScanner(stdout)
		for scanner.Scan() {
			fmt.Printf("[Homeserver] %s\n", scanner.Text())
		}
	}()

	go func() {
		scanner := bufio.NewScanner(stderr)
		for scanner.Scan() {
			fmt.Fprintf(os.Stderr, "[Homeserver ERR] %s\n", scanner.Text())
		}
	}()

	if err := runCmd.Wait(); err != nil {
		return fmt.Errorf("remote scraper failed: %v", err)
	}
	fmt.Println("----------------------------------")

	fmt.Printf("[Remote] Downloading %s to %s...\n", remoteOutputFile, localOutputFile)
	scpDownCmd := exec.Command("scp",
		"-i", keyPath,
		"-o", "ConnectTimeout="+DefaultConnectTimeout,
		"-o", "BatchMode=yes",
		fmt.Sprintf("%s:%s", target, remoteOutputFile),
		localOutputFile,
	)
	if out, err := scpDownCmd.CombinedOutput(); err != nil {
		return fmt.Errorf("failed to download remote scraper results: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	// Cleanup remote temp directory in background
	go func() {
		cleanupCmd := exec.Command("ssh",
			"-i", keyPath,
			"-o", "ConnectTimeout="+DefaultConnectTimeout,
			"-o", "BatchMode=yes",
			target,
			fmt.Sprintf("rm -rf %s", remoteDir),
		)
		_ = cleanupCmd.Run()
	}()

	fmt.Println("[Remote] Successfully retrieved scraped leads from homeserver Docker container!")
	return nil
}
