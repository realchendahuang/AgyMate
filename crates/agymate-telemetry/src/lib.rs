//! Strictly read-only SQLite WAL telemetry engine, zero-copy Protobuf wire parser,
//! token pricing + hot overrides, cross-instance FTS5 search, conversation forensics,
//! CSV/Markdown/ZIP export, Gemini CLI scanner, and isolated Brain/Conversations cache GC.

pub mod cache_gc;
pub mod detail;
pub mod export;
pub mod gemini_cli;
pub mod pricing;
pub mod protobuf;
pub mod search;
pub mod store;
pub mod types;

pub use export::{csv_safe_cell, export_csv, normalize_export_mode, redact_export_text};
pub use gemini_cli::normalize_source;
pub use pricing::{
    CompiledPricingRule, PricingResolver, compute_call_cost, compute_call_cost_and_savings,
    compute_call_cost_with_pricing, estimate_cache_bust_waste_usd,
    load_active_pricing_overrides, load_active_pricing_overrides_with_gen, pricing_for_model,
    pricing_for_model_with_rules, rates_for_mode, resolve_model_name,
    resolve_model_name_with_enums,
};
pub use protobuf::{
    DecodedGenMetadata, DecodedStepMetadata, DecodedStepPayload, MODEL_ENUM_NAMES,
    ProtoUsageFields, decode_gen_metadata, decode_step_metadata, decode_step_payload,
    model_enum_name, parse_proto_duration_ms, parse_usage_proto, parse_varint, proto_first_bytes,
    proto_first_string, proto_first_varint, walk_proto_fields,
};
pub use search::{
    check_step_waiting_approval, check_step_waiting_approval_in_dirs, sanitize_fts5_query,
};
pub use store::{ModelLabelFn, Snapshot, TelemetryStore, open_read_only_sqlite};
pub use types::{
    ANTIGRAVITY_SOURCE, AccountAggregate, BurnRate, CacheItem, CacheSummary, CallRecord,
    CascadeSpeedSummary, CheckpointDetail, CleanResult, ConversationDetail, ConversationExport,
    CostComponents, EfficiencyInsight, ExportOptions, ForensicsEvent, ForensicsSummary,
    GEMINI_CLI_SOURCE, HeatmapDay, IMAGE_GEN_UNIT_COST, ImageEvent, InstAggregate, ModelAggregate,
    ModelPricing, MonthlyROI, PricingOverrideRule, PricingOverrides, RawPricingOverrideRule,
    RecentCall, RestoredChunk, SearchHit, TelemetryReport, TelemetrySummary, ToolTokenStat,
    TrendBucket, TurnDetail, TurnTool, WorkspaceAggregate,
};

#[cfg(test)]
mod tests {
    use super::*;
    use crate::protobuf::test_encode::{
        push_field_bytes, push_field_string, push_field_varint,
    };
    use agymate_instances::Instance;
    use chrono::Utc;
    use rusqlite::Connection;
    use std::collections::HashSet;
    use std::fs;
    use std::io::Cursor;
    use std::path::Path;
    use std::sync::Mutex;

    // Guard env-mutating pricing override test so parallel tests don't collide on AGYMATE_PRICING.
    static PRICING_ENV_LOCK: Mutex<()> = Mutex::new(());

    fn build_duration(secs: u64, nanos: u64) -> Vec<u8> {
        let mut b = Vec::new();
        push_field_varint(&mut b, 1, secs);
        push_field_varint(&mut b, 2, nanos);
        b
    }

    #[allow(clippy::too_many_arguments)]
    fn build_usage(
        model_enum: u64,
        inp: u64,
        out: u64,
        cache: u64,
        bot_id: &str,
        ts: u64,
        thinking: u64,
        resp: u64,
    ) -> Vec<u8> {
        let mut b = Vec::new();
        push_field_varint(&mut b, 1, model_enum);
        push_field_varint(&mut b, 2, inp);
        push_field_varint(&mut b, 3, out);
        push_field_varint(&mut b, 5, cache);
        if !bot_id.is_empty() {
            push_field_string(&mut b, 7, bot_id);
        }
        if ts > 0 {
            push_field_varint(&mut b, 8, ts);
        }
        if thinking > 0 {
            push_field_varint(&mut b, 9, thinking);
        }
        if resp > 0 {
            push_field_varint(&mut b, 10, resp);
        }
        b
    }

    fn build_gen_blob(
        model_enum: u64,
        usage: &[u8],
        ttft_ms: u64,
        stream_ms: u64,
        model_id: &str,
        last_step_idx: Option<i32>,
        model_name: &str,
    ) -> Vec<u8> {
        let mut inner = Vec::new();
        if model_enum > 0 {
            push_field_varint(&mut inner, 3, model_enum);
        }
        push_field_bytes(&mut inner, 4, usage);
        if ttft_ms > 0 {
            let d = build_duration(ttft_ms / 1000, (ttft_ms % 1000) * 1_000_000);
            push_field_bytes(&mut inner, 11, &d);
        }
        if stream_ms > 0 {
            let d = build_duration(stream_ms / 1000, (stream_ms % 1000) * 1_000_000);
            push_field_bytes(&mut inner, 12, &d);
        }
        if !model_id.is_empty() {
            push_field_string(&mut inner, 19, model_id);
        }
        if let Some(lsi) = last_step_idx {
            let mut kv = Vec::new();
            push_field_string(&mut kv, 1, "last_step_index");
            push_field_string(&mut kv, 2, &lsi.to_string());
            push_field_bytes(&mut inner, 20, &kv);
        }
        if !model_name.is_empty() {
            push_field_string(&mut inner, 21, model_name);
        }
        let mut outer = Vec::new();
        push_field_bytes(&mut outer, 1, &inner);
        outer
    }

    fn build_step_metadata(
        ts: u64,
        tool_name: Option<&str>,
        tool_args: Option<&str>,
        gen_index: Option<u64>,
        tool_tokens: Option<u64>,
    ) -> Vec<u8> {
        let mut meta = Vec::new();
        let mut b1 = Vec::new();
        push_field_varint(&mut b1, 1, ts);
        push_field_bytes(&mut meta, 1, &b1);
        if let Some(tn) = tool_name {
            let mut b4 = Vec::new();
            push_field_string(&mut b4, 2, tn);
            if let Some(args) = tool_args {
                push_field_string(&mut b4, 3, args);
            }
            push_field_bytes(&mut meta, 4, &b4);
        }
        if let Some(gi) = gen_index {
            let mut b20 = Vec::new();
            push_field_varint(&mut b20, 3, gi);
            push_field_bytes(&mut meta, 20, &b20);
        }
        if let Some(tt) = tool_tokens {
            push_field_varint(&mut meta, 23, tt);
        }
        meta
    }

    fn build_user_payload(text: &str) -> Vec<u8> {
        let mut inner = Vec::new();
        push_field_string(&mut inner, 2, text);
        let mut outer = Vec::new();
        push_field_bytes(&mut outer, 19, &inner);
        outer
    }

    fn build_planner_payload(text: &str) -> Vec<u8> {
        let mut inner = Vec::new();
        push_field_string(&mut inner, 1, text);
        let mut outer = Vec::new();
        push_field_bytes(&mut outer, 20, &inner);
        outer
    }

    fn build_checkpoint_payload(index: u64, start: u64, end: u64, intent: &str) -> Vec<u8> {
        let mut inner = Vec::new();
        push_field_varint(&mut inner, 1, index);
        push_field_string(&mut inner, 4, intent);
        push_field_varint(&mut inner, 11, start);
        push_field_varint(&mut inner, 12, end);
        let mut outer = Vec::new();
        push_field_bytes(&mut outer, 30, &inner);
        outer
    }

    fn make_test_instance(id: &str, email: &str, gemini_dir: &Path) -> Instance {
        Instance {
            id: id.to_string(),
            kind: "main".to_string(),
            name: id.to_string(),
            email: email.to_string(),
            gemini_dirs: vec![gemini_dir.to_string_lossy().into_owned()],
            primary_gemini_dir: gemini_dir.to_string_lossy().into_owned(),
            ..Default::default()
        }
    }

    #[test]
    fn protobuf_wire_parser_and_model_enums() {
        assert_eq!(model_enum_name(1532), Some("Gemini 4 Neon (High)"));
        assert_eq!(model_enum_name(1026), Some("Claude Opus 4.6 (Thinking)"));
        assert_eq!(model_enum_name(1681), Some("Orchestrator (Argon)"));
        assert_eq!(MODEL_ENUM_NAMES.len(), 34);

        let usage_bytes = build_usage(1532, 12000, 3500, 48000, "bot-42", 1_750_000_000, 1500, 2000);
        let u = parse_usage_proto(&usage_bytes);
        assert_eq!(u.model_enum, 1532);
        assert_eq!(u.input, 12000);
        assert_eq!(u.output, 3500);
        assert_eq!(u.cache, 48000);
        assert_eq!(u.bot_id, "bot-42");
        assert_eq!(u.ts, 1_750_000_000);
        assert_eq!(u.thinking, 1500);
        assert_eq!(u.resp, 2000);

        let gen_blob = build_gen_blob(1532, &usage_bytes, 1250, 4500, "neon-high", Some(5), "");
        let gm = decode_gen_metadata(&gen_blob).expect("decoded gen_metadata");
        assert_eq!(gm.model_enum, 1532);
        assert_eq!(gm.model_id, "neon-high");
        assert_eq!(gm.ttft_ms, 1250);
        assert_eq!(gm.stream_ms, 4500);
        assert_eq!(gm.last_step_index, Some(5));

        let user_pay = build_user_payload("Refactor auth module");
        assert_eq!(
            decode_step_payload(14, &user_pay),
            DecodedStepPayload::UserInput {
                text: "Refactor auth module".to_string()
            }
        );
        let plan_pay = build_planner_payload("Done refactoring.");
        assert_eq!(
            decode_step_payload(15, &plan_pay),
            DecodedStepPayload::PlannerResponse {
                text: "Done refactoring.".to_string()
            }
        );
        let ck_pay = build_checkpoint_payload(2, 1, 8, "Completed auth refactor");
        assert_eq!(
            decode_step_payload(23, &ck_pay),
            DecodedStepPayload::Checkpoint {
                index: 2,
                start_step: 1,
                end_step: 8,
                intent: "Completed auth refactor".to_string(),
            }
        );
    }

    #[test]
    fn pricing_modes_and_hot_override() {
        let _guard = PRICING_ENV_LOCK.lock().unwrap();
        let tmp = tempfile::tempdir().unwrap();
        let override_file = tmp.path().join("pricing.json");
        // Point AGYMATE_PRICING to non-existent file first so built-ins apply cleanly
        unsafe {
            std::env::set_var("AGYMATE_PRICING", &override_file);
        }

        let opus = pricing_for_model("Claude Opus 4.6", "");
        assert_eq!(opus.std_in, 4.00);
        assert_eq!(opus.std_cache, 0.20);
        assert_eq!(opus.std_out, 20.00);

        let sonnet = pricing_for_model("Claude Sonnet 5.5", "");
        assert_eq!(sonnet.std_in, 3.00);
        assert_eq!(sonnet.std_out, 15.00);

        let flash = pricing_for_model("Gemini 3.8 Flash", "");
        assert_eq!(flash.promo_in, 0.75);
        assert_eq!(flash.std_in, 1.50);

        let gpt = pricing_for_model("gpt-oss-120b", "");
        assert_eq!(gpt.std_out, 4.00);

        let neon_std = compute_call_cost("Gemini 4 Neon (High)", "", 1_000_000, 1_000_000, 1_000_000, 400_000, 600_000, "std");
        assert!((neon_std.input_usd - 4.0).abs() < 1e-9);
        assert!((neon_std.cache_usd - 0.2).abs() < 1e-9);
        assert!((neon_std.thinking_usd - 8.0).abs() < 1e-9);
        assert!((neon_std.output_usd - 12.0).abs() < 1e-9);
        assert!((neon_std.total_usd - 24.2).abs() < 1e-9);

        let neon_nc = compute_call_cost("Gemini 4 Neon (High)", "", 0, 1_000_000, 0, 0, 0, "nc_std");
        assert!((neon_nc.cache_usd - 4.0).abs() < 1e-9);

        // Hot override via pricing.json
        fs::write(
            &override_file,
            r#"{
                "enums": { "9999": "Custom Quantum Model" },
                "models": [
                    { "match": "quantum", "stdIn": 10.0, "stdCache": 1.0, "stdOut": 30.0 }
                ]
            }"#,
        )
        .unwrap();

        let custom_name = resolve_model_name(9999, "", "", None);
        assert_eq!(custom_name, "Custom Quantum Model");
        let custom_p = pricing_for_model(&custom_name, "");
        assert_eq!(custom_p.std_in, 10.0);
        assert_eq!(custom_p.promo_in, 10.0); // defaults to std when promo omitted
        assert_eq!(custom_p.std_out, 30.0);

        unsafe {
            std::env::remove_var("AGYMATE_PRICING");
        }
    }

    #[test]
    fn sqlite_wal_telemetry_report_detail_forensics_export_and_approval() {
        let _guard = PRICING_ENV_LOCK.lock().unwrap();
        let tmp = tempfile::tempdir().unwrap();
        let gemini_dir = tmp.path().join("antigravity");
        let conv_dir = gemini_dir.join("conversations");
        fs::create_dir_all(&conv_dir).unwrap();

        let cid = "11111111-2222-3333-4444-555555555555";
        let db_path = conv_dir.join(format!("{cid}.db"));
        let now_ts = Utc::now().timestamp() - 120;

        // Build real SQLite WAL DB with steps + gen_metadata
        {
            let conn = Connection::open(&db_path).unwrap();
            conn.execute_batch(
                "PRAGMA journal_mode = WAL;
                 CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, metadata BLOB, step_payload BLOB, permissions BLOB);
                 CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);",
            )
            .unwrap();

            // Turn 1: Neon High, 20k prompt (4k in + 16k cache = 80% cache hit)
            let m0 = build_step_metadata(now_ts as u64, None, None, None, None);
            let p0 = build_user_payload("Inspect secret sk-1234567890abcdefghijklmn in /Users/alice/app");
            conn.execute(
                "INSERT INTO steps (idx, step_type, metadata, step_payload) VALUES (0, 14, ?1, ?2)",
                rusqlite::params![m0, p0],
            )
            .unwrap();

            let m1 = build_step_metadata(
                (now_ts + 2) as u64,
                Some("read_file"),
                Some(r#"{"Path":"/Users/alice/app/src/main.rs"}"#),
                Some(0),
                Some(1200),
            );
            let p1 = build_planner_payload("Read main.rs and found issue.");
            conn.execute(
                "INSERT INTO steps (idx, step_type, metadata, step_payload) VALUES (1, 15, ?1, ?2)",
                rusqlite::params![m1, p1],
            )
            .unwrap();

            let u0 = build_usage(1532, 4_000, 1_000, 16_000, "b0", (now_ts + 2) as u64, 400, 600);
            let g0 = build_gen_blob(1532, &u0, 500, 2000, "neon", Some(1), "");
            conn.execute("INSERT INTO gen_metadata (idx, data) VALUES (0, ?1)", [g0])
                .unwrap();

            // Turn 2: Model switch -> Claude Opus, 50k prompt (45k in + 5k cache = 10% cache -> SPIKE + CACHE BUST!)
            let m2 = build_step_metadata(
                (now_ts + 30) as u64,
                Some("generate_image"),
                Some(r#"{"Prompt":"arch diagram"}"#),
                Some(1),
                Some(500),
            );
            let p2 = build_planner_payload("Switched model and generated diagram.");
            conn.execute(
                "INSERT INTO steps (idx, step_type, metadata, step_payload) VALUES (2, 15, ?1, ?2)",
                rusqlite::params![m2, p2],
            )
            .unwrap();
            let u1 = build_usage(1026, 45_000, 2_000, 5_000, "b1", (now_ts + 30) as u64, 800, 1200);
            let g1 = build_gen_blob(1026, &u1, 1000, 4000, "opus", Some(2), "");
            conn.execute("INSERT INTO gen_metadata (idx, data) VALUES (1, ?1)", [g1])
                .unwrap();

            // Turn 3: Compaction drop (50k -> 10k prompt) + Checkpoint + ask_question approval wait
            let m3 = build_step_metadata((now_ts + 60) as u64, None, None, Some(2), None);
            let p3 = build_checkpoint_payload(1, 0, 3, "Verified refactor");
            conn.execute(
                "INSERT INTO steps (idx, step_type, metadata, step_payload) VALUES (3, 23, ?1, ?2)",
                rusqlite::params![m3, p3],
            )
            .unwrap();
            let u2 = build_usage(1026, 2_000, 500, 8_000, "b2", (now_ts + 60) as u64, 100, 400);
            let g2 = build_gen_blob(1026, &u2, 400, 1000, "opus", Some(3), "");
            conn.execute("INSERT INTO gen_metadata (idx, data) VALUES (2, ?1)", [g2])
                .unwrap();

            let m4 = build_step_metadata((now_ts + 70) as u64, Some("ask_question"), None, None, None);
            conn.execute(
                "INSERT INTO steps (idx, step_type, metadata, step_payload) VALUES (4, 10, ?1, NULL)",
                [m4],
            )
            .unwrap();
        }

        // Summary DB with FTS5
        let sum_db = gemini_dir.join("conversation_summaries.db");
        {
            let conn = Connection::open(&sum_db).unwrap();
            conn.execute_batch(
                "CREATE TABLE conversation_summaries (
                    conversation_id TEXT PRIMARY KEY,
                    title TEXT,
                    parent_conversation_id TEXT,
                    workspace_uris TEXT,
                    status TEXT,
                    step_count INTEGER,
                    last_modified_time TEXT
                );
                CREATE VIRTUAL TABLE conversations_fts USING fts5(
                    conversation_id, c1, c2, c3, c4, c5, c6, c7, c8, c9, c10,
                    chunk_index, user_body, agent_body, last_modified_time
                );",
            )
            .unwrap();
            conn.execute(
                "INSERT INTO conversation_summaries VALUES (?1, 'Auth Refactor', '', '[\"file:///Users/alice/app\"]', 'active', 5, '2027-01-01T10:00:00Z')",
                [cid],
            )
            .unwrap();
            conn.execute(
                "INSERT INTO conversations_fts (conversation_id, chunk_index, user_body, agent_body, last_modified_time)
                 VALUES (?1, 0, 'Refactor authentication middleware', 'Updated JWT validation logic', '2027-01-01T10:00:00Z')",
                [cid],
            )
            .unwrap();
        }

        // Verify strict read-only SQLite rejects writes
        {
            let ro = open_read_only_sqlite(&db_path).unwrap();
            assert!(ro.execute("DELETE FROM steps", []).is_err());
        }

        let store = TelemetryStore::default();
        store.set_gemini_cli_tmp_dir(Some(tmp.path().join("no-cli")));
        let inst = make_test_instance("main", "alice@example.com", &gemini_dir);
        let instances = vec![inst];

        // 1. Report query
        let rep = store.query_report(&instances, "last_24h", "std", "all", "all", "all");
        assert_eq!(rep.summary.calls, 3);
        assert_eq!(rep.summary.image_calls, 1);
        assert!((rep.summary.image_usd - IMAGE_GEN_UNIT_COST).abs() < 1e-9);
        assert_eq!(rep.summary.compacted_turns, 1);
        assert_eq!(rep.summary.cache_bust_count, 1);
        assert_eq!(rep.by_workspace.len(), 1);
        assert_eq!(rep.by_workspace[0].name, "app");

        // 2. Heatmap
        let heat = store.heatmap(&instances, "all", "std", 4);
        assert_eq!(heat.len(), 28);
        assert!(heat.iter().any(|d| d.calls >= 3 && d.level == 4));

        // 3. Conversation detail & forensics
        let det = store.conversation_detail(&instances, "main", cid, "std");
        assert_eq!(det.title, "Auth Refactor");
        assert_eq!(det.turns.len(), 3);
        assert!(det.turns[1].spike);
        assert!(det.turns[1].cache_bust);
        assert_eq!(det.turns[1].cache_bust_reason, "model_switch");
        assert!(det.turns[2].compacted);
        assert_eq!(det.checkpoints.len(), 1);
        let fs_sum = det.forensics.as_ref().expect("forensics present");
        assert_eq!(fs_sum.spike_count, 1);
        assert_eq!(fs_sum.cache_bust_count, 1);
        assert_eq!(fs_sum.health_grade, "watch");

        // 4. Waiting approval detection
        assert!(check_step_waiting_approval(&db_path));

        // 5. FTS5 search + pagination
        let hits = store.search_sessions(&instances, "JWT validation", "all", "all", 10, 0);
        assert_eq!(hits.len(), 1);
        assert_eq!(hits[0].cascade_id, cid);
        assert!(!hits[0].snippet.is_empty());
        let empty_page = store.search_sessions(&instances, "JWT validation", "all", "all", 10, 1);
        assert!(empty_page.is_empty());

        // 6. Export CSV (UTF-8 BOM + formula escaping)
        let mut formula_rep = rep.clone();
        formula_rep.by_workspace[0].name = "=CMD|' /C calc'!A0".to_string();
        let csv_bytes = export_csv(&formula_rep);
        assert_eq!(&csv_bytes[..3], &[0xEF, 0xBB, 0xBF]);
        let csv_str = std::str::from_utf8(&csv_bytes[3..]).unwrap();
        assert!(csv_str.contains("'=CMD|' /C calc'!A0"));

        // 7. Export Markdown (digest/full/handoff) + Redaction + ZIP
        let exp = store
            .export_conversation(
                &instances,
                "main",
                cid,
                "std",
                &ExportOptions {
                    mode: "handoff".to_string(),
                    redact: true,
                    lang: "en".to_string(),
                    max_turns: 6,
                },
            )
            .unwrap();
        assert!(!exp.markdown.contains("sk-1234567890abcdefghijklmn"));
        assert!(!exp.markdown.contains("/Users/alice"));
        assert!(exp.markdown.contains("Session Handoff"));

        let zip_bytes = store
            .export_sessions_zip(
                &instances,
                &[cid.to_string()],
                "main",
                "std",
                &ExportOptions {
                    mode: "full".to_string(),
                    redact: true,
                    lang: "zh".to_string(),
                    max_turns: 6,
                },
            )
            .unwrap();
        let mut archive = zip::ZipArchive::new(Cursor::new(zip_bytes)).unwrap();
        assert_eq!(archive.len(), 2); // 1 session .md + INDEX.md
        assert!(archive.by_name("INDEX.md").is_ok());

        // 8. FTS transcript restore when <cascadeId>.db is deleted
        fs::remove_file(&db_path).unwrap();
        let restored = store.conversation_detail(&instances, "main", cid, "std");
        assert!(restored.restored);
        assert_eq!(restored.restored_chunks.len(), 1);
        assert!(restored.restored_chunks[0].agent.contains("JWT"));
    }

    #[test]
    fn gemini_cli_scanner_double_count_cache_fix() {
        let tmp = tempfile::tempdir().unwrap();
        let chats = tmp.path().join("proj-abc").join("chats");
        fs::create_dir_all(&chats).unwrap();
        let now_rfc = Utc::now().to_rfc3339();
        fs::write(
            chats.join("session-2027-01.json"),
            serde_json::json!({
                "sessionId": "sess-1",
                "startTime": now_rfc,
                "messages": [
                    {
                        "id": "m1",
                        "timestamp": now_rfc,
                        "type": "gemini",
                        "model": "gemini-2.5-pro",
                        "tokens": {
                            "input": 10000,
                            "cached": 8000,
                            "output": 500,
                            "thoughts": 300,
                            "tool": 200,
                            "total": 11000
                        }
                    }
                ]
            })
            .to_string(),
        )
        .unwrap();

        let store = TelemetryStore::default();
        store.set_gemini_cli_tmp_dir(Some(tmp.path().to_path_buf()));
        let rep = store.query_report(&[], "last_24h", "std", "all", "all", GEMINI_CLI_SOURCE);
        assert_eq!(rep.summary.calls, 1);
        // Double-count fix: input 10000 included cached 8000 because total == 10000+500+300+200
        assert_eq!(rep.summary.input_tokens, 2000);
        assert_eq!(rep.summary.cache_tokens, 8000);
        assert_eq!(rep.summary.output_tokens, 1000);
    }

    #[test]
    fn cache_gc_scan_dry_run_and_clean() {
        let tmp = tempfile::tempdir().unwrap();
        let gemini_dir = tmp.path().join("antigravity");
        let brain_dir = gemini_dir.join("brain");
        let conv_dir = gemini_dir.join("conversations");
        fs::create_dir_all(&brain_dir).unwrap();
        fs::create_dir_all(&conv_dir).unwrap();

        let u1 = "aaaaaaaa-aaaa-aaaa-aaaa-aaaaaaaaaaaa";
        let u2 = "bbbbbbbb-bbbb-bbbb-bbbb-bbbbbbbbbbbb";
        let u3 = "cccccccc-cccc-cccc-cccc-cccccccccccc";

        for (i, u) in [u1, u2, u3].iter().enumerate() {
            let b = brain_dir.join(u);
            fs::create_dir_all(&b).unwrap();
            fs::write(b.join("notes.md"), vec![b'x'; 100 * (i + 1)]).unwrap();
            fs::write(conv_dir.join(format!("{u}.db")), vec![b'y'; 200]).unwrap();
            std::thread::sleep(std::time::Duration::from_millis(15));
        }

        let store = TelemetryStore::default();
        let instances = vec![make_test_instance("main", "alice@example.com", &gemini_dir)];
        let mut active = HashSet::new();
        active.insert(u1.to_string()); // oldest, but protected via active_ids!

        // keep_count = 1 protects newest (u3); active_ids protects u1; only u2 is reclaimable
        let scan = store.scan_cache(&instances, 1, &active);
        assert_eq!(scan.items.len(), 3);
        let u1_item = scan.items.iter().find(|x| x.uuid == u1).unwrap();
        let u2_item = scan.items.iter().find(|x| x.uuid == u2).unwrap();
        let u3_item = scan.items.iter().find(|x| x.uuid == u3).unwrap();
        assert!(u1_item.protected);
        assert!(!u2_item.protected);
        assert!(u3_item.protected);
        assert_eq!(scan.reclaimable_bytes, 400); // 200 brain + 200 conv

        // Dry run deletes nothing
        let dry = store.clean_cache(&instances, 1, "all", &active, true);
        assert!(dry.dry_run);
        assert_eq!(dry.deleted_count, 1);
        assert_eq!(dry.freed_bytes, 400);
        assert_eq!(dry.deleted_uuids, vec![u2.to_string()]);
        assert!(brain_dir.join(u2).exists());
        assert!(conv_dir.join(format!("{u2}.db")).exists());

        // Real clean removes only u2
        let real = store.clean_cache(&instances, 1, "all", &active, false);
        assert!(!real.dry_run);
        assert_eq!(real.deleted_count, 1);
        assert_eq!(real.freed_bytes, 400);
        assert!(!brain_dir.join(u2).exists());
        assert!(!conv_dir.join(format!("{u2}.db")).exists());
        assert!(brain_dir.join(u1).exists());
        assert!(brain_dir.join(u3).exists());
    }

    #[test]
    fn model_enum_table_is_strictly_sorted_and_like_fallback_and_permissions_work() {
        // Verify binary_search invariant on MODEL_ENUM_NAMES
        for w in MODEL_ENUM_NAMES.windows(2) {
            assert!(
                w[0].0 < w[1].0,
                "MODEL_ENUM_NAMES must be strictly ascending: {} >= {}",
                w[0].0,
                w[1].0
            );
        }

        // LIKE fallback search when conversations_fts table does not exist
        let tmp = tempfile::tempdir().unwrap();
        let gemini_dir = tmp.path().join("antigravity");
        let conv_dir = gemini_dir.join("conversations");
        fs::create_dir_all(&conv_dir).unwrap();
        let cid = "22222222-3333-4444-5555-666666666666";

        let sum_db = gemini_dir.join("conversation_summaries.db");
        {
            let conn = Connection::open(&sum_db).unwrap();
            conn.execute_batch(
                "CREATE TABLE conversation_summaries (
                    conversation_id TEXT PRIMARY KEY,
                    title TEXT,
                    parent_conversation_id TEXT,
                    workspace_uris TEXT,
                    status TEXT,
                    step_count INTEGER,
                    last_modified_time TEXT
                );",
            )
            .unwrap();
            conn.execute(
                "INSERT INTO conversation_summaries VALUES (?1, 'Rust Migration 100%', '', '[\"/Users/bob/agymate\"]', 'done', 3, '2027-01-01T11:00:00Z')",
                [cid],
            )
            .unwrap();
        }

        let store = TelemetryStore::default();
        store.set_gemini_cli_tmp_dir(Some(tmp.path().join("no-cli")));
        let instances = vec![make_test_instance("main", "bob@example.com", &gemini_dir)];

        let hits = store.search_sessions(&instances, "100%", "all", "all", 10, 0);
        assert_eq!(hits.len(), 1);
        assert_eq!(hits[0].title, "Rust Migration 100%");

        // check_step_waiting_approval via permissions BLOB
        let db_path = conv_dir.join(format!("{cid}.db"));
        {
            let conn = Connection::open(&db_path).unwrap();
            conn.execute_batch(
                "CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, metadata BLOB, step_payload BLOB, permissions BLOB);
                 CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);",
            )
            .unwrap();
            conn.execute(
                "INSERT INTO steps (idx, step_type, metadata, permissions) VALUES (0, 5, X'', X'010203')",
                [],
            )
            .unwrap();
        }
        assert!(check_step_waiting_approval(&db_path));

        // Bounded 64-entry detail cache eviction check
        for i in 0..66u32 {
            let id = format!("{i:08x}-aaaa-bbbb-cccc-dddddddddddd");
            let p = conv_dir.join(format!("{id}.db"));
            let conn = Connection::open(&p).unwrap();
            conn.execute_batch(
                "CREATE TABLE steps (idx INTEGER PRIMARY KEY, step_type INTEGER, metadata BLOB, step_payload BLOB, permissions BLOB);
                 CREATE TABLE gen_metadata (idx INTEGER PRIMARY KEY, data BLOB);",
            )
            .unwrap();
            let u = build_usage(1532, 100, 50, 200, "b", 1_750_000_000, 0, 50);
            let g = build_gen_blob(1532, &u, 100, 200, "neon", None, "");
            conn.execute("INSERT INTO gen_metadata (idx, data) VALUES (0, ?1)", [g])
                .unwrap();
            drop(conn);
            let d = store.conversation_detail(&instances, "main", &id, "std");
            assert_eq!(d.turns.len(), 1);
        }
        let cached_len = store.detail_cache.read().unwrap().entries.len();
        assert_eq!(cached_len, 64);
    }
}
