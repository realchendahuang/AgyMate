package dock

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

func advancedMCPTools() []map[string]any {
	return []map[string]any{
		{
			"name":        "chat",
			"description": "轻量 Gemini.app 对话并读回助手回复。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"prompt":      map[string]any{"type": "string", "description": "提示词"},
					"dir":         map[string]any{"type": "string", "description": "可选项目目录"},
					"model":       map[string]any{"type": "string", "description": "模型名"},
					"tool":        map[string]any{"type": "string", "description": "工具名"},
					"attachments": map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"timeout_min": map[string]any{"type": "number", "default": 15},
				},
				"required": []string{"prompt"},
			},
		},
		{
			"name":        "media",
			"description": "原生 Gemini.app 媒体生成并下载产物。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"kind":        map[string]any{"type": "string", "enum": []string{"image", "video", "music"}},
					"prompt":      map[string]any{"type": "string"},
					"out_dir":     map[string]any{"type": "string"},
					"dir":         map[string]any{"type": "string"},
					"model":       map[string]any{"type": "string"},
					"tool":        map[string]any{"type": "string"},
					"timeout_min": map[string]any{"type": "number", "default": 15},
				},
				"required": []string{"kind", "prompt"},
			},
		},
		{
			"name":        "research",
			"description": "原生多主题 Deep Research，等待完成后返回报告与 INDEX。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"topics":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
					"out_dir":     map[string]any{"type": "string"},
					"dir":         map[string]any{"type": "string"},
					"concurrency": map[string]any{"type": "number", "default": 4},
					"timeout_min": map[string]any{"type": "number", "default": 30},
				},
				"required": []string{"topics"},
			},
		},
		{
			"name":        "gc",
			"description": "清理原生 Dock 旧任务/batch/日志。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"max_age_hours": map[string]any{"type": "number", "default": 72},
					"keep":          map[string]any{"type": "number", "default": 50},
					"dry_run":       map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			"name":        "swarm_run",
			"description": "执行原生 DAG swarm plan。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"plan":    map[string]any{"type": "object", "description": "swarm plan"},
					"run_id":  map[string]any{"type": "string"},
					"dry_run": map[string]any{"type": "boolean", "default": false},
					"resume":  map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"plan"},
			},
		},
		{
			"name":        "swarm_status",
			"description": "读取 swarm run 状态。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_root": map[string]any{"type": "string"},
					"run_id":       map[string]any{"type": "string"},
				},
				"required": []string{"project_root", "run_id"},
			},
		},
		{
			"name":        "swarm_merge",
			"description": "按拓扑顺序合并 swarm worktree 分支。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"project_root": map[string]any{"type": "string"},
					"run_id":       map[string]any{"type": "string"},
					"verify_cmd":   map[string]any{"type": "string"},
					"dry_run":      map[string]any{"type": "boolean", "default": false},
					"cleanup":      map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"project_root", "run_id"},
			},
		},
		{
			"name":        "guardian_approve",
			"description": "立即清扫 Gemini.app 待确认卡片。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"scope":   map[string]any{"type": "string", "enum": []string{"all", "managed"}},
					"dry_run": map[string]any{"type": "boolean", "default": false},
				},
			},
		},
		{
			"name":        "nightshift_run",
			"description": "执行一个原生 Nightshift 配方。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"recipe":  map[string]any{"type": "string"},
					"dir":     map[string]any{"type": "string"},
					"dry_run": map[string]any{"type": "boolean", "default": false},
				},
				"required": []string{"recipe"},
			},
		},
		{
			"name":        "list",
			"description": "列出 Gemini.app 工具/模型/Notebook/Gems/素材库/定时任务。",
			"inputSchema": map[string]any{
				"type": "object",
				"properties": map[string]any{
					"command": map[string]any{"type": "string", "enum": []string{"tools", "models", "notebooks", "gems", "library", "scheduled"}},
				},
				"required": []string{"command"},
			},
		},
	}
}

func (s *MCPServer) callAdvancedTool(ctx context.Context, name string, args map[string]any) (map[string]any, bool) {
	switch name {
	case "chat":
		res := s.engine.RunChat(ctx, ChatOptions{
			Dir: mcpStr(args, "dir"), BriefText: mcpStr(args, "prompt"),
			Model: mcpStr(args, "model"), Tool: mcpStr(args, "tool"),
			Attachments: mcpStrings(args, "attachments"),
			TimeoutMin:  mcpFloat(args, "timeout_min", 15),
		})
		return mcpJSONResult(res, res.ExitCode != 0), true
	case "media":
		res := s.engine.RunMedia(ctx, MediaOptions{
			Kind: mcpStr(args, "kind"), Prompt: mcpStr(args, "prompt"),
			OutDir: mcpStr(args, "out_dir"), Dir: mcpStr(args, "dir"),
			Model: mcpStr(args, "model"), Tool: mcpStr(args, "tool"),
			TimeoutMin: mcpFloat(args, "timeout_min", 15),
		})
		return mcpJSONResult(res, res.ExitCode != 0), true
	case "research":
		opts := ResearchOptions{
			Topics: mcpStrings(args, "topics"), OutDir: mcpStr(args, "out_dir"),
			Dir: mcpStr(args, "dir"), Concurrency: int(mcpFloat(args, "concurrency", 4)),
			TimeoutMin:  mcpFloat(args, "timeout_min", 30),
			AllowLegacy: true,
		}
		started, err := s.manager.StartResearch(ctx, opts)
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		final, err := s.manager.WatchResearch(ctx, started.BatchID, time.Duration(opts.TimeoutMin*float64(time.Minute)))
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		return mcpJSONResult(final, false), true
	case "gc":
		res, err := s.engine.GC(GCOptions{
			MaxAgeHours: int(mcpFloat(args, "max_age_hours", 72)),
			Keep:        int(mcpFloat(args, "keep", 50)),
			DryRun:      mcpBool(args, "dry_run"),
		})
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		return mcpJSONResult(res, false), true
	case "swarm_run":
		raw, err := json.Marshal(args["plan"])
		if err != nil {
			return mcpToolErr("plan 无法序列化: " + err.Error()), true
		}
		var plan SwarmPlan
		if err := json.Unmarshal(raw, &plan); err != nil {
			return mcpToolErr("plan 解析失败: " + err.Error()), true
		}
		state, err := s.manager.RunSwarm(ctx, plan, mcpStr(args, "run_id"), mcpBool(args, "resume"), mcpBool(args, "dry_run"))
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		return mcpJSONResult(state, false), true
	case "swarm_status":
		state, err := LoadSwarmRun(mcpStr(args, "project_root"), mcpStr(args, "run_id"))
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		return mcpJSONResult(state, false), true
	case "swarm_merge":
		state, err := LoadSwarmRun(mcpStr(args, "project_root"), mcpStr(args, "run_id"))
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		merged, err := MergeSwarmRun(ctx, state, mcpBool(args, "dry_run"), mcpStr(args, "verify_cmd"), mcpBool(args, "cleanup"))
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		return mcpJSONResult(merged, false), true
	case "guardian_approve":
		data, err := s.engine.ApproveAll(ctx, mcpStr(args, "scope"), "", mcpBool(args, "dry_run"))
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		return mcpJSONResult(data, false), true
	case "nightshift_run":
		res, err := s.manager.RunNightshift(ctx, NightshiftOptions{
			Recipe: mcpStr(args, "recipe"), Dir: mcpStr(args, "dir"), DryRun: mcpBool(args, "dry_run"),
		})
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		return mcpJSONResult(res, false), true
	case "list":
		command := mcpStr(args, "command")
		helper := map[string]string{
			"tools": "list-tools", "models": "list-models", "notebooks": "list-notebooks",
			"gems": "list-gems", "library": "list-library", "scheduled": "list-scheduled",
		}[command]
		if helper == "" {
			return mcpToolErr("list.command 必须是 tools/models/notebooks/gems/library/scheduled"), true
		}
		data, err := s.engine.ListHelper(ctx, helper)
		if err != nil {
			return mcpToolErr(err.Error()), true
		}
		return mcpJSONResult(data, false), true
	}
	return nil, false
}

func mcpJSONResult(value any, isErr bool) map[string]any {
	raw, _ := json.MarshalIndent(value, "", "  ")
	if isErr {
		return mcpToolErr(string(raw))
	}
	return mcpToolOK(string(raw))
}

func mcpStrings(m map[string]any, key string) []string {
	raw, ok := m[key]
	if !ok {
		return nil
	}
	switch v := raw.(type) {
	case []string:
		return v
	case []any:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out
	case string:
		return []string{v}
	}
	return nil
}

var _ = fmt.Sprintf
