package lsp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

func TestDiagnosticsPullAndPush(t *testing.T) {
	for _, pull := range []bool{true, false} {
		var fromServer, toServer bytes.Buffer
		server := connection{w: &fromServer}
		initID, _ := jsonrpc.MakeID(float64(1))
		var capabilities json.RawMessage = json.RawMessage(`{"capabilities":{}}`)
		if pull {
			capabilities = json.RawMessage(`{"capabilities":{"diagnosticProvider":{"interFileDependencies":false,"workspaceDiagnostics":false}}}`)
		}
		if err := server.send(&jsonrpc.Response{ID: initID, Result: capabilities}); err != nil {
			t.Fatal(err)
		}

		const uri = "file:///test.go"
		if pull {
			diagID, _ := jsonrpc.MakeID(float64(2))
			err := server.send(&jsonrpc.Response{
				ID: diagID, Result: json.RawMessage(`{"kind":"full","items":[{"message":"test diagnostic"}]}`),
			})
			if err != nil {
				t.Fatal(err)
			}
		} else if err := server.notify("textDocument/publishDiagnostics", map[string]any{
			"uri": uri, "diagnostics": []map[string]string{{"message": "test diagnostic"}},
		}); err != nil {
			t.Fatal(err)
		}

		client := connection{r: bufio.NewReader(&fromServer), w: &toServer, workspace: "file:///", uri: uri}
		got, err := client.diagnose("go", "package main")
		if err != nil || len(got) != 1 || got[0].Message != "test diagnostic" {
			t.Fatalf("pull=%t: diagnostics = %+v, %v", pull, got, err)
		}
		if !strings.Contains(toServer.String(), "textDocument/didOpen") ||
			strings.Contains(toServer.String(), "textDocument/diagnostic") != pull {
			t.Fatalf("unexpected requests: %s", &toServer)
		}
	}
}

func TestLanguageServerProcess(t *testing.T) {
	mode := os.Getenv("AGLET_TEST_LSP")
	switch mode {
	case "bad":
		fmt.Print("Content-Length: bad\r\n\r\n")
	case "short":
		fmt.Print("Content-Length: 50\r\n\r\n{")
	case "wait":
		conn, err := net.Dial("tcp", os.Getenv("AGLET_TEST_LSP_ADDR"))
		if err != nil {
			os.Exit(2)
		}
		defer conn.Close()
		time.Sleep(time.Minute)
	default:
		return
	}
	os.Exit(0)
}

func TestDiagnoseProcessFailures(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	run := func(ctx context.Context) error {
		dir := t.TempDir()
		_, err := Diagnose(ctx, dir, filepath.Join(dir, "a.go"), "go", "package a", exe, []string{"-test.run=TestLanguageServerProcess"})
		return err
	}
	for _, tc := range []struct{ mode, detail string }{{"bad", "invalid Content-Length"}, {"short", "unexpected EOF"}} {
		t.Setenv("AGLET_TEST_LSP", tc.mode)
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		err := run(ctx)
		cancel()
		if err == nil || !strings.Contains(err.Error(), tc.detail) {
			t.Fatalf("%s: %v", tc.mode, err)
		}
	}
	ln, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.ParseIP("127.0.0.1")})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ln.SetDeadline(time.Now().Add(10 * time.Second))
	t.Setenv("AGLET_TEST_LSP", "wait")
	t.Setenv("AGLET_TEST_LSP_ADDR", ln.Addr().String())
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- run(ctx) }()
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cancel()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server did not stop")
	}
	conn.SetReadDeadline(time.Now().Add(time.Second))
	var b [1]byte
	if _, err := conn.Read(b[:]); err == nil {
		t.Fatal("child connection still open")
	} else if e, ok := err.(net.Error); ok && e.Timeout() {
		t.Fatal(err)
	}
}
