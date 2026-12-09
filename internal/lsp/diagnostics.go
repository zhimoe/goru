// Package lsp requests diagnostics from configured stdio language servers.
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"

	"github.com/zhimoe/aglet/internal/proc"
	"github.com/zhimoe/aglet/internal/textutil"
)

const (
	maxMessageBytes  = 8 * 1024 * 1024
	MaxDocumentBytes = 2 * 1024 * 1024
	MaxDiagnostics   = 200
)

type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type Diagnostic struct {
	Range struct {
		Start Position `json:"start"`
		End   Position `json:"end"`
	} `json:"range"`
	Severity int    `json:"severity,omitzero"`
	Code     any    `json:"code,omitempty"`
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
}

type Result struct {
	Diagnostics []Diagnostic `json:"diagnostics"`
	Truncated   bool         `json:"truncated"`
}

// Diagnose starts a language server and returns the diagnostics for an open
// document. Locations follow LSP's zero-based line and UTF-16 column convention.
func Diagnose(ctx context.Context, workspace, path, language, document, command string, args []string) (Result, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, command, args...)
	cmd.Dir = workspace
	cmd.WaitDelay = time.Second
	proc.Configure(cmd)
	cmd.Cancel = func() error {
		proc.KillGroup(cmd.Process.Pid)
		return cmd.Process.Kill()
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return Result{}, err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return Result{}, err
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return Result{}, err
	}
	defer func() {
		cancel()
		_ = cmd.Wait()
	}()

	conn := connection{r: bufio.NewReader(out), w: in, uri: fileURI(path), workspace: fileURI(workspace)}
	diagnostics, err := conn.diagnose(language, document)
	if ctx.Err() != nil {
		return Result{}, ctx.Err()
	}
	if err != nil {
		return Result{}, fmt.Errorf("language server %s: %w", command, err)
	}
	result := Result{Diagnostics: diagnostics, Truncated: len(diagnostics) > MaxDiagnostics}
	result.Diagnostics = result.Diagnostics[:min(len(diagnostics), MaxDiagnostics)]
	for i := range result.Diagnostics {
		result.Diagnostics[i].Message = textutil.ClipBytes(result.Diagnostics[i].Message, 4096, "...")
	}
	return result, nil
}

type connection struct {
	r           *bufio.Reader
	w           io.Writer
	uri         string
	workspace   string
	nextID      int
	published   bool
	diagnostics []Diagnostic
}

func (c *connection) diagnose(language, document string) ([]Diagnostic, error) {
	folders := []map[string]string{{"uri": c.workspace, "name": "workspace"}}
	params := map[string]any{
		"processId": os.Getpid(), "rootUri": c.workspace, "workspaceFolders": folders,
		"capabilities": map[string]any{
			"textDocument": map[string]any{"diagnostic": map[string]any{}},
			"workspace":    map[string]bool{"configuration": true, "workspaceFolders": true},
		},
	}
	var initialized struct {
		Capabilities struct {
			DiagnosticProvider json.RawMessage `json:"diagnosticProvider"`
		} `json:"capabilities"`
	}
	if err := c.call("initialize", params, &initialized); err != nil {
		return nil, err
	}
	if err := c.notify("initialized", map[string]any{}); err != nil {
		return nil, err
	}
	if err := c.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": c.uri, "languageId": language, "version": 1, "text": document},
	}); err != nil {
		return nil, err
	}
	pull := initialized.Capabilities.DiagnosticProvider
	if len(pull) > 0 && string(pull) != "null" && string(pull) != "false" {
		var report struct {
			Items []Diagnostic `json:"items"`
		}
		err := c.call("textDocument/diagnostic", map[string]any{
			"textDocument": map[string]string{"uri": c.uri},
		}, &report)
		if err == nil {
			return report.Items, nil
		}
		protocolErr, ok := errors.AsType[*jsonrpc.Error](err)
		if !ok || protocolErr.Code != jsonrpc.CodeMethodNotFound {
			return nil, err
		}
	}
	for !c.published {
		if _, err := c.receive(); err != nil {
			return nil, err
		}
	}
	return c.diagnostics, nil
}

func (c *connection) call(method string, params, out any) error {
	c.nextID++
	id, err := jsonrpc.MakeID(float64(c.nextID))
	if err != nil {
		return err
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	if err := c.send(&jsonrpc.Request{ID: id, Method: method, Params: raw}); err != nil {
		return err
	}
	for {
		response, err := c.receive()
		if err != nil {
			return err
		}
		if response == nil || response.ID != id {
			continue
		}
		if response.Error != nil {
			return response.Error
		}
		return json.Unmarshal(response.Result, out)
	}
}

func (c *connection) notify(method string, params any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return err
	}
	return c.send(&jsonrpc.Request{Method: method, Params: raw})
}

func (c *connection) send(message jsonrpc.Message) error {
	body, err := jsonrpc.EncodeMessage(message)
	if err != nil {
		return err
	}
	if _, err := fmt.Fprintf(c.w, "Content-Length: %d\r\n\r\n", len(body)); err != nil {
		return err
	}
	_, err = c.w.Write(body)
	return err
}

func (c *connection) receive() (*jsonrpc.Response, error) {
	size := 0
	for {
		line, err := c.r.ReadSlice('\n')
		if err != nil {
			return nil, err
		}
		field := strings.TrimSpace(string(line))
		if field == "" {
			break
		}
		name, text, found := strings.Cut(field, ":")
		if found && strings.EqualFold(name, "Content-Length") {
			size, err = strconv.Atoi(strings.TrimSpace(text))
			if err != nil {
				return nil, fmt.Errorf("invalid Content-Length: %w", err)
			}
		}
	}
	if size <= 0 || size > maxMessageBytes {
		return nil, fmt.Errorf("invalid language server message size %d", size)
	}
	body := make([]byte, size)
	if _, err := io.ReadFull(c.r, body); err != nil {
		return nil, err
	}
	msg, err := jsonrpc.DecodeMessage(body)
	if err != nil {
		return nil, err
	}
	switch incoming := msg.(type) {
	case *jsonrpc.Response:
		return incoming, nil
	case *jsonrpc.Request:
		if incoming.ID.IsValid() {
			return nil, c.respond(incoming)
		}
		if incoming.Method == "textDocument/publishDiagnostics" {
			var notification struct {
				URI         string       `json:"uri"`
				Diagnostics []Diagnostic `json:"diagnostics"`
			}
			if err := json.Unmarshal(incoming.Params, &notification); err != nil {
				return nil, err
			}
			if notification.URI == c.uri {
				c.diagnostics, c.published = notification.Diagnostics, true
			}
		}
	}
	return nil, nil
}

func (c *connection) respond(req *jsonrpc.Request) error {
	resp := &jsonrpc.Response{ID: req.ID, Result: json.RawMessage("null")}
	switch req.Method {
	case "workspace/configuration":
		var configuration struct {
			Items []json.RawMessage `json:"items"`
		}
		if err := json.Unmarshal(req.Params, &configuration); err != nil {
			return err
		}
		result, err := json.Marshal(make([]any, len(configuration.Items)))
		if err != nil {
			return err
		}
		resp.Result = result
	case "workspace/workspaceFolders":
		result, err := json.Marshal([]map[string]string{{"uri": c.workspace, "name": "workspace"}})
		if err != nil {
			return err
		}
		resp.Result = result
	case "client/registerCapability", "client/unregisterCapability", "window/workDoneProgress/create":
	default:
		resp.Result = nil
		resp.Error = &jsonrpc.Error{Code: jsonrpc.CodeMethodNotFound, Message: "request is not supported"}
	}
	return c.send(resp)
}

func fileURI(path string) string {
	path = filepath.ToSlash(path)
	uri := url.URL{Scheme: "file"}
	if remote, ok := strings.CutPrefix(path, "//"); ok {
		host, rest, _ := strings.Cut(remote, "/")
		uri.Host, path = host, "/"+rest
	} else if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	uri.Path = path
	return uri.String()
}
