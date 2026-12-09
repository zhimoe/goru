package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"strings"
	"testing"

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
