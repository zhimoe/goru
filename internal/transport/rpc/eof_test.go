package rpc_test

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json/v2"
	"fmt"
	"github.com/zhimoe/goru/internal/transport/headless"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/llm"
	"github.com/zhimoe/goru/internal/protocol"
	"github.com/zhimoe/goru/internal/transport/acp"
	"github.com/zhimoe/goru/internal/transport/rpc"
)

type writerProvider struct{}

func (writerProvider) Name() string { return "write" }
func (writerProvider) Stream(context.Context, llm.Request, func(llm.Delta)) (llm.Response, error) {
	return llm.Response{ToolCalls: []protocol.ToolCall{{ID: "write", Name: "write_file", Arguments: map[string]any{"path": "a.txt", "content": "test"}}}}, nil
}

func TestEOFWhileWaitingForApproval(t *testing.T) {
	for _, method := range []string{"turn.run", "session/prompt"} {
		t.Run(method, func(t *testing.T) {
			rt, err := runtime.New(t.Context(), runtime.Options{Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true, ApprovalMode: "ask", CustomProvider: writerProvider{}})
			if err != nil {
				t.Fatal(err)
			}
			defer rt.Close()
			in, send := io.Pipe()
			output, out := io.Pipe()
			defer output.Close()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			done := make(chan error, 1)
			var serve func(context.Context) error
			if method == "turn.run" {
				serve = rpc.NewServer(rt, in, out).Serve
			} else {
				serve = acp.NewServer(rt, in, out).Serve
			}
			go func() { done <- serve(ctx); out.Close() }()
			callback := make(chan struct{}, 1)
			go func() {
				scanner := bufio.NewScanner(output)
				for scanner.Scan() {
					line := scanner.Text()
					if strings.Contains(line, "approval.request") || strings.Contains(line, "session/request_permission") {
						callback <- struct{}{}
					}
				}
			}()
			_, err = fmt.Fprintf(send, `{"jsonrpc":"2.0","id":1,"method":%q,"params":{"session_id":"s","sessionId":"s","prompt":"write"}}`+"\n", method)
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-callback:
			case <-time.After(3 * time.Second):
				t.Fatal("missing callback")
			}
			send.Close()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(time.Second):
				cancel()
				<-done
				t.Fatal("EOF failed to release pending callback")
			}
		})
	}
}

type textProvider struct{ writerProvider }

func (textProvider) Stream(_ context.Context, _ llm.Request, emit func(llm.Delta)) (llm.Response, error) {
	emit(llm.Delta{Text: "fixture"})
	return llm.Response{Text: "fixture", StopReason: "end_turn"}, nil
}

func TestTransportContract(t *testing.T) {
	for _, method := range []string{"turn.run", "session/prompt", "headless"} {
		t.Run(method, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			rt, err := runtime.New(ctx, runtime.Options{Workspace: t.TempDir(), InMemoryStore: true, DisableMCP: true, CustomProvider: textProvider{}})
			if err != nil {
				t.Fatal(err)
			}
			defer rt.Close()
			if method == "headless" {
				var out bytes.Buffer
				tr, err := headless.Run(ctx, rt, headless.Options{SessionID: "s", Prompt: "hello", Stdout: &out, Stderr: io.Discard, Stdin: strings.NewReader("")})
				if err != nil || tr.StopReason != "end_turn" || strings.TrimSpace(out.String()) != "fixture" {
					t.Fatal(out.String(), tr, err)
				}
			} else {
				in, send := io.Pipe()
				output, out := io.Pipe()
				defer send.Close()
				defer output.Close()
				serve := rpc.NewServer(rt, in, out).Serve
				if method == "session/prompt" {
					serve = acp.NewServer(rt, in, out).Serve
				}
				done := make(chan error, 1)
				go func() { done <- serve(ctx); out.Close() }()
				stop := context.AfterFunc(ctx, func() { output.Close(); send.Close() })
				defer stop()
				if _, err := fmt.Fprintf(send, `{"jsonrpc":"2.0","id":1,"method":%q,"params":{"session_id":"s","sessionId":"s","prompt":"hello"}}`+"\n", method); err != nil {
					t.Fatal(err)
				}
				scanner := bufio.NewScanner(output)
				var result map[string]any
				for scanner.Scan() {
					var frame struct {
						Result map[string]any `json:"result"`
					}
					if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
						t.Fatal(err)
					}
					if frame.Result != nil {
						result = frame.Result
						break
					}
				}
				send.Close()
				if !strings.Contains(protocol.MarshalJSONString(result), "end_turn") {
					t.Fatal(result)
				}
				if err := <-done; err != nil {
					t.Fatal(err)
				}
			}
			messages, err := rt.Store.ListMessages(ctx, "s")
			if err != nil || len(messages) != 2 || messages[0].Content != "hello" || messages[1].Content != "fixture" {
				t.Fatal(messages, err)
			}
		})
	}
}
