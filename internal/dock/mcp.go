package dock

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/realchendahuang/AgyMate/internal/version"
)

const mcpDefaultProtocolVersion = "2024-11-05"

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpError       `json:"error,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// MCPServer exposes Pure Go native Gemini.app Task mode tools over stdio JSON-RPC 2.0.
// Register via `agymate dock mcp` in Antigravity / Codex / Claude Code / Cursor.
type MCPServer struct {
	engine  *Engine
	manager *Manager
}

// NewMCPServer constructs a stdio MCP server backed by engine.
func NewMCPServer(engine *Engine) *MCPServer {
	return &MCPServer{engine: engine, manager: NewManager(engine.cfg)}
}

// ServeStdio serves newline-delimited JSON-RPC 2.0 requests on os.Stdin/os.Stdout.
func (s *MCPServer) ServeStdio(ctx context.Context) error {
	return s.ServeStream(ctx, os.Stdin, os.Stdout)
}

// ServeStream serves JSON-RPC 2.0 requests over arbitrary streams (used by stdio & tests).
func (s *MCPServer) ServeStream(ctx context.Context, r io.Reader, w io.Writer) error {
	reader := bufio.NewReaderSize(r, 1024*1024)
	var writeMu sync.Mutex
	var inflightMu sync.Mutex
	inflight := map[string]context.CancelFunc{}
	var wg sync.WaitGroup
	defer wg.Wait()

	writeResp := func(resp mcpResponse) error {
		raw, err := json.Marshal(resp)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		if _, err := w.Write(raw); err != nil {
			return err
		}
		_, err = w.Write([]byte("\n"))
		return err
	}

	for {
		if ctx.Err() != nil {
			return nil
		}
		line, err := reader.ReadBytes('\n')
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 && bytes.HasPrefix(trimmed, []byte("{")) {
			var req mcpRequest
			if jerr := json.Unmarshal(trimmed, &req); jerr != nil {
				_ = writeResp(mcpResponse{
					JSONRPC: "2.0",
					ID:      json.RawMessage("null"),
					Error:   &mcpError{Code: -32700, Message: "parse error: " + jerr.Error()},
				})
			} else if req.Method == "notifications/cancelled" {
				var p struct {
					RequestID json.RawMessage `json:"requestId"`
				}
				if json.Unmarshal(req.Params, &p) == nil && len(bytes.TrimSpace(p.RequestID)) > 0 {
					key := string(bytes.TrimSpace(p.RequestID))
					inflightMu.Lock()
					cancel := inflight[key]
					inflightMu.Unlock()
					if cancel != nil {
						cancel()
					}
				}
			} else if isLongRunningToolCall(req) {
				reqCopy := req
				idKey := string(bytes.TrimSpace(reqCopy.ID))
				callCtx, callCancel := context.WithCancel(ctx)
				if idKey != "" {
					inflightMu.Lock()
					inflight[idKey] = callCancel
					inflightMu.Unlock()
				}
				wg.Add(1)
				go func() {
					defer wg.Done()
					defer func() {
						callCancel()
						if idKey != "" {
							inflightMu.Lock()
							delete(inflight, idKey)
							inflightMu.Unlock()
						}
					}()
					if resp, ok := s.handleRequest(callCtx, reqCopy); ok {
						_ = writeResp(resp)
					}
				}()
			} else if resp, ok := s.handleRequest(ctx, req); ok {
				if werr := writeResp(resp); werr != nil {
					return werr
				}
			}
		}
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}

func isLongRunningToolCall(req mcpRequest) bool {
	if req.Method != "tools/call" || !mcpHasID(req.ID) {
		return false
	}
	var params struct {
		Name string `json:"name"`
	}
	if json.Unmarshal(req.Params, &params) != nil {
		return false
	}
	return params.Name == "dispatch" || params.Name == "followup" ||
		params.Name == "chat" || params.Name == "media" || params.Name == "research" ||
		params.Name == "swarm_run" || params.Name == "swarm_merge" || params.Name == "nightshift_run"
}

func mcpHasID(id json.RawMessage) bool {
	trimmed := bytes.TrimSpace(id)
	return len(trimmed) > 0 && !bytes.Equal(trimmed, []byte("null"))
}

func (s *MCPServer) handleRequest(ctx context.Context, req mcpRequest) (mcpResponse, bool) {
	isCall := mcpHasID(req.ID)
	switch req.Method {
	case "notifications/initialized", "notifications/cancelled":
		return mcpResponse{}, false
	case "initialize":
		var params struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &params)
		protoVer := strings.TrimSpace(params.ProtocolVersion)
		if protoVer == "" {
			protoVer = mcpDefaultProtocolVersion
		}
		return mcpResponse{
			JSONRPC: "2.0",
			ID:      req.ID,
			Result: map[string]any{
				"protocolVersion": protoVer,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{
					"name":    "agymate-dock",
					"version": version.Version,
				},
			},
		}, isCall
	case "ping":
		return mcpResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{}}, isCall
	case "tools/list":
		return mcpResponse{JSONRPC: "2.0", ID: req.ID, Result: map[string]any{"tools": dockMCPTools()}}, isCall
	case "tools/call":
		var params struct {
			Name      string         `json:"name"`
			Arguments map[string]any `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &params); err != nil {
			return mcpErr(req.ID, -32602, "invalid params"), isCall
		}
		res, unknown := s.callTool(ctx, params.Name, params.Arguments)
		if unknown {
			return mcpErr(req.ID, -32601, "Unknown tool: "+params.Name), isCall
		}
		return mcpResponse{JSONRPC: "2.0", ID: req.ID, Result: res}, isCall
	default:
		if !isCall {
			return mcpResponse{}, false
		}
		return mcpErr(req.ID, -32601, "Method not found: "+req.Method), true
	}
}

func mcpErr(id json.RawMessage, code int, msg string) mcpResponse {
	if !mcpHasID(id) {
		id = json.RawMessage("null")
	}
	return mcpResponse{JSONRPC: "2.0", ID: id, Error: &mcpError{Code: code, Message: msg}}
}

func dockMCPTools() []map[string]any {
	tools := []map[string]any{
		{
			"name":        "dispatch",
			"description": "向本机 macOS Gemini.app 任务模式纯后台派发一件新任务并等待 result.md 末行 DONE 完成（纯 Go 原生引擎，零弹窗）。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dir":          map[string]any{"type": "string", "description": "目标项目文件夹绝对路径"},
					"brief_text":   map[string]any{"type": "string", "description": "任务书正文内容"},
					"timeout":      map[string]any{"type": "number", "description": "超时时间（分钟），默认 15", "default": 15},
					"conv_title":   map[string]any{"type": "string", "description": "可选侧栏会话标题（≤28字）"},
					"quality_gate": map[string]any{"type": "boolean", "description": "是否启用五段式交回质量自检", "default": false},
				},
				"required": []string{"dir", "brief_text"},
			},
		},
		{
			"name":        "followup",
			"description": "在已有 Gemini.app 对话（conv_id）中沿用上下文继续追问并等待 result.md 完成。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"conv_id": map[string]any{"type": "string", "description": "要追问的会话 ID"},
					"dir":     map[string]any{"type": "string", "description": "目标项目文件夹绝对路径"},
					"text":    map[string]any{"type": "string", "description": "追问内容"},
					"timeout": map[string]any{"type": "number", "description": "超时时间（分钟），默认 15", "default": 15},
				},
				"required": []string{"conv_id", "dir", "text"},
			},
		},
		{
			"name":        "status",
			"description": "查看 AgyMate Dock 当前在跑、排队与最近的任务状态汇总。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"all": map[string]any{"type": "boolean", "description": "是否返回全部历史任务", "default": false},
				},
			},
		},
		{
			"name":        "pool_status",
			"description": "查看 Gemini.app 复用会话池槽位状态（空闲/占用/保留期/异常）与当前健康度。",
			"inputSchema": map[string]any{
				"type":       "object",
				"properties": map[string]any{},
			},
		},
		{
			"name":        "resolve_mount",
			"description": "只读解析目标项目目录在当前 Gemini.app 激活账号下匹配到的最深已连接父目录。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"dir": map[string]any{"type": "string", "description": "目标项目目录绝对路径"},
				},
				"required": []string{"dir"},
			},
		},
		{
			"name":        "batch",
			"description": "原生并发派发一批任务；spec 支持 {\"tasks\":[...],\"max_concurrent\":N} 或任务数组。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"spec":           map[string]any{"type": "object", "description": "batch 规格（tasks 数组 / batch_id / max_concurrent）"},
					"max_concurrent": map[string]any{"type": "number", "description": "覆盖最大并发数，默认 4"},
				},
				"required": []string{"spec"},
			},
		},
		{
			"name":        "watch",
			"description": "等待一个 batch 完成并返回最终状态。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"batch_id":    map[string]any{"type": "string", "description": "batch ID"},
					"timeout_min": map[string]any{"type": "number", "description": "超时分钟数，默认 30", "default": 30},
				},
				"required": []string{"batch_id"},
			},
		},
		{
			"name":        "cancel",
			"description": "取消一个原生 Dock 任务。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"task_id": map[string]any{"type": "string", "description": "任务 ID"},
				},
				"required": []string{"task_id"},
			},
		},
		{
			"name":        "batches",
			"description": "列出最近的原生 batch 状态。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit": map[string]any{"type": "number", "description": "返回条数，默认 20", "default": 20},
				},
			},
		},
	}
	return append(tools, advancedMCPTools()...)
}

func (s *MCPServer) callTool(ctx context.Context, name string, args map[string]any) (map[string]any, bool) {
	if args == nil {
		args = map[string]any{}
	}
	switch name {
	case "dispatch":
		dir := mcpStr(args, "dir")
		brief := mcpStr(args, "brief_text")
		if dir == "" || brief == "" {
			return mcpToolErr("dispatch 需要提供 dir 与 brief_text"), false
		}
		res := s.engine.Run(ctx, RunOptions{
			Dir:         dir,
			BriefText:   brief,
			TimeoutMin:  mcpFloat(args, "timeout", DefaultTimeoutMin),
			ConvTitle:   mcpStr(args, "conv_title"),
			QualityGate: mcpBool(args, "quality_gate"),
		})
		if res.ExitCode != 0 {
			return mcpToolErr(fmt.Sprintf("执行失败 (exit %d): %s", res.ExitCode, res.Error)), false
		}
		payload := map[string]any{
			"task_id":     res.TaskID,
			"result_path": res.ResultPath,
			"conv_id":     res.ConvID,
			"elapsed_sec": res.ElapsedSec,
			"result":      res.ResultText,
		}
		raw, _ := json.MarshalIndent(payload, "", "  ")
		return mcpToolOK(string(raw)), false

	case "followup":
		cid := mcpStr(args, "conv_id")
		dir := mcpStr(args, "dir")
		text := mcpStr(args, "text")
		if cid == "" || dir == "" || text == "" {
			return mcpToolErr("followup 需要提供 conv_id、dir 与 text"), false
		}
		res := s.engine.Run(ctx, RunOptions{
			Dir:        dir,
			ConvID:     cid,
			BriefText:  text,
			TimeoutMin: mcpFloat(args, "timeout", DefaultTimeoutMin),
		})
		if res.ExitCode != 0 {
			return mcpToolErr(fmt.Sprintf("追问失败 (exit %d): %s", res.ExitCode, res.Error)), false
		}
		payload := map[string]any{
			"task_id":     res.TaskID,
			"result_path": res.ResultPath,
			"conv_id":     res.ConvID,
			"elapsed_sec": res.ElapsedSec,
			"result":      res.ResultText,
		}
		raw, _ := json.MarshalIndent(payload, "", "  ")
		return mcpToolOK(string(raw)), false

	case "status":
		showAll := mcpBool(args, "all")
		mgr := NewManager(s.engine.cfg)
		snap := mgr.Snapshot(ctx, false)
		if !showAll && len(snap.RecentTasks) > 8 {
			snap.RecentTasks = snap.RecentTasks[:8]
		}
		raw, _ := json.MarshalIndent(map[string]any{
			"active_user": snap.ActiveUserAlias,
			"paused":      snap.Health.Paused,
			"queued":      snap.QueuedTasks,
			"running":     snap.RunningTasks,
			"recent":      snap.RecentTasks,
		}, "", "  ")
		return mcpToolOK(string(raw)), false

	case "pool_status":
		mgr := NewManager(s.engine.cfg)
		snap := mgr.Snapshot(ctx, false)
		raw, _ := json.MarshalIndent(map[string]any{
			"pool":   snap.Pool,
			"health": snap.Health,
		}, "", "  ")
		return mcpToolOK(string(raw)), false

	case "resolve_mount":
		dir := mcpStr(args, "dir")
		if dir == "" {
			return mcpToolErr("resolve_mount 需要提供 dir"), false
		}
		code, resp := s.engine.ResolveMount(ctx, dir)
		raw, _ := json.MarshalIndent(resp, "", "  ")
		if code != 0 || !resp.OK {
			return mcpToolErr(string(raw)), false
		}
		return mcpToolOK(string(raw)), false

	case "batch":
		rawSpec, ok := args["spec"]
		if !ok {
			return mcpToolErr("batch 需要提供 spec"), false
		}
		raw, err := json.Marshal(rawSpec)
		if err != nil {
			return mcpToolErr("spec 无法序列化: " + err.Error()), false
		}
		spec, err := ParseBatchSpec(raw)
		if err != nil {
			return mcpToolErr(err.Error()), false
		}
		if mc := int(mcpFloat(args, "max_concurrent", 0)); mc > 0 {
			spec.MaxConcurrent = mc
		}
		manifest, err := s.manager.StartBatch(ctx, spec)
		if err != nil {
			return mcpToolErr("batch 启动失败: " + err.Error()), false
		}
		out, _ := json.MarshalIndent(manifest, "", "  ")
		return mcpToolOK(string(out)), true

	case "watch":
		batchID := mcpStr(args, "batch_id")
		if batchID == "" {
			return mcpToolErr("watch 需要提供 batch_id"), false
		}
		timeout := time.Duration(mcpFloat(args, "timeout_min", 30) * float64(time.Minute))
		status, err := s.manager.WatchBatch(ctx, batchID, timeout)
		if err != nil {
			return mcpToolErr("watch 失败: " + err.Error()), false
		}
		out, _ := json.MarshalIndent(status, "", "  ")
		return mcpToolOK(string(out)), false

	case "cancel":
		taskID := mcpStr(args, "task_id")
		if taskID == "" {
			return mcpToolErr("cancel 需要提供 task_id"), false
		}
		stopped, err := s.manager.StopTask(ctx, taskID, "")
		if err != nil {
			return mcpToolErr("取消失败: " + err.Error()), false
		}
		out, _ := json.MarshalIndent(map[string]any{"ok": true, "task_id": taskID, "stopped": stopped}, "", "  ")
		return mcpToolOK(string(out)), false

	case "batches":
		limit := int(mcpFloat(args, "limit", 20))
		out, _ := json.MarshalIndent(s.manager.ListBatches(limit), "", "  ")
		return mcpToolOK(string(out)), false

	default:
		if res, handled := s.callAdvancedTool(ctx, name, args); handled {
			return res, false
		}
		return nil, true
	}
}

func mcpToolOK(text string) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

func mcpToolErr(text string) map[string]any {
	return map[string]any{
		"isError": true,
		"content": []map[string]any{{"type": "text", "text": text}},
	}
}

func mcpStr(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func mcpFloat(m map[string]any, key string, def float64) float64 {
	switch v := m[key].(type) {
	case float64:
		if v > 0 {
			return v
		}
	case int:
		if v > 0 {
			return float64(v)
		}
	}
	return def
}

func mcpBool(m map[string]any, key string) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}
	return false
}
