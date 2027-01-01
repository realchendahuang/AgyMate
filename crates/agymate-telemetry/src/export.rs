//! CSV export (UTF-8 BOM + formula injection protection), Markdown conversation export
//! (`digest` / `full` / `handoff` + redaction), and multi-session ZIP bundle export.

use crate::detail::{
    clean_export_body, compute_speed_metrics, find_conversation_db, parse_conversation_steps,
    parse_gen_metadata_rows, truncate_chars,
};
use crate::pricing::{
    PricingResolver, compute_call_cost_with_pricing, load_active_pricing_overrides_with_gen,
};
use crate::store::{TelemetryStore, UUID_RE, open_read_only_sqlite};
use crate::types::{
    CheckpointDetail, ConversationDetail, ConversationExport, ExportOptions, TelemetryReport,
    TurnTool,
};
use agymate_core::redact::redact_text;
use agymate_instances::Instance;
use anyhow::{Result, bail};
use chrono::{DateTime, Local, Utc};
use regex::Regex;
use std::collections::{HashMap, HashSet};
use std::fmt::Write as FmtWrite;
use std::io::{Cursor, Write};
use std::path::Path;
use std::sync::LazyLock;
use zip::write::SimpleFileOptions;
use zip::{CompressionMethod, ZipWriter};

static EXTRA_OAUTH_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r"\b1//[0-9A-Za-z_\-]{20,}\b").unwrap());
static EXTRA_AGY_TOKEN_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r#"(?i)(X-AgyMate-Token\s*[:=]\s*["']?)[A-Fa-f0-9]{32,}"#).unwrap());
static EXTRA_SECRET_PREF_RE: LazyLock<Regex> = LazyLock::new(|| {
    Regex::new(r"\b(?:github_pat_[A-Za-z0-9_]{20,}|xox[baprs]-[A-Za-z0-9\-]{16,}|AKIA[0-9A-Z]{16})\b")
        .unwrap()
});
static EXTRA_UNIX_USER_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r#"(/(?:Users|home)/)([^/\s"'`]+)"#).unwrap());
static EXTRA_WIN_USER_RE: LazyLock<Regex> =
    LazyLock::new(|| Regex::new(r#"(?i)([A-Z]:\\Users\\)([^\\\s"'`]+)"#).unwrap());

/// Escapes cells beginning with spreadsheet formula characters (`=`, `+`, `-`, `@`, `\t`, `\r`).
pub fn csv_safe_cell(s: &str) -> String {
    if let Some(first) = s.bytes().next()
        && matches!(first, b'=' | b'+' | b'-' | b'@' | b'\t' | b'\r')
    {
        return format!("'{s}");
    }
    s.to_string()
}

fn write_csv_row(buf: &mut Vec<u8>, cols: &[&str]) {
    for (i, col) in cols.iter().enumerate() {
        if i > 0 {
            buf.push(b',');
        }
        let needs_quote = col.contains([',', '"', '\n', '\r']);
        if needs_quote {
            buf.push(b'"');
            for b in col.as_bytes() {
                if *b == b'"' {
                    buf.extend_from_slice(b"\"\"");
                } else {
                    buf.push(*b);
                }
            }
            buf.push(b'"');
        } else {
            buf.extend_from_slice(col.as_bytes());
        }
    }
    buf.push(b'\n');
}

/// Renders the telemetry project/model breakdown & recent calls as a UTF-8 BOM CSV
/// with spreadsheet formula injection escaping.
pub fn export_csv(rep: &TelemetryReport) -> Vec<u8> {
    let mut buf = Vec::with_capacity(4096);
    buf.extend_from_slice(&[0xEF, 0xBB, 0xBF]);
    write_csv_row(
        &mut buf,
        &[
            "Type",
            "Name/Time",
            "Instance",
            "Calls",
            "InputTokens",
            "CacheTokens",
            "OutputTokens",
            "TotalUSD",
        ],
    );
    let inst_safe = csv_safe_cell(&rep.instance);
    for ws in &rep.by_workspace {
        let name = csv_safe_cell(&ws.name);
        let calls = ws.calls.to_string();
        let inp = ws.input_tokens.to_string();
        let cache = ws.cache_tokens.to_string();
        let out = ws.output_tokens.to_string();
        let usd = format!("{:.4}", ws.total_usd);
        write_csv_row(
            &mut buf,
            &["Workspace", &name, &inst_safe, &calls, &inp, &cache, &out, &usd],
        );
    }
    for m in &rep.by_model {
        let name = csv_safe_cell(&m.model_name);
        let calls = m.calls.to_string();
        let inp = m.input_tokens.to_string();
        let cache = m.cache_tokens.to_string();
        let out = m.output_tokens.to_string();
        let usd = format!("{:.4}", m.total_usd);
        write_csv_row(
            &mut buf,
            &["Model", &name, &inst_safe, &calls, &inp, &cache, &out, &usd],
        );
    }
    for rc in &rep.recent_calls {
        let label = csv_safe_cell(format!("{} {}", rc.time_str, rc.title).trim());
        let inst = csv_safe_cell(&rc.instance_id);
        let inp = rc.input_tokens.to_string();
        let cache = rc.cache_tokens.to_string();
        let out = rc.output_tokens.to_string();
        let usd = format!("{:.4}", rc.usd);
        write_csv_row(&mut buf, &["Call", &label, &inst, "1", &inp, &cache, &out, &usd]);
    }
    buf
}

/// Applies `agymate_core::redact::redact_text` plus additional export-specific redaction
/// (user home paths, `X-AgyMate-Token`, refresh tokens, AWS/Slack/GitHub PATs).
pub fn redact_export_text(s: &str) -> String {
    if s.is_empty() {
        return String::new();
    }
    let mut out = redact_text(s);
    out = EXTRA_UNIX_USER_RE.replace_all(&out, "${1}<user>").into_owned();
    out = EXTRA_WIN_USER_RE.replace_all(&out, "${1}<user>").into_owned();
    out = EXTRA_AGY_TOKEN_RE
        .replace_all(&out, "${1}[REDACTED]")
        .into_owned();
    out = EXTRA_OAUTH_RE
        .replace_all(&out, "[REDACTED_OAUTH_TOKEN]")
        .into_owned();
    out = EXTRA_SECRET_PREF_RE
        .replace_all(&out, "[REDACTED_SECRET]")
        .into_owned();
    out
}

/// Validates export mode, defaulting to `"digest"`.
pub fn normalize_export_mode(mode: &str) -> &'static str {
    match mode.trim().to_ascii_lowercase().as_str() {
        "full" => "full",
        "handoff" => "handoff",
        _ => "digest",
    }
}

struct ExportTurnRecord {
    turn: usize,
    time_str: String,
    model_name: String,
    user_text: String,
    agent_text: String,
    tools: Vec<TurnTool>,
    prompt: i64,
    cache_pct: f64,
    cost_usd: f64,
    compacted: bool,
    spike: bool,
    cache_bust: bool,
    bust_reason: String,
}

impl TelemetryStore {
    /// Renders a local conversation transcript as clean Markdown (`digest` / `full`)
    /// or a structured session handoff prompt (`handoff`), with optional privacy redaction.
    pub fn export_conversation(
        &self,
        instances: &[Instance],
        instance_filter: &str,
        cascade_id: &str,
        pricing_mode: &str,
        opts: &ExportOptions,
    ) -> Result<ConversationExport> {
        let cascade_id = cascade_id.trim();
        if cascade_id.is_empty() {
            bail!("missing cascadeId");
        }
        if !UUID_RE.is_match(cascade_id) {
            bail!("invalid cascadeId");
        }
        let mode = normalize_export_mode(&opts.mode);
        let lang = if opts.lang.trim().eq_ignore_ascii_case("zh") {
            "zh"
        } else {
            "en"
        };
        let pricing_mode = if pricing_mode.trim().is_empty() {
            "std"
        } else {
            pricing_mode.trim()
        };
        let max_handoff_turns = if opts.max_turns == 0 {
            6
        } else {
            opts.max_turns
        };

        let mut detail = self.conversation_detail(instances, instance_filter, cascade_id, pricing_mode);
        let found_db = find_conversation_db(instances, instance_filter, cascade_id);
        if detail.instance_id.is_empty()
            && let Some((_, ref resolved_inst)) = found_db
        {
            detail.instance_id = resolved_inst.clone();
        }

        let mut records: Vec<ExportTurnRecord> = Vec::new();
        let mut checkpoints: Vec<CheckpointDetail> = Vec::new();
        let mut restored = detail.restored;

        if let Some((ref db_path, _)) = found_db {
            let (recs, cks) = self.read_full_export_turns(db_path, &detail, pricing_mode);
            records = recs;
            checkpoints = cks;
        }
        if records.is_empty() && !detail.restored_chunks.is_empty() {
            restored = true;
            for (i, ch) in detail.restored_chunks.iter().enumerate() {
                records.push(ExportTurnRecord {
                    turn: i + 1,
                    time_str: String::new(),
                    model_name: String::new(),
                    user_text: clean_export_body(&ch.user),
                    agent_text: clean_export_body(&ch.agent),
                    tools: Vec::new(),
                    prompt: 0,
                    cache_pct: 0.0,
                    cost_usd: 0.0,
                    compacted: false,
                    spike: false,
                    cache_bust: false,
                    bust_reason: String::new(),
                });
            }
        }
        if records.is_empty() && !detail.turns.is_empty() {
            for td in &detail.turns {
                records.push(ExportTurnRecord {
                    turn: td.turn,
                    time_str: td.time_str.clone(),
                    model_name: td.model_name.clone(),
                    user_text: td.user_snippet.clone(),
                    agent_text: td.agent_snippet.clone(),
                    tools: td.tools.clone(),
                    prompt: td.prompt_tokens,
                    cache_pct: td.cache_hit_pct,
                    cost_usd: td.cost_usd,
                    compacted: td.compacted,
                    spike: td.spike,
                    cache_bust: td.cache_bust,
                    bust_reason: td.cache_bust_reason.clone(),
                });
            }
        }
        if checkpoints.is_empty() {
            checkpoints = detail.checkpoints.clone();
        }
        if records.is_empty() && detail.title.is_empty() {
            bail!("conversation {cascade_id} not found");
        }

        let title = {
            let t = detail.title.trim();
            if t.is_empty() {
                cascade_id.chars().take(12).collect::<String>()
            } else {
                t.to_string()
            }
        };

        let mut md = match mode {
            "handoff" => render_handoff_markdown(
                &detail,
                &title,
                &records,
                &checkpoints,
                max_handoff_turns,
                lang,
                restored,
            ),
            "full" => {
                render_transcript_markdown(&detail, &title, &records, &checkpoints, true, lang, restored)
            }
            _ => render_transcript_markdown(
                &detail,
                &title,
                &records,
                &checkpoints,
                false,
                lang,
                restored,
            ),
        };

        let mut out_title = title;
        let mut out_ws = detail.workspace.clone();
        if opts.redact {
            md = redact_export_text(&md);
            out_title = redact_export_text(&out_title);
            out_ws = redact_export_text(&out_ws);
        }

        let mut slug = slugify_filename(&out_title);
        if slug.is_empty() {
            slug = slugify_filename(cascade_id);
        }
        let filename = format!("agymate-{mode}-{slug}.md");

        Ok(ConversationExport {
            cascade_id: cascade_id.to_string(),
            instance_id: detail.instance_id,
            title: out_title,
            workspace: out_ws,
            mode: mode.to_string(),
            redacted: opts.redact,
            restored,
            filename,
            markdown: md,
        })
    }

    /// Exports multiple conversations into a single deflated ZIP archive containing each
    /// conversation's Markdown file plus an `INDEX.md` manifest.
    pub fn export_sessions_zip(
        &self,
        instances: &[Instance],
        cascade_ids: &[String],
        instance_filter: &str,
        pricing_mode: &str,
        opts: &ExportOptions,
    ) -> Result<Vec<u8>> {
        if cascade_ids.is_empty() {
            bail!("no cascadeIds provided for ZIP export");
        }
        let mut cursor = Cursor::new(Vec::new());
        let mut zip = ZipWriter::new(&mut cursor);
        let file_opts = SimpleFileOptions::default().compression_method(CompressionMethod::Deflated);

        let mut used_names: HashSet<String> = HashSet::new();
        let mut index_lines = vec!["# AgyMate Sessions Export\n".to_string()];
        let mut exported_count = 0usize;

        for cid in cascade_ids {
            let Ok(exp) = self.export_conversation(instances, instance_filter, cid, pricing_mode, opts)
            else {
                continue;
            };
            let mut fname = exp.filename.clone();
            if !used_names.insert(fname.clone()) {
                let stem = fname.trim_end_matches(".md").to_string();
                let mut n = 2usize;
                loop {
                    let cand = format!("{stem}-{n}.md");
                    if used_names.insert(cand.clone()) {
                        fname = cand;
                        break;
                    }
                    n += 1;
                }
            }
            zip.start_file(&fname, file_opts)?;
            zip.write_all(exp.markdown.as_bytes())?;
            index_lines.push(format!("- [{}]({}) (`{}`)", exp.title, fname, exp.cascade_id));
            exported_count += 1;
        }

        if exported_count == 0 {
            bail!("none of the requested conversations could be exported");
        }

        zip.start_file("INDEX.md", file_opts)?;
        zip.write_all(index_lines.join("\n").as_bytes())?;
        zip.finish()?;
        Ok(cursor.into_inner())
    }

    fn read_full_export_turns(
        &self,
        db_path: &Path,
        detail: &ConversationDetail,
        pricing_mode: &str,
    ) -> (Vec<ExportTurnRecord>, Vec<CheckpointDetail>) {
        let (enum_overrides, rules, pricing_gen) = load_active_pricing_overrides_with_gen();
        let mut pr = PricingResolver::from_rules(rules, pricing_gen);

        let Ok(conn) = open_read_only_sqlite(db_path) else {
            return (Vec::new(), Vec::new());
        };
        let (parsed_steps, _) = parse_conversation_steps(&conn, true);
        let (gen_rows, _) = parse_gen_metadata_rows(
            &conn,
            &parsed_steps.ts_by_step,
            self.label_fn.as_ref(),
            &enum_overrides,
        );

        let turn_meta_by_gen: HashMap<i32, &crate::types::TurnDetail> = detail
            .turns
            .iter()
            .map(|td| (td.gen_index, td))
            .collect();

        let mut records = Vec::with_capacity(gen_rows.len());
        let mut prev_prompt = 0i64;
        for gr in gen_rows {
            let prompt = gr.inp + gr.cache;
            let compacted = prev_prompt > 0
                && prev_prompt - prompt > 5000
                && (prompt as f64) <= (prev_prompt as f64) * 0.75;
            prev_prompt = prompt;
            let sm = compute_speed_metrics(
                gr.inp,
                gr.cache,
                gr.out,
                gr.resp,
                gr.ttft_ms,
                gr.stream_ms,
            );
            let p = pr.pricing_for_model(&gr.model_name, &gr.mid);
            let cc = compute_call_cost_with_pricing(
                p,
                gr.inp,
                gr.cache,
                gr.out,
                gr.think,
                gr.resp,
                pricing_mode,
            );

            let time_str = if gr.ts > 0 {
                DateTime::<Utc>::from_timestamp(gr.ts, 0)
                    .map(|dt| {
                        dt.with_timezone(&Local)
                            .format("%Y-%m-%d %H:%M:%S")
                            .to_string()
                    })
                    .unwrap_or_default()
            } else {
                String::new()
            };

            let mut rec = ExportTurnRecord {
                turn: records.len() + 1,
                time_str,
                model_name: gr.model_name,
                user_text: parsed_steps
                    .user_by_gen
                    .get(&gr.gidx)
                    .cloned()
                    .unwrap_or_default(),
                agent_text: parsed_steps
                    .agent_by_gen
                    .get(&gr.gidx)
                    .cloned()
                    .unwrap_or_default(),
                tools: parsed_steps
                    .tools_by_gen
                    .get(&gr.gidx)
                    .cloned()
                    .unwrap_or_default(),
                prompt,
                cache_pct: sm.cache_pct,
                cost_usd: cc.total_usd,
                compacted,
                spike: false,
                cache_bust: false,
                bust_reason: String::new(),
            };
            if let Some(td) = turn_meta_by_gen.get(&gr.gidx) {
                rec.spike = td.spike;
                rec.cache_bust = td.cache_bust;
                rec.bust_reason = td.cache_bust_reason.clone();
            }
            records.push(rec);
        }
        (records, parsed_steps.checkpoints)
    }
}

fn render_transcript_markdown(
    detail: &ConversationDetail,
    title: &str,
    records: &[ExportTurnRecord],
    checkpoints: &[CheckpointDetail],
    full: bool,
    lang: &str,
    restored: bool,
) -> String {
    let zh = lang == "zh";
    let mut b = String::with_capacity(2048);

    let _ = writeln!(b, "# {title}\n");
    if zh {
        let _ = writeln!(b, "- **会话 ID**：`{}`", detail.cascade_id);
        if !detail.workspace.is_empty() {
            let _ = writeln!(b, "- **工作区**：`{}`", detail.workspace);
        }
        if !detail.model_name.is_empty() {
            let _ = writeln!(b, "- **主力模型**：`{}`", detail.model_name);
        }
        if detail.total_input_tokens + detail.total_cache_tokens + detail.total_output_tokens > 0 {
            let _ = writeln!(
                b,
                "- **Token 与成本**：输入 {} · 缓存 {} (命中 {:.1}%) · 输出 {} · 等效费用 ${:.4}",
                format_compact_int(detail.total_input_tokens),
                format_compact_int(detail.total_cache_tokens),
                detail.cache_hit_pct,
                format_compact_int(detail.total_output_tokens),
                detail.total_usd
            );
        }
        if let Some(ref fs) = detail.forensics {
            let _ = writeln!(
                b,
                "- **上下文健康**：`{}`（膨胀拐点 {} 次 · 缓存断崖 {} 次 · 估算浪费 ${:.4}）",
                fs.health_grade, fs.spike_count, fs.cache_bust_count, fs.estimated_wasted_usd
            );
        }
        if restored {
            b.push_str("- **说明**：原始对话库已清理，以下内容由本地 FTS 索引只读还原。\n");
        }
    } else {
        let _ = writeln!(b, "- **Session ID**: `{}`", detail.cascade_id);
        if !detail.workspace.is_empty() {
            let _ = writeln!(b, "- **Workspace**: `{}`", detail.workspace);
        }
        if !detail.model_name.is_empty() {
            let _ = writeln!(b, "- **Primary Model**: `{}`", detail.model_name);
        }
        if detail.total_input_tokens + detail.total_cache_tokens + detail.total_output_tokens > 0 {
            let _ = writeln!(
                b,
                "- **Usage & Cost**: Input {} · Cache {} ({:.1}% hit) · Output {} · Est. ${:.4}",
                format_compact_int(detail.total_input_tokens),
                format_compact_int(detail.total_cache_tokens),
                detail.cache_hit_pct,
                format_compact_int(detail.total_output_tokens),
                detail.total_usd
            );
        }
        if let Some(ref fs) = detail.forensics {
            let _ = writeln!(
                b,
                "- **Context Health**: `{}` ({} spikes · {} cache busts · est. ${:.4} wasted)",
                fs.health_grade, fs.spike_count, fs.cache_bust_count, fs.estimated_wasted_usd
            );
        }
        if restored {
            b.push_str("- **Note**: Original transcript DB was pruned; restored read-only from local FTS index.\n");
        }
    }
    b.push('\n');

    let valid_checkpoints: Vec<&CheckpointDetail> = checkpoints
        .iter()
        .filter(|ck| !ck.intent.trim().is_empty())
        .collect();
    if !valid_checkpoints.is_empty() {
        b.push_str(if zh {
            "## 关键检查点\n\n"
        } else {
            "## Checkpoints\n\n"
        });
        for ck in valid_checkpoints {
            let _ = writeln!(
                b,
                "- **#{}**: {}",
                ck.index,
                truncate_chars(ck.intent.trim(), 240)
            );
        }
        b.push('\n');
    }

    b.push_str(match (zh, full) {
        (true, true) => "## 完整对话记录\n\n",
        (true, false) => "## 精简决策记录\n\n",
        (false, true) => "## Full Transcript\n\n",
        (false, false) => "## Decision Digest\n\n",
    });

    for r in records {
        let user_txt = r.user_text.trim();
        let agent_txt = r.agent_text.trim();
        if !full
            && user_txt.is_empty()
            && agent_txt.is_empty()
            && !r.compacted
            && !r.spike
            && !r.cache_bust
        {
            continue;
        }

        let mut header_meta = Vec::new();
        if !r.time_str.is_empty() {
            header_meta.push(r.time_str.clone());
        }
        if !r.model_name.is_empty() {
            header_meta.push(r.model_name.clone());
        }
        if full && r.prompt > 0 {
            header_meta.push(format!(
                "ctx {} · cache {:.0}% · ${:.4}",
                format_compact_int(r.prompt),
                r.cache_pct,
                r.cost_usd
            ));
        }
        if r.compacted {
            header_meta.push("compacted".to_string());
        }
        if r.spike {
            header_meta.push("spike".to_string());
        }
        if r.cache_bust && r.bust_reason != "compaction" {
            header_meta.push(format!("cache-bust:{}", r.bust_reason));
        }

        if header_meta.is_empty() {
            let _ = writeln!(b, "### Turn {}\n", r.turn);
        } else {
            let _ = writeln!(b, "### Turn {} ({})\n", r.turn, header_meta.join(" · "));
        }

        if !user_txt.is_empty() {
            let body = if full {
                user_txt.to_string()
            } else {
                truncate_chars(user_txt, 600)
            };
            if zh {
                let _ = writeln!(b, "**用户**：\n\n{body}\n");
            } else {
                let _ = writeln!(b, "**User**:\n\n{body}\n");
            }
        }

        if !r.tools.is_empty() {
            if full {
                b.push_str(if zh { "**工具调用**：\n" } else { "**Tool Calls**:\n" });
                for tl in &r.tools {
                    if !tl.summary.is_empty() {
                        let _ = writeln!(
                            b,
                            "- `{}` — {} ({} tok)",
                            tl.name,
                            tl.summary,
                            format_compact_int(tl.tokens)
                        );
                    } else {
                        let _ = writeln!(
                            b,
                            "- `{}` ({} tok)",
                            tl.name,
                            format_compact_int(tl.tokens)
                        );
                    }
                }
                b.push('\n');
            } else {
                let summary_tools = summarize_turn_tool_list(&r.tools, 4);
                if !summary_tools.is_empty() {
                    if zh {
                        let _ = writeln!(b, "_操作：{summary_tools}_\n");
                    } else {
                        let _ = writeln!(b, "_Actions: {summary_tools}_\n");
                    }
                }
            }
        }

        if !agent_txt.is_empty() {
            let body = if full {
                agent_txt.to_string()
            } else {
                truncate_chars(agent_txt, 900)
            };
            if zh {
                let _ = writeln!(b, "**助手**：\n\n{body}\n");
            } else {
                let _ = writeln!(b, "**Assistant**:\n\n{body}\n");
            }
        }
    }

    b.push_str("---\n_Exported locally by AgyMate (read-only SQLite)._\n");
    b
}

fn render_handoff_markdown(
    detail: &ConversationDetail,
    title: &str,
    records: &[ExportTurnRecord],
    checkpoints: &[CheckpointDetail],
    max_recent: usize,
    lang: &str,
    restored: bool,
) -> String {
    let zh = lang == "zh";
    let mut b = String::with_capacity(2048);

    if zh {
        let _ = writeln!(b, "# 会话交接简报：{title}\n");
        b.push_str("请先阅读以下前序会话上下文，然后继续未完成的工作。\n\n");
        if !detail.workspace.is_empty() {
            let _ = writeln!(b, "- **工作区**：`{}`", detail.workspace);
        }
        let _ = writeln!(b, "- **原会话 ID**：`{}`", detail.cascade_id);
        if !detail.model_name.is_empty() {
            let _ = writeln!(b, "- **前序模型**：`{}`", detail.model_name);
        }
        if restored {
            b.push_str("- **数据来源**：由本地 FTS 索引还原\n");
        }
    } else {
        let _ = writeln!(b, "# Session Handoff: {title}\n");
        b.push_str("Please read the prior session context below and continue from where the previous session left off.\n\n");
        if !detail.workspace.is_empty() {
            let _ = writeln!(b, "- **Workspace**: `{}`", detail.workspace);
        }
        let _ = writeln!(b, "- **Original Session**: `{}`", detail.cascade_id);
        if !detail.model_name.is_empty() {
            let _ = writeln!(b, "- **Previous Model**: `{}`", detail.model_name);
        }
        if restored {
            b.push_str("- **Source**: Restored from local FTS index\n");
        }
    }
    b.push('\n');

    if let Some(first_goal) = records
        .iter()
        .find_map(|r| {
            let u = r.user_text.trim();
            if u.is_empty() {
                None
            } else {
                Some(truncate_chars(u, 600))
            }
        })
    {
        b.push_str(if zh { "## 原始目标\n\n" } else { "## Original Goal\n\n" });
        let _ = writeln!(b, "{first_goal}\n");
    }

    let valid_checkpoints: Vec<&CheckpointDetail> = checkpoints
        .iter()
        .filter(|ck| !ck.intent.trim().is_empty())
        .collect();
    if !valid_checkpoints.is_empty() {
        b.push_str(if zh {
            "## 已完成里程碑（Checkpoints）\n\n"
        } else {
            "## Completed Milestones (Checkpoints)\n\n"
        });
        let start = valid_checkpoints.len().saturating_sub(6);
        for ck in &valid_checkpoints[start..] {
            let _ = writeln!(b, "- {}", truncate_chars(ck.intent.trim(), 220));
        }
        b.push('\n');
    }

    let mut file_set = HashSet::new();
    let mut touched = Vec::new();
    for r in records {
        for tl in &r.tools {
            let sum = tl.summary.trim();
            if sum.is_empty() {
                continue;
            }
            let key = format!("{}:{sum}", tl.name);
            if file_set.insert(key) {
                touched.push(format!("`{sum}` ({})", tl.name));
            }
        }
    }
    if !touched.is_empty() {
        let start = touched.len().saturating_sub(12);
        b.push_str(if zh {
            "## 最近涉及文件与操作\n\n"
        } else {
            "## Recent Files & Tool Actions\n\n"
        });
        for item in &touched[start..] {
            let _ = writeln!(b, "- {item}");
        }
        b.push('\n');
    }

    let meaningful: Vec<&ExportTurnRecord> = records
        .iter()
        .filter(|r| !r.user_text.trim().is_empty() || !r.agent_text.trim().is_empty())
        .collect();
    if !meaningful.is_empty() {
        let start = meaningful.len().saturating_sub(max_recent);
        b.push_str(if zh {
            "## 最近进展摘要\n\n"
        } else {
            "## Recent Progress\n\n"
        });
        for r in &meaningful[start..] {
            let u = r.user_text.trim();
            if !u.is_empty() {
                let compact = u.split_whitespace().collect::<Vec<_>>().join(" ");
                let line = truncate_chars(&compact, 320);
                if zh {
                    let _ = writeln!(b, "- **用户 (Turn {})**：{line}", r.turn);
                } else {
                    let _ = writeln!(b, "- **User (Turn {})**: {line}", r.turn);
                }
            }
            let a = r.agent_text.trim();
            if !a.is_empty() {
                let compact = a.split_whitespace().collect::<Vec<_>>().join(" ");
                let line = truncate_chars(&compact, 420);
                if zh {
                    let _ = writeln!(b, "- **助手 (Turn {})**：{line}", r.turn);
                } else {
                    let _ = writeln!(b, "- **Assistant (Turn {})**: {line}", r.turn);
                }
            }
        }
        b.push('\n');
    }

    if zh {
        b.push_str("## 交接指令\n\n请先确认当前工作区文件状态与上述进展，接着直接推进下一步，无需重复已完成的工作。\n");
    } else {
        b.push_str("## Next Step\n\nVerify the current workspace state against the progress above and continue directly without redoing completed work.\n");
    }
    b
}

fn summarize_turn_tool_list(tools: &[TurnTool], limit: usize) -> String {
    let mut counts: HashMap<&str, usize> = HashMap::new();
    let mut names: Vec<&str> = Vec::new();
    for tl in tools {
        let entry = counts.entry(tl.name.as_str()).or_insert(0);
        if *entry == 0 {
            names.push(tl.name.as_str());
        }
        *entry += 1;
    }
    names.sort_by(|a, b| counts[b].cmp(&counts[a]).then_with(|| a.cmp(b)));
    names.truncate(limit);
    names
        .into_iter()
        .map(|n| {
            let c = counts[n];
            if c > 1 {
                format!("{n} ×{c}")
            } else {
                n.to_string()
            }
        })
        .collect::<Vec<_>>()
        .join(", ")
}

fn format_compact_int(n: i64) -> String {
    if n >= 1_000_000 {
        format!("{:.2}M", (n as f64) / 1_000_000.0)
    } else if n >= 1_000 {
        format!("{:.1}K", (n as f64) / 1_000.0)
    } else {
        n.to_string()
    }
}

fn slugify_filename(s: &str) -> String {
    let lower = s.trim().to_ascii_lowercase();
    let mut out = String::new();
    let mut prev_dash = false;
    for ch in lower.chars() {
        if ch.is_ascii_lowercase() || ch.is_ascii_digit() {
            out.push(ch);
            prev_dash = false;
        } else if !prev_dash && !out.is_empty() {
            out.push('-');
            prev_dash = true;
        }
        if out.len() >= 36 {
            break;
        }
    }
    out.trim_matches('-').to_string()
}
