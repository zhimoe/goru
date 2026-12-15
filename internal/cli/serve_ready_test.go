package cli

import (
	"bufio"
	"bytes"
	"encoding/json/v2"
	"io"
	"net/http"
	"testing"
	"time"
)

func TestServePrintReadyAndExitOnStdinClose(t *testing.T) {
	ws := t.TempDir()
	t.Setenv("MOTE_DATA_DIR", t.TempDir())
	t.Setenv("MOTE_CONFIG_DIR", t.TempDir())

	stdinR, stdinW := io.Pipe()
	stdoutR, stdoutW := io.Pipe()
	var stderr bytes.Buffer

	exitCh := make(chan int, 1)
	go func() {
		code := Run([]string{
			"serve",
			"--workspace", ws,
			"--port", "0",
			"--token", "test-host-token",
			"--print-ready",
			"--exit-on-stdin-close",
			"--no-session",
			"--no-mcp",
			"--no-web",
		}, stdinR, stdoutW, &stderr)
		_ = stdoutW.Close()
		exitCh <- code
	}()

	lineCh := make(chan string, 1)
	go func() {
		sc := bufio.NewScanner(stdoutR)
		if sc.Scan() {
			lineCh <- sc.Text()
		}
		_, _ = io.Copy(io.Discard, stdoutR)
	}()

	var readyLine string
	select {
	case readyLine = <-lineCh:
	case code := <-exitCh:
		t.Fatalf("serve exited early with code %d: %s", code, stderr.String())
	case <-time.After(5 * time.Second):
		_ = stdinW.Close()
		t.Fatalf("timeout waiting for ready line; stderr=%s", stderr.String())
	}

	var ready struct {
		Type            string `json:"type"`
		ProtocolVersion int    `json:"protocol_version"`
		Version         string `json:"version"`
		URL             string `json:"url"`
		Workspace       string `json:"workspace"`
		PID             int    `json:"pid"`
		Token           string `json:"token"`
	}
	if err := json.Unmarshal([]byte(readyLine), &ready); err != nil {
		t.Fatalf("invalid ready JSON %q: %v", readyLine, err)
	}
	if ready.Type != "ready" || ready.ProtocolVersion != 1 || ready.URL == "" || ready.PID <= 0 {
		t.Fatalf("unexpected ready payload: %+v", ready)
	}
	if ready.Token != "" {
		t.Fatalf("explicitly supplied token must NOT be echoed in ready line")
	}

	// Verify /api/v1/capabilities is reachable on the ephemeral port.
	req, err := http.NewRequest("GET", ready.URL+"/api/v1/capabilities", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer test-host-token")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET capabilities: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from capabilities, got %d", resp.StatusCode)
	}

	// Closing stdin must trigger graceful shutdown with exit code 0.
	_ = stdinW.Close()
	select {
	case code := <-exitCh:
		if code != 0 {
			t.Fatalf("expected clean exit 0, got %d (stderr=%s)", code, stderr.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("serve did not shut down after stdin closed")
	}
}
