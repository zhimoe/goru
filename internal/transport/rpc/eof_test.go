package rpc_test

import (
	"bufio"
	"context"
	"fmt"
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
