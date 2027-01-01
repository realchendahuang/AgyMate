//! Cross-process + in-process two-level priority FCFS fair lock (`dispatch.lock` + `lock_queue/`).

use crate::types::{LOCK_QUEUE_POLL_MS, LOCK_TICKET_GRACE_SEC, LockHoldEntry, now_unix_f64, pid_alive};
use anyhow::{Context, Result};
use fs2::FileExt;
use std::collections::HashMap;
use std::fs::{self, File, OpenOptions};
use std::io::Write;
use std::path::{Path, PathBuf};
use std::sync::atomic::{AtomicBool, AtomicU64, Ordering};
use std::sync::{Arc, LazyLock, Mutex};
use std::time::{Duration, Instant, SystemTime, UNIX_EPOCH};

const LOCK_HOLD_MAX_BYTES: u64 = 256 * 1024;
const LOCK_HOLD_KEEP_LINES: usize = 500;

static TICKET_SEQ: AtomicU64 = AtomicU64::new(0);
static IN_PROC_LOCKS: LazyLock<Mutex<HashMap<PathBuf, Arc<AtomicBool>>>> =
    LazyLock::new(|| Mutex::new(HashMap::new()));
static LOCK_HOLD_LOG_MU: LazyLock<Mutex<()>> = LazyLock::new(|| Mutex::new(()));

#[derive(Debug, Clone, Copy, PartialEq, Eq, PartialOrd, Ord)]
#[repr(u8)]
pub enum LockPriority {
    /// Dispatch, followup, steer, stop, release-lease.
    High = 0,
    /// Status poll, pool read, delete-conv, prepare-pool, restart.
    Low = 1,
}

fn state_dir_flag(state_dir: &Path) -> Arc<AtomicBool> {
    let key = state_dir.to_path_buf();
    let mut map = IN_PROC_LOCKS.lock().unwrap();
    map.entry(key)
        .or_insert_with(|| Arc::new(AtomicBool::new(false)))
        .clone()
}

fn try_acquire_in_proc(flag: &AtomicBool) -> bool {
    flag.compare_exchange(false, true, Ordering::Acquire, Ordering::Relaxed)
        .is_ok()
}

/// Acquired cross-process + in-process fair lock lease. Releases cleanly on `release()` or `Drop`.
pub struct FairLockLease {
    file: Option<File>,
    in_proc_flag: Option<Arc<AtomicBool>>,
    ticket_path: Option<PathBuf>,
    state_dir: PathBuf,
    action: String,
    priority: LockPriority,
    acquired_at: Instant,
    wait_sec: f64,
    released: AtomicBool,
}

impl FairLockLease {
    pub fn wait_sec(&self) -> f64 {
        self.wait_sec
    }

    pub fn release(&mut self) {
        if self
            .released
            .compare_exchange(false, true, Ordering::SeqCst, Ordering::SeqCst)
            .is_err()
        {
            return;
        }
        let hold_sec = self.acquired_at.elapsed().as_secs_f64().max(0.0);
        if let Some(tp) = self.ticket_path.take() {
            let _ = fs::remove_file(tp);
        }
        if let Some(f) = self.file.take() {
            let _ = f.unlock();
            drop(f);
        }
        if let Some(flag) = self.in_proc_flag.take() {
            flag.store(false, Ordering::Release);
        }
        record_lock_hold(
            &self.state_dir,
            &self.action,
            self.priority as u8,
            self.wait_sec,
            hold_sec,
        );
    }
}

impl Drop for FairLockLease {
    fn drop(&mut self) {
        self.release();
    }
}

/// Parses the PID embedded in `<prio:02>_<nanos:019>_<pid>_<seq:06>.ticket`.
pub fn parse_ticket_pid(name: &str) -> Option<i32> {
    let stem = name.strip_suffix(".ticket")?;
    let parts: Vec<&str> = stem.split('_').collect();
    if parts.len() < 4 {
        return None;
    }
    parts[2].parse::<i32>().ok()
}

/// Returns sorted live ticket filenames in `queue_dir`, reaping stale tickets owned by dead PIDs
/// older than `LOCK_TICKET_GRACE_SEC`.
pub fn list_live_tickets(queue_dir: &Path, now: SystemTime) -> Vec<String> {
    let Ok(entries) = fs::read_dir(queue_dir) else {
        return Vec::new();
    };
    let mut names: Vec<String> = entries
        .filter_map(|e| e.ok())
        .filter_map(|e| {
            let name = e.file_name().to_string_lossy().into_owned();
            if name.ends_with(".ticket") && e.file_type().map(|t| !t.is_dir()).unwrap_or(false) {
                Some(name)
            } else {
                None
            }
        })
        .collect();
    names.sort();

    let mut live = Vec::with_capacity(names.len());
    for name in names {
        let full = queue_dir.join(&name);
        if let Some(pid) = parse_ticket_pid(&name)
            && pid > 0 && !pid_alive(pid)
                && let Ok(meta) = fs::metadata(&full)
                    && let Ok(modified) = meta.modified() {
                        let age = now
                            .duration_since(modified)
                            .map(|d| d.as_secs_f64())
                            .unwrap_or(0.0);
                        if age >= LOCK_TICKET_GRACE_SEC {
                            let _ = fs::remove_file(&full);
                            continue;
                        }
                    }
        live.push(name);
    }
    live
}

/// Acquires the fair lock for `state_dir`.
///
/// - `wait_timeout == Some(Duration::ZERO)`: pure non-blocking attempt; returns `Ok(None)` if busy
///   or if tickets are queued.
/// - `wait_timeout == Some(dur)`: waits up to `dur` for its FCFS ticket to reach head of queue.
/// - `wait_timeout == None`: waits indefinitely until acquired.
pub fn acquire_fair_lock(
    state_dir: &Path,
    action: &str,
    priority: LockPriority,
    wait_timeout: Option<Duration>,
) -> Result<Option<FairLockLease>> {
    let queue_dir = state_dir.join("lock_queue");
    fs::create_dir_all(&queue_dir)
        .with_context(|| format!("create lock_queue dir {}", queue_dir.display()))?;
    let lock_path = state_dir.join("dispatch.lock");
    let flag = state_dir_flag(state_dir);

    // Pure non-blocking mode
    if wait_timeout == Some(Duration::ZERO) {
        if !list_live_tickets(&queue_dir, SystemTime::now()).is_empty() {
            return Ok(None);
        }
        if !try_acquire_in_proc(&flag) {
            return Ok(None);
        }
        let file = match open_lock_file(&lock_path) {
            Ok(f) => f,
            Err(e) => {
                flag.store(false, Ordering::Release);
                return Err(e);
            }
        };
        match file.try_lock_exclusive() {
            Ok(()) => {
                return Ok(Some(FairLockLease {
                    file: Some(file),
                    in_proc_flag: Some(flag),
                    ticket_path: None,
                    state_dir: state_dir.to_path_buf(),
                    action: action.to_string(),
                    priority,
                    acquired_at: Instant::now(),
                    wait_sec: 0.0,
                    released: AtomicBool::new(false),
                }));
            }
            Err(_) => {
                flag.store(false, Ordering::Release);
                return Ok(None);
            }
        }
    }

    let seq = TICKET_SEQ.fetch_add(1, Ordering::SeqCst) + 1;
    let enqueue_instant = Instant::now();
    let nanos = SystemTime::now()
        .duration_since(UNIX_EPOCH)
        .map(|d| d.as_nanos())
        .unwrap_or(0);
    let ticket_name = format!(
        "{:02}_{:019}_{}_{:06}.ticket",
        priority as u8,
        nanos,
        std::process::id(),
        seq
    );
    let ticket_path = queue_dir.join(&ticket_name);
    {
        let mut f = OpenOptions::new()
            .create(true)
            .write(true)
            .truncate(true)
            .open(&ticket_path)
            .with_context(|| format!("create ticket {}", ticket_path.display()))?;
        let _ = writeln!(f, "action={action} pid={}", std::process::id());
    }

    let deadline = wait_timeout.map(|d| enqueue_instant + d);
    let poll = Duration::from_millis(LOCK_QUEUE_POLL_MS);

    loop {
        let live = list_live_tickets(&queue_dir, SystemTime::now());
        let is_head = live.first().map(|s| s == &ticket_name).unwrap_or(true);
        if is_head
            && try_acquire_in_proc(&flag) {
                let file = match open_lock_file(&lock_path) {
                    Ok(f) => f,
                    Err(e) => {
                        flag.store(false, Ordering::Release);
                        let _ = fs::remove_file(&ticket_path);
                        return Err(e);
                    }
                };
                if file.try_lock_exclusive().is_ok() {
                    let wait_sec = enqueue_instant.elapsed().as_secs_f64();
                    return Ok(Some(FairLockLease {
                        file: Some(file),
                        in_proc_flag: Some(flag),
                        ticket_path: Some(ticket_path),
                        state_dir: state_dir.to_path_buf(),
                        action: action.to_string(),
                        priority,
                        acquired_at: Instant::now(),
                        wait_sec,
                        released: AtomicBool::new(false),
                    }));
                }
                flag.store(false, Ordering::Release);
            }

        if let Some(dl) = deadline
            && Instant::now() >= dl {
                let _ = fs::remove_file(&ticket_path);
                return Ok(None);
            }
        std::thread::sleep(poll);
    }
}

/// Async wrapper around `acquire_fair_lock` that yields cleanly to the Tokio runtime.
pub async fn acquire_fair_lock_async(
    state_dir: PathBuf,
    action: String,
    priority: LockPriority,
    wait_timeout: Option<Duration>,
) -> Result<Option<FairLockLease>> {
    tokio::task::spawn_blocking(move || {
        acquire_fair_lock(&state_dir, &action, priority, wait_timeout)
    })
    .await?
}

fn open_lock_file(path: &Path) -> Result<File> {
    let f = OpenOptions::new()
        .create(true)
        .truncate(false)
        .read(true)
        .write(true)
        .open(path)
        .with_context(|| format!("open lock file {}", path.display()))?;
    #[cfg(unix)]
    {
        use std::os::unix::fs::PermissionsExt;
        let _ = fs::set_permissions(path, fs::Permissions::from_mode(0o600));
    }
    Ok(f)
}

fn record_lock_hold(state_dir: &Path, action: &str, priority: u8, wait_sec: f64, hold_sec: f64) {
    let path = state_dir.join("lock_hold.jsonl");
    let _ = fs::create_dir_all(state_dir);
    let entry = LockHoldEntry {
        ts: now_unix_f64(),
        pid: std::process::id(),
        action: action.to_string(),
        priority,
        wait_sec,
        hold_sec,
    };
    let Ok(mut raw) = serde_json::to_vec(&entry) else {
        return;
    };
    raw.push(b'\n');

    let _guard = LOCK_HOLD_LOG_MU.lock().unwrap();
    if let Ok(mut f) = OpenOptions::new().create(true).append(true).open(&path) {
        let _ = f.write_all(&raw);
        let size = f.metadata().map(|m| m.len()).unwrap_or(0);
        drop(f);
        if size > LOCK_HOLD_MAX_BYTES {
            trim_jsonl_lines(&path, LOCK_HOLD_KEEP_LINES);
        }
    }
}

pub(crate) fn trim_jsonl_lines(path: &Path, keep_lines: usize) {
    let Ok(raw) = fs::read_to_string(path) else {
        return;
    };
    let lines: Vec<&str> = raw.lines().filter(|l| !l.trim().is_empty()).collect();
    if lines.len() <= keep_lines {
        return;
    }
    let tail = &lines[lines.len() - keep_lines..];
    let mut out = tail.join("\n");
    out.push('\n');
    let _ = agymate_core::paths::write_bytes_atomic(path, out.as_bytes(), 0o600);
}
