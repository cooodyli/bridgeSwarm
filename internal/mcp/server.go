package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/cooodyli/bridgeSwarm/internal/driver"
)

const (
	ProtocolVersion = "2024-11-05"
	ServerName      = "bridgeswarm"
	DefaultVersion  = "0.1.0"
)

// Server serves the bridgeSwarm MCP tools over JSON-RPC 2.0 stdio.
type Server struct {
	Handler *Handler
	Version string
}

// NewServer creates an MCP Server backed by dataRoot (defaults to swarm.DefaultDataRoot()).
func NewServer(dataRoot, version string) *Server {
	if version == "" {
		version = DefaultVersion
	}
	return &Server{
		Handler: NewHandler(dataRoot),
		Version: version,
	}
}

// RegisterDriver registers a pluggable runtime Driver (e.g. "t3", "cli") on the server's Handler.
func (s *Server) RegisterDriver(name string, d driver.Driver) *Server {
	s.Handler.RegisterDriver(name, d)
	return s
}

// WithDrivers registers multiple pluggable runtime Drivers on the server's Handler.
func (s *Server) WithDrivers(drivers map[string]driver.Driver) *Server {
	s.Handler.WithDrivers(drivers)
	return s
}

type rpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type toolDef struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

type toolCallParams struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type toolCallContent struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type toolCallResult struct {
	Content []toolCallContent `json:"content"`
	IsError bool              `json:"isError,omitempty"`
}

// ToolDefinitions returns the 5 MCP tool schemas.
func ToolDefinitions() []toolDef {
	return []toolDef{
		{
			Name:        ToolManage,
			Description: "Manage a bridgeSwarm swarm: init, title, add member (with optional public brief), bind member metadata/thread_id, status, or kill member.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"swarm_id":       map[string]any{"type": "string", "description": "Swarm ID (bind to T3 threadId or custom ID)."},
					"action":         map[string]any{"type": "string", "enum": []string{"init", "title", "add", "bind", "status", "kill"}},
					"title":          map[string]any{"type": "string", "description": "Short swarm title (for init or title)."},
					"name":           map[string]any{"type": "string", "description": "Worker roster name (for add, bind, or kill)."},
					"role":           map[string]any{"type": "string", "description": "Member role: coordinator, worker, monitor, narrator."},
					"model":          map[string]any{"type": "string", "description": "Model name for the member."},
					"provider":       map[string]any{"type": "string", "description": "Optional provider name (e.g. codex, claude, gemini, antigravity)."},
					"brief":          map[string]any{"type": "string", "description": "Public assignment brief posted on the board when adding a member."},
					"thread_id":      map[string]any{"type": "string", "description": "Optional conversation/thread ID."},
					"t3_thread_id":   map[string]any{"type": "string", "description": "Optional T3 thread ID for wake routing."},
					"workspace":      map[string]any{"type": "string", "description": "Workspace or worktree path."},
					"workspace_mode": map[string]any{"type": "string", "description": "inherit | share | branch | worktree."},
					"owned_paths":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional owned directory prefixes or globs for soft ownership feedback on [done] posts."},
					"depends_on":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional member names that must post [done] before this member auto-unlocks and spawns."},
					"pre_verify_cmd": map[string]any{"type": "string", "description": "Optional deterministic shell command run before waking/unlocking this member; output is prepended as [pre-verify]."},
					"context_files":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Optional key repo files to include in a bounded [context-snapshot] prepended to SpawnRequest.Brief."},
					"branch":         map[string]any{"type": "string", "description": "Optional git branch override for worktree drivers."},
					"driver":         map[string]any{"type": "string", "description": "t3 | cli | manual."},
					"workdir":        map[string]any{"type": "string", "description": "Repository working directory (for init or add)."},
					"pid":            map[string]any{"type": "integer", "description": "Optional worker process ID (for bind)."},
					"agent":          map[string]any{"type": "string", "description": "Caller name (defaults to coordinator)."},
				},
				"required": []string{"swarm_id", "action"},
			},
		},
		{
			Name:        ToolPlan,
			Description: "Read or update plan.json (goal, per-worker task titles, and grouped workstream threads).",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"swarm_id": map[string]any{"type": "string"},
					"action":   map[string]any{"type": "string", "enum": []string{"get", "set"}},
					"goal": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"title": map[string]any{"type": "string"},
							"line":  map[string]any{"type": "string"},
						},
					},
					"tasks": map[string]any{
						"type":                 "object",
						"additionalProperties": map[string]any{"type": "string"},
					},
					"threads": map[string]any{
						"type": "array",
						"items": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"id":    map[string]any{"type": "string"},
								"title": map[string]any{"type": "string"},
								"goal":  map[string]any{"type": "string"},
								"tasks": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
							},
						},
					},
				},
				"required": []string{"swarm_id"},
			},
		},
		{
			Name:        ToolPost,
			Description: "Post a message to the swarm board (board.jsonl) and resolve wake_targets for @mentions / @all.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"swarm_id": map[string]any{"type": "string"},
					"agent":    map[string]any{"type": "string", "description": "Sender roster name."},
					"text":     map[string]any{"type": "string", "description": "Message body (use @name or @all to wake peers, [done] when finished)."},
					"kind":     map[string]any{"type": "string", "description": "Optional message kind (e.g. brief)."},
					"channel":  map[string]any{"type": "string", "description": "Optional channel name."},
				},
				"required": []string{"swarm_id", "agent", "text"},
			},
		},
		{
			Name:        ToolRead,
			Description: "Read messages from the swarm board (oldest first after since, specific seqs, or latest N) or roster status.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"swarm_id": map[string]any{"type": "string"},
					"agent":    map[string]any{"type": "string", "description": "Reader name to advance last_read_seq."},
					"since":    map[string]any{"type": "integer", "description": "Return messages with seq > since."},
					"limit":    map[string]any{"type": "integer", "description": "Max messages to return (default 20)."},
					"seqs":          map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Exact seq numbers to fetch."},
					"status":        map[string]any{"type": "boolean", "description": "If true, return roster and progress instead of messages."},
					"mentions_only": map[string]any{"type": "boolean", "description": "If true (with agent set), return only messages mentioning agent (or @all) or sent by agent, skipping control messages."},
					"channel":       map[string]any{"type": "string", "description": "Optional channel filter (empty message channel is treated as 'main')."},
					"brief_only":    map[string]any{"type": "boolean", "description": "If true, return only messages with kind == 'brief'."},
				},
				"required": []string{"swarm_id"},
			},
		},
		{
			Name:        ToolWait,
			Description: "Park an agent on the swarm board (updating wake_mode and wait_since) and optionally poll until woken.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"swarm_id":         map[string]any{"type": "string"},
					"agent":            map[string]any{"type": "string"},
					"since":            map[string]any{"type": "integer"},
					"mentions_only":    map[string]any{"type": "boolean", "description": "Wake only on @agent or @all (default true)."},
					"timeout_seconds":  map[string]any{"type": "integer", "description": "0 to park immediately, >0 to block and poll until woken."},
					"poll_interval_ms": map[string]any{"type": "integer", "description": "Polling interval in ms when timeout_seconds > 0 (default 250)."},
				},
				"required": []string{"swarm_id", "agent"},
			},
		},
	}
}

// ServeStdio runs the JSON-RPC 2.0 loop on os.Stdin and os.Stdout.
func (s *Server) ServeStdio(ctx context.Context) error {
	return s.Serve(ctx, os.Stdin, os.Stdout)
}

// Serve runs the JSON-RPC 2.0 loop on the provided reader and writer.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	enc := json.NewEncoder(w)

	for scanner.Scan() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		default:
		}
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var req rpcRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			_ = enc.Encode(rpcResponse{
				JSONRPC: "2.0",
				ID:      json.RawMessage("null"),
				Error:   &rpcError{Code: -32700, Message: "parse error: " + err.Error()},
			})
			continue
		}

		// JSON-RPC notifications have no id and must not receive a response.
		if len(req.ID) == 0 || string(req.ID) == "null" {
			if strings.HasPrefix(req.Method, "notifications/") {
				continue
			}
		}

		resp := s.handleRequest(ctx, req)
		if resp == nil {
			continue
		}
		if err := enc.Encode(resp); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func (s *Server) handleRequest(ctx context.Context, req rpcRequest) *rpcResponse {
	if len(req.ID) == 0 {
		// Notification without id: ignore silently.
		return nil
	}
	resp := &rpcResponse{
		JSONRPC: "2.0",
		ID:      req.ID,
	}

	switch req.Method {
	case "initialize":
		resp.Result = map[string]any{
			"protocolVersion": ProtocolVersion,
			"capabilities": map[string]any{
				"tools": map[string]any{},
			},
			"serverInfo": map[string]any{
				"name":    ServerName,
				"version": s.Version,
			},
		}
	case "ping":
		resp.Result = map[string]any{}
	case "tools/list":
		resp.Result = map[string]any{
			"tools": ToolDefinitions(),
		}
	case "tools/call":
		var params toolCallParams
		if err := json.Unmarshal(req.Params, &params); err != nil {
			resp.Error = &rpcError{Code: -32602, Message: "invalid params: " + err.Error()}
			return resp
		}
		resp.Result = s.dispatchTool(ctx, params)
	default:
		resp.Error = &rpcError{Code: -32601, Message: fmt.Sprintf("method not found: %s", req.Method)}
	}
	return resp
}

func (s *Server) dispatchTool(ctx context.Context, params toolCallParams) toolCallResult {
	var (
		res any
		err error
	)
	rawArgs := params.Arguments
	if len(rawArgs) == 0 {
		rawArgs = json.RawMessage("{}")
	}

	switch params.Name {
	case ToolManage:
		var args ManageArgs
		if err = json.Unmarshal(rawArgs, &args); err == nil {
			res, err = s.Handler.HandleManage(ctx, args)
		}
	case ToolPlan:
		var args PlanArgs
		if err = json.Unmarshal(rawArgs, &args); err == nil {
			res, err = s.Handler.HandlePlan(ctx, args)
		}
	case ToolPost:
		var args PostArgs
		if err = json.Unmarshal(rawArgs, &args); err == nil {
			res, err = s.Handler.HandlePost(ctx, args)
		}
	case ToolRead:
		var args ReadArgs
		if err = json.Unmarshal(rawArgs, &args); err == nil {
			res, err = s.Handler.HandleRead(ctx, args)
		}
	case ToolWait:
		var args WaitArgs
		if err = json.Unmarshal(rawArgs, &args); err == nil {
			res, err = s.Handler.HandleWait(ctx, args)
		}
	default:
		return toolCallResult{
			Content: []toolCallContent{{Type: "text", Text: fmt.Sprintf("unknown tool: %s", params.Name)}},
			IsError: true,
		}
	}

	if err != nil {
		return toolCallResult{
			Content: []toolCallContent{{Type: "text", Text: err.Error()}},
			IsError: true,
		}
	}

	b, err := json.Marshal(res)
	if err != nil {
		return toolCallResult{
			Content: []toolCallContent{{Type: "text", Text: "marshal error: " + err.Error()}},
			IsError: true,
		}
	}
	return toolCallResult{
		Content: []toolCallContent{{Type: "text", Text: string(b)}},
	}
}
