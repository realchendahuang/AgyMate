//! Cross-instance FTS5 + LIKE conversation search and approval-wait inspection.

use crate::protobuf::decode_step_metadata;
use crate::store::{
    TelemetryStore, UUID_RE, build_account_lookup, clean_workspace_uri, matches_filter,
    matches_workspace_filter, open_read_only_sqlite,
};
use crate::types::SearchHit;
use agymate_instances::Instance;
use rusqlite::types::Value as SqlValue;
use std::collections::{HashMap, HashSet};
use std::path::Path;

impl TelemetryStore {
    /// Queries FTS5 `conversations_fts` (with LIKE fallback) across all instances'
    /// `conversation_summaries.db` in strictly read-only mode, supporting `limit` and `offset`.
    pub fn search_sessions(
        &self,
        instances: &[Instance],
        query: &str,
        instance_filter: &str,
        workspace_filter: &str,
        limit: usize,
        offset: usize,
    ) -> Vec<SearchHit> {
        let limit = if limit == 0 { 50 } else { limit };
        let query = query.trim();
        let workspace_filter = workspace_filter.trim();

        // Fast path for empty query: serve directly from mtime-cached summary_meta.
        if query.is_empty() {
            let (metas, _) = self.get_summaries(instances);
            let (acct_by_inst, _) = build_account_lookup(instances);
            let allowed_inst: HashSet<&str> = instances
                .iter()
                .filter(|inst| {
                    let acct = acct_by_inst.get(&inst.id).map(String::as_str).unwrap_or("");
                    matches_filter(&inst.id, acct, instance_filter)
                })
                .map(|inst| inst.id.as_str())
                .collect();

            let mut hits: Vec<SearchHit> = metas
                .values()
                .filter(|m| {
                    allowed_inst.contains(m.instance_id.as_str())
                        && m.parent_id.trim().is_empty()
                        && matches_workspace_filter(&m.workspace, workspace_filter)
                })
                .map(|m| SearchHit {
                    instance_id: m.instance_id.clone(),
                    account: acct_by_inst
                        .get(&m.instance_id)
                        .cloned()
                        .unwrap_or_default(),
                    cascade_id: m.cascade_id.clone(),
                    title: m.title.clone(),
                    workspace: m.workspace.clone(),
                    status: m.status.clone(),
                    step_count: m.step_count,
                    modified_at: m.modified_at.clone(),
                    snippet: String::new(),
                })
                .collect();

            hits.sort_by(|a, b| b.modified_at.cmp(&a.modified_at));
            return hits.into_iter().skip(offset).take(limit).collect();
        }

        let need = offset.saturating_add(limit);
        let mut fetch_limit = need;
        if !workspace_filter.is_empty() && workspace_filter != "all" {
            fetch_limit = (need * 5).max(200);
        }

        let mut hits: Vec<SearchHit> = Vec::new();
        let mut seen: HashSet<String> = HashSet::new();

        for inst in instances {
            let acct = inst.email.trim();
            if !matches_filter(&inst.id, acct, instance_filter) {
                continue;
            }
            for gdir in &inst.gemini_dirs {
                let sum_db = Path::new(gdir).join("conversation_summaries.db");
                if !sum_db.is_file() {
                    continue;
                }
                let Ok(conn) = open_read_only_sqlite(&sum_db) else {
                    continue;
                };

                let fts_query = sanitize_fts5_query(query);
                let mut snip_map: HashMap<String, String> = HashMap::new();
                let mut matched_ids: Vec<String> = Vec::new();

                if !fts_query.is_empty()
                    && let Ok(mut stmt) = conn.prepare(
                        "SELECT conversation_id, snippet(conversations_fts, 13, '', '', '...', 18) \
                         FROM conversations_fts \
                         WHERE conversations_fts MATCH ?1 \
                         ORDER BY last_modified_time DESC LIMIT ?2",
                    )
                    && let Ok(rows) =
                        stmt.query_map(rusqlite::params![fts_query, (fetch_limit * 2) as i64], |r| {
                            Ok((r.get::<_, String>(0)?, r.get::<_, String>(1).unwrap_or_default()))
                        })
                {
                    for row in rows.flatten() {
                        let (cid, snip) = row;
                        if !snip_map.contains_key(&cid) {
                            snip_map.insert(cid.clone(), snip.trim().to_string());
                            matched_ids.push(cid);
                        }
                    }
                }

                // Fallback LIKE search on title / workspace_uris (top-level conversations only)
                let escaped = query
                    .replace('\\', "\\\\")
                    .replace('%', "\\%")
                    .replace('_', "\\_");
                let like_pattern = format!("%{escaped}%");
                if let Ok(mut stmt) = conn.prepare(
                    "SELECT conversation_id, COALESCE(title, ''), COALESCE(workspace_uris, ''), \
                     COALESCE(status, ''), COALESCE(step_count, 0), COALESCE(last_modified_time, '') \
                     FROM conversation_summaries \
                     WHERE COALESCE(parent_conversation_id, '') = '' \
                       AND (title LIKE ?1 ESCAPE '\\' OR workspace_uris LIKE ?2 ESCAPE '\\') \
                     ORDER BY last_modified_time DESC LIMIT ?3",
                ) && let Ok(rows) = stmt.query_map(
                    rusqlite::params![like_pattern, like_pattern, fetch_limit as i64],
                    |r| {
                        Ok((
                            r.get::<_, String>(0)?,
                            r.get::<_, String>(1)?,
                            r.get::<_, String>(2)?,
                            r.get::<_, String>(3)?,
                            r.get::<_, i32>(4)?,
                            r.get::<_, String>(5)?,
                        ))
                    },
                ) {
                    for row in rows.flatten() {
                        let (cid, title, ws, status, step_count, modified_at) = row;
                        let clean_ws = clean_workspace_uri(&ws);
                        if !matches_workspace_filter(&clean_ws, workspace_filter) {
                            continue;
                        }
                        let key = format!("{}:{cid}", inst.id);
                        if !seen.insert(key) {
                            continue;
                        }
                        hits.push(SearchHit {
                            instance_id: inst.id.clone(),
                            account: acct.to_string(),
                            snippet: snip_map.get(&cid).cloned().unwrap_or_default(),
                            cascade_id: cid,
                            title,
                            workspace: clean_ws,
                            status,
                            step_count,
                            modified_at,
                        });
                    }
                }

                // Batch-fetch FTS-matched summaries via IN (...)
                let unseen_ids: Vec<String> = matched_ids
                    .into_iter()
                    .filter(|cid| !seen.contains(&format!("{}:{cid}", inst.id)))
                    .collect();

                for chunk in unseen_ids.chunks(200) {
                    let placeholders = vec!["?"; chunk.len()].join(",");
                    let sql = format!(
                        "SELECT conversation_id, COALESCE(title, ''), COALESCE(workspace_uris, ''), \
                         COALESCE(status, ''), COALESCE(step_count, 0), COALESCE(last_modified_time, ''), \
                         COALESCE(parent_conversation_id, '') \
                         FROM conversation_summaries WHERE conversation_id IN ({placeholders})"
                    );
                    let params: Vec<SqlValue> = chunk
                        .iter()
                        .map(|cid| SqlValue::Text(cid.clone()))
                        .collect();
                    if let Ok(mut stmt) = conn.prepare(&sql)
                        && let Ok(rows) = stmt.query_map(rusqlite::params_from_iter(params), |r| {
                            Ok((
                                r.get::<_, String>(0)?,
                                r.get::<_, String>(1)?,
                                r.get::<_, String>(2)?,
                                r.get::<_, String>(3)?,
                                r.get::<_, i32>(4)?,
                                r.get::<_, String>(5)?,
                                r.get::<_, String>(6)?,
                            ))
                        })
                    {
                        for row in rows.flatten() {
                            let (cid, title, ws, status, step_count, modified_at, pid) = row;
                            if !pid.is_empty() {
                                continue;
                            }
                            let clean_ws = clean_workspace_uri(&ws);
                            if !matches_workspace_filter(&clean_ws, workspace_filter) {
                                continue;
                            }
                            let key = format!("{}:{cid}", inst.id);
                            if !seen.insert(key) {
                                continue;
                            }
                            hits.push(SearchHit {
                                instance_id: inst.id.clone(),
                                account: acct.to_string(),
                                snippet: snip_map.get(&cid).cloned().unwrap_or_default(),
                                cascade_id: cid,
                                title,
                                workspace: clean_ws,
                                status,
                                step_count,
                                modified_at,
                            });
                        }
                    }
                }
            }
        }

        hits.sort_by(|a, b| b.modified_at.cmp(&a.modified_at));
        hits.into_iter().skip(offset).take(limit).collect()
    }
}

pub fn sanitize_fts5_query(q: &str) -> String {
    let quoted: Vec<String> = q
        .split_whitespace()
        .filter_map(|t| {
            let cleaned = t.replace('"', "");
            if cleaned.is_empty() {
                None
            } else {
                Some(format!("\"{cleaned}\""))
            }
        })
        .collect();
    quoted.join(" ")
}

/// Inspects the newest `steps` row of a single conversation SQLite DB (strictly read-only)
/// to detect if the agent is paused waiting for user approval or `ask_question`.
pub fn check_step_waiting_approval(db_path: &Path) -> bool {
    if !db_path.is_file() {
        return false;
    }
    let Ok(conn) = open_read_only_sqlite(db_path) else {
        return false;
    };
    type ApprovalRow = (Option<Vec<u8>>, Option<Vec<u8>>);
    let row: rusqlite::Result<ApprovalRow> = conn.query_row(
        "SELECT permissions, metadata FROM steps ORDER BY idx DESC LIMIT 1",
        [],
        |r| Ok((r.get(0)?, r.get(1)?)),
    );
    let Ok((perms, meta)) = row else {
        return false;
    };
    if perms.as_deref().is_some_and(|p| !p.is_empty()) {
        return true;
    }
    if let Some(m) = meta
        && !m.is_empty()
    {
        let dm = decode_step_metadata(&m);
        if dm.tool_name.trim().eq_ignore_ascii_case("ask_question") {
            return true;
        }
    }
    false
}

/// Convenience helper locating `<gdir>/conversations/<cascade_id>.db` and checking approval wait.
pub fn check_step_waiting_approval_in_dirs(gemini_dirs: &[String], cascade_id: &str) -> bool {
    if !UUID_RE.is_match(cascade_id) {
        return false;
    }
    for gdir in gemini_dirs {
        let db_path = Path::new(gdir)
            .join("conversations")
            .join(format!("{cascade_id}.db"));
        if check_step_waiting_approval(&db_path) {
            return true;
        }
    }
    false
}
