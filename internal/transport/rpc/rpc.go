package rpc

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json/v2"
	"fmt"
	"io"
	"strings"
	"sync"
	"sync/atomic"
	"uuid"

	"github.com/zhimoe/goru/internal/core/engine"
	"github.com/zhimoe/goru/internal/core/runtime"
	"github.com/zhimoe/goru/internal/protocol"
)

type jsonRPCMessage struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      any            `json:"id,omitempty"`
	Method  string         `json:"method,omitempty"`
	Params  map[string]any `json:"params,omitempty"`
	Result  any            `json:"result,omitempty"`
	Error   *jsonRPCError  `json:"error,omitempty"`
}

type jsonRPCError struct {
	Code    int    `json:"code"`
	Data    any    `json:"data,omitempty"`
	Message string `json:"message"`
}

// Server serves bidirectional JSON-RPC 2.0 over stdio for Python SDK and subprocess embedding.
type Server struct {
	rt      *runtime.Runtime
	in      io.Reader
	out     io.Writer
	writeMu sync.Mutex

	pendingMu sync.Mutex
	pending   map[string]chan jsonRPCMessage
	nextID    atomic.Int64
}

func NewServer(rt *runtime.Runtime, in io.Reader, out io.Writer) *Server {
	return &Server{
		rt:      rt,
		in:      in,
		out:     out,
		pending: make(map[string]chan jsonRPCMessage),
	}
}

func (s *Server) send(msg jsonRPCMessage) error {
	msg.JSONRPC = "2.0"
	b, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	_, err = fmt.Fprintln(s.out, string(b))
	return err
}

func (s *Server) callClient(ctx context.Context, method string, params map[string]any) (jsonRPCMessage, error) {
	id := fmt.Sprintf("srv-%d", s.nextID.Add(1))
	ch := make(chan jsonRPCMessage, 1)
	s.pendingMu.Lock()
	s.pending[id] = ch
	s.pendingMu.Unlock()
	defer func() {
		s.pendingMu.Lock()
		delete(s.pending, id)
		s.pendingMu.Unlock()
	}()

	if err := s.send(jsonRPCMessage{ID: id, Method: method, Params: params}); err != nil {
		return jsonRPCMessage{}, err
	}
	select {
	case <-ctx.Done():
		return jsonRPCMessage{}, ctx.Err()
	case resp := <-ch:
		return resp, nil
	}
}

// Serve runs the stdio JSON-RPC 2.0 loop until EOF or context cancellation.
func (s *Server) Serve(ctx context.Context) error {
	conn, cancel := context.WithCancel(ctx)
	defer cancel()
	scanner := bufio.NewScanner(s.in)
	scanner.Buffer(make([]byte, 0, 64*1024), 8*1024*1024)

	var wg sync.WaitGroup
	for scanner.Scan() {
		if ctx.Err() != nil {
			break
		}
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var msg jsonRPCMessage
		if err := json.Unmarshal(line, &msg); err != nil {
			_ = s.send(jsonRPCMessage{Error: &jsonRPCError{Code: -32700, Message: "parse error: " + err.Error()}})
			continue
		}
		// Response to a server->client callback (approval/ask).
		if msg.Method == "" && msg.ID != nil {
			key := fmt.Sprint(msg.ID)
			s.pendingMu.Lock()
			ch, ok := s.pending[key]
			s.pendingMu.Unlock()
			if ok {
				select {
				case ch <- msg:
				default:
				}
			}
			continue
		}
		// Handle client request concurrently so turn.run can receive approval responses & cancel/steer!
		req := msg
		wg.Go(func() { s.handleRequest(conn, req) })
	}
	cancel()
	wg.Wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return scanner.Err()
}

func (s *Server) handleRequest(ctx context.Context, req jsonRPCMessage) {
	reply := func(res any, err error) {
		if req.ID == nil {
			return
		}
		if err != nil {
			var progress any
			if req.Method == "session.rewind" {
				progress = res
			}
			_ = s.send(jsonRPCMessage{ID: req.ID, Error: &jsonRPCError{Code: -32000, Message: err.Error(), Data: progress}})
			return
		}
		_ = s.send(jsonRPCMessage{ID: req.ID, Result: res})
	}

	p := req.Params
	str := func(k string) string {
		v, _ := p[k].(string)
		return v
	}

	switch req.Method {
	case "initialize":
		prov, model := s.rt.Engine.ActiveModel()
		reply(map[string]any{
			"name":     "goru",
			"version":  "2.0.0",
			"provider": prov,
			"model":    model,
		}, nil)

	case "session.create":
		sess, err := s.rt.Engine.EnsureSession(ctx, str("session_id"), str("title"), "", "")
		reply(sess, err)

	case "session.list":
		list, err := s.rt.Store.ListSessions(ctx, 50)
		reply(map[string]any{"sessions": list}, err)

	case "session.history":
		msgs, err := s.rt.Store.ListBranch(ctx, str("session_id"), "")
		reply(map[string]any{"messages": msgs}, err)

	case "turn.run":
		sid := str("session_id")
		if sid == "" {
			sid = uuid.New().String()
		}
		images, err := rpcImages(p["images"])
		if err != nil {
			reply(nil, err)
			return
		}
		approvalHook := protocol.ApprovalHookFunc(func(aCtx context.Context, aReq protocol.ApprovalRequest) (protocol.ApprovalDecision, error) {
			resp, err := s.callClient(aCtx, "approval.request", map[string]any{
				"approval_id": aReq.ID,
				"session_id":  aReq.SessionID,
				"tool_name":   aReq.ToolName,
				"risk_level":  aReq.RiskLevel,
				"summary":     aReq.Summary,
				"diff":        aReq.Diff,
				"args":        aReq.Args,
			})
			if err != nil {
				return protocol.ApprovalDecision{Approved: false, Reason: err.Error()}, err
			}
			m, _ := resp.Result.(map[string]any)
			approved, _ := m["approved"].(bool)
			always, _ := m["always_allow"].(bool)
			reason, _ := m["reason"].(string)
			return protocol.ApprovalDecision{Approved: approved, AlwaysAllow: always, Reason: reason}, nil
		})
		askHook := protocol.AskHookFunc(func(aCtx context.Context, aReq protocol.AskRequest) (protocol.AskResponse, error) {
			resp, err := s.callClient(aCtx, "ask.request", map[string]any{
				"ask_id":     aReq.ID,
				"session_id": aReq.SessionID,
				"question":   aReq.Question,
				"options":    aReq.Options,
			})
			if err != nil {
				return protocol.AskResponse{}, err
			}
			m, _ := resp.Result.(map[string]any)
			ans, _ := m["answer"].(string)
			return protocol.AskResponse{Answer: ans}, nil
		})

		trace, err := s.rt.RunTurn(ctx, engine.TurnInput{
			SessionID:    sid,
			OutputSchema: engine.SchemaText(req.Params["output_schema"]), Prompt: str("prompt"), Images: images,
			ApprovalHook: approvalHook,
			AskHook:      askHook,
		}, func(ev protocol.Event) {
			_ = s.send(jsonRPCMessage{
				Method: "event",
				Params: map[string]any{"event": ev},
			})
		})
		reply(map[string]any{"session_id": sid, "trace": trace}, err)

	case "turn.steer":
		if err := s.rt.Engine.QueueSteer(ctx, str("session_id"), str("instruction")); err != nil {
			reply(nil, err)
			return
		}
		reply(map[string]any{"ok": true}, nil)

	case "turn.cancel":
		ok := s.rt.Engine.Cancel(str("session_id"))
		reply(map[string]any{"cancelled": ok}, nil)

	case "session.compact":
		headID, err := s.rt.Engine.Compact(ctx, str("session_id"), nil)
		reply(map[string]any{"head_event_id": headID}, err)

	case "session.rewind":
		n, err := s.rt.Engine.Rewind(ctx, str("session_id"), str("message_id"))
		reply(map[string]any{"restored_files": n}, err)

	case "session.fork":
		forked, err := s.rt.Engine.Fork(ctx, str("session_id"), str("message_id"), str("title"))
		reply(forked, err)

	case "model.switch":
		err := s.rt.SwitchSessionModel(str("session_id"), str("provider"), str("model"))
		reply(map[string]any{"ok": err == nil}, err)

	case "audit.list":
		audits, err := s.rt.Store.ListAudit(ctx, str("session_id"), 100)
		reply(map[string]any{"audit_events": audits}, err)

	case "doctor":
		reply(s.rt.Doctor(), nil)

	default:
		reply(nil, fmt.Errorf("unknown method %q", req.Method))
	}
}

func rpcImages(v any) ([]protocol.ImageAttachment, error) {
	raw, _ := v.([]any)
	if len(raw) > 4 {
		return nil, fmt.Errorf("at most 4 images are supported")
	}
	out := make([]protocol.ImageAttachment, 0, len(raw))
	for _, item := range raw {
		m, _ := item.(map[string]any)
		img := protocol.ImageAttachment{}
		img.MIMEType, _ = m["mime_type"].(string)
		img.Data, _ = m["data"].(string)
		img.Path, _ = m["path"].(string)
		if !strings.HasPrefix(img.MIMEType, "image/") || strings.TrimSpace(img.Data) == "" {
			return nil, fmt.Errorf("each image needs image/* mime_type and base64 data")
		}
		if _, err := base64.StdEncoding.DecodeString(img.Data); err != nil {
			return nil, fmt.Errorf("invalid base64 image data: %w", err)
		}
		out = append(out, img)
	}
	return out, nil
}
