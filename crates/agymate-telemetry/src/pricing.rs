//! Token pricing engine (`std`, `promo`, `nc_std`, `nc_promo`), image generation pricing,
//! and hot-reloading custom overrides from `~/.config/agymate/pricing.json`.

use crate::protobuf::model_enum_name;
use crate::types::{CostComponents, ModelPricing, PricingOverrides};
use agymate_core::paths::pricing_path;
use std::collections::HashMap;
use std::fs;
use std::path::PathBuf;
use std::sync::{LazyLock, RwLock};
use std::time::UNIX_EPOCH;

#[derive(Debug, Clone)]
pub struct CompiledPricingRule {
    pub match_lower: String,
    pub pricing: ModelPricing,
}

#[derive(Default)]
struct PricingCacheState {
    path: PathBuf,
    exists: bool,
    mtime_nano: i128,
    size: u64,
    generation: u64,
    enums: HashMap<u64, String>,
    rules: Vec<CompiledPricingRule>,
    checked: bool,
    last_err_path: PathBuf,
    last_err_mtime: i128,
    last_err_size: u64,
}

static PRICING_CACHE: LazyLock<RwLock<PricingCacheState>> =
    LazyLock::new(|| RwLock::new(PricingCacheState::default()));

/// Snapshots active pricing override rules once per query and memoizes per `(model_name, model_id)`.
pub struct PricingResolver {
    pub rules: Vec<CompiledPricingRule>,
    pub generation: u64,
    cache: HashMap<String, ModelPricing>,
}

impl PricingResolver {
    pub fn new() -> Self {
        let (_, rules, generation) = load_active_pricing_overrides_with_gen();
        Self {
            rules,
            generation,
            cache: HashMap::with_capacity(16),
        }
    }

    pub fn from_rules(rules: Vec<CompiledPricingRule>, generation: u64) -> Self {
        Self {
            rules,
            generation,
            cache: HashMap::with_capacity(16),
        }
    }

    pub fn pricing_for_model(&mut self, model_name: &str, model_id: &str) -> ModelPricing {
        let key = format!("{model_name}\0{model_id}");
        if let Some(&p) = self.cache.get(&key) {
            return p;
        }
        let p = pricing_for_model_with_rules(model_name, model_id, &self.rules);
        self.cache.insert(key, p);
        p
    }
}

impl Default for PricingResolver {
    fn default() -> Self {
        Self::new()
    }
}

pub fn load_active_pricing_overrides() -> (HashMap<u64, String>, Vec<CompiledPricingRule>) {
    let (enums, rules, _) = load_active_pricing_overrides_with_gen();
    (enums, rules)
}

pub fn load_active_pricing_overrides_with_gen() -> (HashMap<u64, String>, Vec<CompiledPricingRule>, u64) {
    let p = pricing_path();
    let meta = fs::metadata(&p).ok().filter(|m| !m.is_dir());

    let Some(info) = meta else {
        {
            let guard = PRICING_CACHE.read().unwrap_or_else(|e| e.into_inner());
            if guard.path == p && !guard.exists && guard.checked {
                return (HashMap::new(), Vec::new(), guard.generation);
            }
        }
        let mut guard = PRICING_CACHE.write().unwrap_or_else(|e| e.into_inner());
        guard.path = p;
        guard.exists = false;
        guard.mtime_nano = 0;
        guard.size = 0;
        guard.enums.clear();
        guard.rules.clear();
        guard.checked = true;
        guard.generation = guard.generation.wrapping_add(1);
        return (HashMap::new(), Vec::new(), guard.generation);
    };

    let mt = info
        .modified()
        .ok()
        .and_then(|t| t.duration_since(UNIX_EPOCH).ok())
        .map(|d| d.as_nanos() as i128)
        .unwrap_or(0);
    let sz = info.len();

    {
        let guard = PRICING_CACHE.read().unwrap_or_else(|e| e.into_inner());
        if guard.path == p && guard.exists && guard.mtime_nano == mt && guard.size == sz {
            return (guard.enums.clone(), guard.rules.clone(), guard.generation);
        }
    }

    let Ok(raw) = fs::read_to_string(&p) else {
        let guard = PRICING_CACHE.read().unwrap_or_else(|e| e.into_inner());
        return (guard.enums.clone(), guard.rules.clone(), guard.generation);
    };

    let doc: PricingOverrides = match serde_json::from_str(&raw) {
        Ok(d) => d,
        Err(err) => {
            let mut guard = PRICING_CACHE.write().unwrap_or_else(|e| e.into_inner());
            if guard.last_err_path != p || guard.last_err_mtime != mt || guard.last_err_size != sz {
                guard.last_err_path = p.clone();
                guard.last_err_mtime = mt;
                guard.last_err_size = sz;
                tracing::warn!(
                    "failed to parse pricing override {}: {}",
                    p.display(),
                    err
                );
            }
            return (guard.enums.clone(), guard.rules.clone(), guard.generation);
        }
    };

    let mut enums = HashMap::with_capacity(doc.enums.len());
    for (k, v) in doc.enums {
        let v = v.trim();
        if v.is_empty() {
            continue;
        }
        if let Ok(id) = k.trim().parse::<u64>() {
            enums.insert(id, v.to_string());
        }
    }

    let mut rules = Vec::with_capacity(doc.models.len());
    for r in doc.models {
        let m = r.match_pattern.trim().to_ascii_lowercase();
        if m.is_empty() {
            continue;
        }
        let mut mp = ModelPricing {
            promo_in: r.promo_in,
            promo_cache: r.promo_cache,
            promo_out: r.promo_out,
            std_in: r.std_in,
            std_cache: r.std_cache,
            std_out: r.std_out,
        };
        if mp.promo_in == 0.0 && mp.std_in > 0.0 {
            mp.promo_in = mp.std_in;
        }
        if mp.promo_cache == 0.0 && mp.std_cache > 0.0 {
            mp.promo_cache = mp.std_cache;
        }
        if mp.promo_out == 0.0 && mp.std_out > 0.0 {
            mp.promo_out = mp.std_out;
        }
        rules.push(CompiledPricingRule {
            match_lower: m,
            pricing: mp,
        });
    }

    let mut guard = PRICING_CACHE.write().unwrap_or_else(|e| e.into_inner());
    guard.path = p;
    guard.exists = true;
    guard.mtime_nano = mt;
    guard.size = sz;
    guard.enums = enums.clone();
    guard.rules = rules.clone();
    guard.checked = true;
    guard.generation = guard.generation.wrapping_add(1);
    (enums, rules, guard.generation)
}

fn match_pricing_override(low: &str, rules: &[CompiledPricingRule]) -> Option<ModelPricing> {
    for r in rules {
        if low.contains(&r.match_lower) {
            return Some(r.pricing);
        }
    }
    None
}

/// Returns promo and standard per-1M-token USD rates for a model.
/// Custom rules in `~/.config/agymate/pricing.json` take precedence.
pub fn pricing_for_model(model_name: &str, model_id: &str) -> ModelPricing {
    let (_, rules) = load_active_pricing_overrides();
    pricing_for_model_with_rules(model_name, model_id, &rules)
}

pub fn pricing_for_model_with_rules(
    model_name: &str,
    model_id: &str,
    rules: &[CompiledPricingRule],
) -> ModelPricing {
    let low = format!("{model_name} {model_id}").to_ascii_lowercase();
    if let Some(custom) = match_pricing_override(&low, rules) {
        return custom;
    }
    if low.contains("opus") {
        ModelPricing {
            promo_in: 4.00,
            promo_cache: 0.20,
            promo_out: 20.00,
            std_in: 4.00,
            std_cache: 0.20,
            std_out: 20.00,
        }
    } else if low.contains("sonnet") {
        ModelPricing {
            promo_in: 3.00,
            promo_cache: 0.30,
            promo_out: 15.00,
            std_in: 3.00,
            std_cache: 0.30,
            std_out: 15.00,
        }
    } else if low.contains("flash") {
        ModelPricing {
            promo_in: 0.75,
            promo_cache: 0.075,
            promo_out: 3.75,
            std_in: 1.50,
            std_cache: 0.15,
            std_out: 7.50,
        }
    } else if low.contains("gpt-oss") {
        ModelPricing {
            promo_in: 0.50,
            promo_cache: 0.05,
            promo_out: 2.00,
            std_in: 1.00,
            std_cache: 0.10,
            std_out: 4.00,
        }
    } else {
        // Gemini 4 Neon / Argon / Carbon / Hydrogen / Orchestrator
        ModelPricing {
            promo_in: 2.00,
            promo_cache: 0.10,
            promo_out: 10.00,
            std_in: 4.00,
            std_cache: 0.20,
            std_out: 20.00,
        }
    }
}

pub fn rates_for_mode(p: ModelPricing, mode: &str) -> (f64, f64, f64) {
    match mode {
        "promo" => (p.promo_in, p.promo_cache, p.promo_out),
        "nc_promo" => (p.promo_in, p.promo_in, p.promo_out),
        "nc_std" => (p.std_in, p.std_in, p.std_out),
        _ => (p.std_in, p.std_cache, p.std_out),
    }
}

/// Computes USD cost breakdown under `mode`: `"std" | "promo" | "nc_std" | "nc_promo"`.
#[allow(clippy::too_many_arguments)]
pub fn compute_call_cost(
    model_name: &str,
    model_id: &str,
    inp: i64,
    cache: i64,
    out: i64,
    think: i64,
    resp: i64,
    mode: &str,
) -> CostComponents {
    compute_call_cost_with_pricing(
        pricing_for_model(model_name, model_id),
        inp,
        cache,
        out,
        think,
        resp,
        mode,
    )
}

pub fn compute_call_cost_with_pricing(
    p: ModelPricing,
    inp: i64,
    cache: i64,
    out: i64,
    think: i64,
    resp: i64,
    mode: &str,
) -> CostComponents {
    let (r_in, r_cache, r_out) = rates_for_mode(p, mode);
    let c_in = (inp as f64) * r_in / 1_000_000.0;
    let c_cache = (cache as f64) * r_cache / 1_000_000.0;

    let (c_think, c_resp) = if think > 0 || resp > 0 {
        let ct = (think as f64) * r_out / 1_000_000.0;
        let cr = if resp > 0 {
            (resp as f64) * r_out / 1_000_000.0
        } else if out > think {
            ((out - think) as f64) * r_out / 1_000_000.0
        } else {
            0.0
        };
        (ct, cr)
    } else {
        (0.0, (out as f64) * r_out / 1_000_000.0)
    };

    CostComponents {
        input_usd: c_in,
        cache_usd: c_cache,
        output_usd: c_resp,
        thinking_usd: c_think,
        total_usd: c_in + c_cache + c_resp + c_think,
    }
}

pub fn compute_call_cost_and_savings(
    p: ModelPricing,
    inp: i64,
    cache: i64,
    out: i64,
    think: i64,
    resp: i64,
    mode: &str,
) -> (CostComponents, f64) {
    let cc = compute_call_cost_with_pricing(p, inp, cache, out, think, resp, mode);
    if cache <= 0 || mode == "nc_std" || mode == "nc_promo" {
        return (cc, 0.0);
    }
    let (r_in, r_cache, _) = rates_for_mode(p, mode);
    let saved = ((cache as f64) * (r_in - r_cache) / 1_000_000.0).max(0.0);
    (cc, saved)
}

pub fn estimate_cache_bust_waste_usd(
    model_name: &str,
    model_id: &str,
    inp: i64,
    cache: i64,
    mode: &str,
) -> f64 {
    estimate_cache_bust_waste_usd_with_pricing(
        pricing_for_model(model_name, model_id),
        inp,
        cache,
        mode,
    )
}

pub fn estimate_cache_bust_waste_usd_with_pricing(
    p: ModelPricing,
    inp: i64,
    cache: i64,
    mode: &str,
) -> f64 {
    let prompt = inp + cache;
    if prompt <= 0 {
        return 0.0;
    }
    let actual = compute_call_cost_with_pricing(p, inp, cache, 0, 0, 0, mode);
    let target_cache = ((prompt as f64) * 0.85) as i64;
    let target_inp = prompt - target_cache;
    let baseline = compute_call_cost_with_pricing(p, target_inp, target_cache, 0, 0, 0, mode);
    ((actual.input_usd + actual.cache_usd) - (baseline.input_usd + baseline.cache_usd)).max(0.0)
}

pub type LabelLookup<'a> = &'a (dyn Fn(&str) -> Option<String> + Send + Sync);

pub fn resolve_model_name(
    me: u64,
    mid: &str,
    mn: &str,
    label_fn: Option<LabelLookup<'_>>,
) -> String {
    let (enums, _) = load_active_pricing_overrides();
    resolve_model_name_with_enums(me, mid, mn, label_fn, &enums)
}

pub fn resolve_model_name_with_enums(
    me: u64,
    mid: &str,
    mn: &str,
    label_fn: Option<LabelLookup<'_>>,
    enums: &HashMap<u64, String>,
) -> String {
    if !mn.is_empty() {
        return mn.to_string();
    }
    if let Some(f) = label_fn {
        if !mid.is_empty()
            && let Some(l) = f(mid)
            && !l.is_empty()
        {
            return l;
        }
        if (1000..2000).contains(&me) {
            let placeholder = format!("MODEL_PLACEHOLDER_M{}", me - 1000);
            if let Some(l) = f(&placeholder)
                && !l.is_empty()
            {
                return l;
            }
        }
    }
    if let Some(n) = enums.get(&me) {
        return n.clone();
    }
    if let Some(n) = model_enum_name(me) {
        return n.to_string();
    }
    if !mid.is_empty() {
        return mid.to_string();
    }
    format!("Model({me})")
}
