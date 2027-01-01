//! Zero-copy Protobuf wire parser for Antigravity SQLite `steps` and `gen_metadata` blobs,
//! plus the full `MODEL_ENUM_NAMES` mapping table.

/// Complete mapping of known Antigravity protobuf model enum IDs to display names.
pub const MODEL_ENUM_NAMES: &[(u64, &str)] = &[
    (326, "Gemini 3.8 Flash"),
    (1026, "Claude Opus 4.6 (Thinking)"),
    (1035, "Claude Sonnet 4.6 (Thinking)"),
    (1037, "Gemini 3.1 Pro (High)"),
    (1318, "Gemini 3.8 Flash (High)"),
    (1319, "Gemini 3.8 Flash (Medium)"),
    (1320, "Gemini 3.8 Flash (Low)"),
    (1322, "Gemini 3.8 Flash Tiered"),
    (1400, "Claude Opus 5.5 (Low)"),
    (1401, "Claude Opus 5.5 (Medium)"),
    (1402, "Claude Opus 5.5 (High)"),
    (1403, "Claude Sonnet 5.5 (Low)"),
    (1404, "Claude Sonnet 5.5 (Medium)"),
    (1405, "Claude Sonnet 5.5 (High)"),
    (1417, "Gemini 4 Argon (High)"),
    (1418, "Gemini 4 Argon (Medium)"),
    (1419, "Gemini 4 Argon (Low)"),
    (1427, "Gemini 4 Carbon (High)"),
    (1428, "Gemini 4 Carbon (Medium)"), // alternate/legacy enum ID
    (1437, "Gemini 4 Carbon (Medium)"),
    (1438, "Gemini 4 Carbon (Low)"),
    (1525, "Gemini 4 Hydrogen (High)"),
    (1526, "Gemini 4 Hydrogen (Medium)"),
    (1527, "Gemini 4 Hydrogen (Low)"),
    (1528, "Gemini 4 Hydrogen (XHigh)"),
    (1530, "Gemini 4 Hydrogen (High)"), // alternate/legacy enum ID
    (1532, "Gemini 4 Neon (High)"),
    (1533, "Gemini 4 Neon (Medium)"),
    (1534, "Gemini 4 Neon (Low)"),
    (1535, "Gemini 4 Neon (XHigh)"),
    (1537, "Orchestrator (Neon)"),
    (1667, "Orchestrator (Carbon)"),
    (1669, "Gemini Flash"),
    (1681, "Orchestrator (Argon)"),
];

/// Looks up a built-in display name for a model enum ID.
pub fn model_enum_name(id: u64) -> Option<&'static str> {
    MODEL_ENUM_NAMES
        .binary_search_by_key(&id, |&(k, _)| k)
        .ok()
        .map(|idx| MODEL_ENUM_NAMES[idx].1)
}

/// Decodes a base-128 Protobuf varint starting at `offset`.
/// Returns `Some((value, next_offset))` on success, or `None` on truncated/overflow input.
#[inline]
pub fn parse_varint(data: &[u8], mut i: usize) -> Option<(u64, usize)> {
    let mut val = 0u64;
    let mut shift = 0u32;
    let n = data.len();
    while i < n {
        let b = data[i];
        i += 1;
        val |= ((b & 0x7F) as u64) << shift;
        if (b & 0x80) == 0 {
            return Some((val, i));
        }
        shift += 7;
        if shift >= 64 {
            return None;
        }
    }
    None
}

/// Zero-copy Protobuf wire iterator. Calls `f(field_num, wire_type, varint_val, raw_bytes)`
/// for each field. Returning `false` stops scanning immediately.
#[inline]
pub fn walk_proto_fields<'a, F>(data: &'a [u8], mut f: F)
where
    F: FnMut(u64, u8, u64, &'a [u8]) -> bool,
{
    let mut i = 0usize;
    let n = data.len();
    while i < n {
        let Some((tag, next)) = parse_varint(data, i) else {
            return;
        };
        if tag == 0 {
            return;
        }
        i = next;
        let fnum = tag >> 3;
        let wt = (tag & 7) as u8;
        match wt {
            0 => {
                let Some((val, next_v)) = parse_varint(data, i) else {
                    return;
                };
                i = next_v;
                if !f(fnum, wt, val, &[]) {
                    return;
                }
            }
            1 => {
                if i + 8 > n {
                    return;
                }
                let raw = &data[i..i + 8];
                i += 8;
                if !f(fnum, wt, 0, raw) {
                    return;
                }
            }
            2 => {
                let Some((ln, next_l)) = parse_varint(data, i) else {
                    return;
                };
                i = next_l;
                if ln > (n - i) as u64 {
                    return;
                }
                let end = i + ln as usize;
                let raw = &data[i..end];
                i = end;
                if !f(fnum, wt, 0, raw) {
                    return;
                }
            }
            5 => {
                if i + 4 > n {
                    return;
                }
                let raw = &data[i..i + 4];
                i += 4;
                if !f(fnum, wt, 0, raw) {
                    return;
                }
            }
            _ => return,
        }
    }
}

/// Returns the first varint value for `target` field number, or `0`.
pub fn proto_first_varint(data: &[u8], target: u64) -> u64 {
    let mut out = 0u64;
    walk_proto_fields(data, |fn_num, wt, v, _| {
        if fn_num == target {
            if wt == 0 {
                out = v;
            }
            return false;
        }
        true
    });
    out
}

/// Returns `Some(val)` if `target` field number is present as a varint.
pub fn proto_opt_varint(data: &[u8], target: u64) -> Option<u64> {
    let mut out = None;
    walk_proto_fields(data, |fn_num, wt, v, _| {
        if fn_num == target {
            if wt == 0 {
                out = Some(v);
            }
            return false;
        }
        true
    });
    out
}

/// Returns the first raw byte slice for `target` field number (wire types 1, 2, or 5).
pub fn proto_first_bytes<'a>(data: &'a [u8], target: u64) -> &'a [u8] {
    let mut out: &'a [u8] = &[];
    walk_proto_fields(data, |fn_num, wt, _, raw| {
        if fn_num == target {
            if matches!(wt, 1 | 2 | 5) {
                out = raw;
            }
            return false;
        }
        true
    });
    out
}

/// Returns the first UTF-8 string (lossy if invalid UTF-8) for `target` field number.
pub fn proto_first_string(data: &[u8], target: u64) -> String {
    let b = proto_first_bytes(data, target);
    if b.is_empty() {
        String::new()
    } else {
        String::from_utf8_lossy(b).into_owned()
    }
}

/// Parses a `google.protobuf.Duration` submessage (field 1 = seconds, field 2 = nanos) into milliseconds.
pub fn parse_proto_duration_ms(data: &[u8]) -> i64 {
    if data.is_empty() {
        return 0;
    }
    let mut sec = 0i64;
    let mut nanos = 0i64;
    let mut got_sec = false;
    let mut got_nanos = false;
    walk_proto_fields(data, |fn_num, wt, v, _| {
        if wt != 0 {
            return true;
        }
        if fn_num == 1 && !got_sec {
            sec = v as i64;
            got_sec = true;
        } else if fn_num == 2 && !got_nanos {
            nanos = v as i64;
            got_nanos = true;
        }
        !(got_sec && got_nanos)
    });
    if !(0..=86_400).contains(&sec) || !(0..1_000_000_000).contains(&nanos) {
        return 0;
    }
    let ms = sec * 1000 + (nanos + 500_000) / 1_000_000;
    ms.max(0)
}

/// Decoded `Usage` protobuf submessage (fields 1, 2, 3, 5, 7, 8, 9, 10).
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct ProtoUsageFields {
    pub model_enum: u64,
    pub input: i64,
    pub output: i64,
    pub cache: i64,
    pub bot_id: String,
    pub ts: i64,
    pub thinking: i64,
    pub resp: i64,
}

/// Zero-copy parser for the `Usage` protobuf message (fields 1, 2, 3, 5, 7, 8, 9, 10).
pub fn parse_usage_proto(data: &[u8]) -> ProtoUsageFields {
    let mut u = ProtoUsageFields::default();
    let mut seen = 0u16;
    const BIT_ENUM: u16 = 1 << 0;
    const BIT_IN: u16 = 1 << 1;
    const BIT_OUT: u16 = 1 << 2;
    const BIT_CACHE: u16 = 1 << 3;
    const BIT_BOT: u16 = 1 << 4;
    const BIT_TS: u16 = 1 << 5;
    const BIT_THINK: u16 = 1 << 6;
    const BIT_RESP: u16 = 1 << 7;
    const ALL_BITS: u16 =
        BIT_ENUM | BIT_IN | BIT_OUT | BIT_CACHE | BIT_BOT | BIT_TS | BIT_THINK | BIT_RESP;

    walk_proto_fields(data, |fn_num, wt, v, raw| {
        match fn_num {
            1 if (seen & BIT_ENUM) == 0 => {
                seen |= BIT_ENUM;
                if wt == 0 {
                    u.model_enum = v;
                }
            }
            2 if (seen & BIT_IN) == 0 => {
                seen |= BIT_IN;
                if wt == 0 {
                    u.input = v as i64;
                }
            }
            3 if (seen & BIT_OUT) == 0 => {
                seen |= BIT_OUT;
                if wt == 0 {
                    u.output = v as i64;
                }
            }
            5 if (seen & BIT_CACHE) == 0 => {
                seen |= BIT_CACHE;
                if wt == 0 {
                    u.cache = v as i64;
                }
            }
            7 if (seen & BIT_BOT) == 0 => {
                seen |= BIT_BOT;
                if !raw.is_empty() {
                    u.bot_id = String::from_utf8_lossy(raw).into_owned();
                }
            }
            8 if (seen & BIT_TS) == 0 => {
                seen |= BIT_TS;
                if wt == 0 {
                    u.ts = v as i64;
                }
            }
            9 if (seen & BIT_THINK) == 0 => {
                seen |= BIT_THINK;
                if wt == 0 {
                    u.thinking = v as i64;
                }
            }
            10 if (seen & BIT_RESP) == 0 => {
                seen |= BIT_RESP;
                if wt == 0 {
                    u.resp = v as i64;
                }
            }
            _ => {}
        }
        seen != ALL_BITS
    });
    u
}

/// Decoded `steps.metadata` protobuf message.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct DecodedStepMetadata {
    pub timestamp: i64,
    pub tool_name: String,
    pub tool_args_json: String,
    pub usage: Option<ProtoUsageFields>,
    pub gen_index: Option<i32>,
    pub tool_tokens: i64,
}

/// Decodes `steps.metadata` zero-copy.
pub fn decode_step_metadata(meta: &[u8]) -> DecodedStepMetadata {
    let mut out = DecodedStepMetadata::default();
    let mut b1: &[u8] = &[];
    let mut b4: &[u8] = &[];
    let mut b9: &[u8] = &[];
    let mut b20: &[u8] = &[];
    let mut got1 = false;
    let mut got4 = false;
    let mut got9 = false;
    let mut got20 = false;
    let mut got23 = false;

    walk_proto_fields(meta, |fn_num, wt, v, raw| {
        match fn_num {
            1 if wt == 2 && !got1 => {
                b1 = raw;
                got1 = true;
            }
            4 if wt == 2 && !got4 => {
                b4 = raw;
                got4 = true;
            }
            9 if wt == 2 && !got9 => {
                b9 = raw;
                got9 = true;
            }
            20 if wt == 2 && !got20 => {
                b20 = raw;
                got20 = true;
            }
            23 if wt == 0 && !got23 => {
                out.tool_tokens = v as i64;
                got23 = true;
            }
            _ => {}
        }
        !(got1 && got4 && got9 && got20 && got23)
    });

    if !b1.is_empty() {
        out.timestamp = proto_first_varint(b1, 1) as i64;
    }
    if !b4.is_empty() {
        out.tool_name = proto_first_string(b4, 2);
        out.tool_args_json = proto_first_string(b4, 3);
    }
    if !b9.is_empty() {
        out.usage = Some(parse_usage_proto(b9));
    }
    if !b20.is_empty() {
        out.gen_index = proto_opt_varint(b20, 3).map(|v| v as i32);
    }
    out
}

/// Decoded `steps.step_payload` for step types 14 (USER_INPUT), 15 (PLANNER_RESPONSE), 23 (CHECKPOINT).
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum DecodedStepPayload {
    UserInput {
        text: String,
    },
    PlannerResponse {
        text: String,
    },
    Checkpoint {
        index: i32,
        start_step: i32,
        end_step: i32,
        intent: String,
    },
    None,
}

/// Decodes `steps.step_payload` based on `step_type` (14, 15, 23).
pub fn decode_step_payload(step_type: i32, payload: &[u8]) -> DecodedStepPayload {
    if payload.is_empty() {
        return DecodedStepPayload::None;
    }
    match step_type {
        14 => {
            let u_bytes = proto_first_bytes(payload, 19);
            if u_bytes.is_empty() {
                return DecodedStepPayload::None;
            }
            DecodedStepPayload::UserInput {
                text: proto_first_string(u_bytes, 2),
            }
        }
        15 => {
            let p_bytes = proto_first_bytes(payload, 20);
            if p_bytes.is_empty() {
                return DecodedStepPayload::None;
            }
            DecodedStepPayload::PlannerResponse {
                text: proto_first_string(p_bytes, 1),
            }
        }
        23 => {
            let c_bytes = proto_first_bytes(payload, 30);
            if c_bytes.is_empty() {
                return DecodedStepPayload::None;
            }
            DecodedStepPayload::Checkpoint {
                index: proto_first_varint(c_bytes, 1) as i32,
                start_step: proto_first_varint(c_bytes, 11) as i32,
                end_step: proto_first_varint(c_bytes, 12) as i32,
                intent: proto_first_string(c_bytes, 4),
            }
        }
        _ => DecodedStepPayload::None,
    }
}

/// Decoded `gen_metadata.data` protobuf message.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct DecodedGenMetadata {
    pub model_enum: u64,
    pub model_id: String,
    pub model_name: String,
    pub usage: ProtoUsageFields,
    pub ttft_ms: i64,
    pub stream_ms: i64,
    pub last_step_index: Option<i32>,
}

/// Decodes `gen_metadata.data` zero-copy. Returns `None` if outer field 1 is absent.
pub fn decode_gen_metadata(blob: &[u8]) -> Option<DecodedGenMetadata> {
    let b1 = proto_first_bytes(blob, 1);
    if b1.is_empty() {
        return None;
    }
    let mut out = DecodedGenMetadata::default();
    let mut b4: &[u8] = &[];
    let mut b11: &[u8] = &[];
    let mut b12: &[u8] = &[];
    let mut got_me = false;
    let mut got_b4 = false;
    let mut got_b11 = false;
    let mut got_b12 = false;
    let mut got_mid = false;
    let mut got_mn = false;

    walk_proto_fields(b1, |fn_num, wt, v, raw| {
        match fn_num {
            3 if !got_me => {
                got_me = true;
                if wt == 0 {
                    out.model_enum = v;
                }
            }
            4 if !got_b4 => {
                got_b4 = true;
                if wt == 2 {
                    b4 = raw;
                }
            }
            11 if !got_b11 => {
                got_b11 = true;
                if wt == 2 {
                    b11 = raw;
                }
            }
            12 if !got_b12 => {
                got_b12 = true;
                if wt == 2 {
                    b12 = raw;
                }
            }
            19 if !got_mid => {
                got_mid = true;
                if wt == 2 && !raw.is_empty() {
                    out.model_id = String::from_utf8_lossy(raw).into_owned();
                }
            }
            20 if wt == 2 && !raw.is_empty() => {
                let mut k: &[u8] = &[];
                let mut val: &[u8] = &[];
                let mut got_k = false;
                let mut got_v = false;
                walk_proto_fields(raw, |kfn, kwt, _, kraw| {
                    if kwt != 2 {
                        return true;
                    }
                    if kfn == 1 && !got_k {
                        k = kraw;
                        got_k = true;
                    } else if kfn == 2 && !got_v {
                        val = kraw;
                        got_v = true;
                    }
                    !(got_k && got_v)
                });
                if k == b"last_step_index"
                    && let Ok(s) = std::str::from_utf8(val)
                    && let Ok(idx) = s.trim().parse::<i32>()
                {
                    out.last_step_index = Some(idx);
                }
            }
            21 if !got_mn => {
                got_mn = true;
                if wt == 2 && !raw.is_empty() {
                    out.model_name = String::from_utf8_lossy(raw).into_owned();
                }
            }
            _ => {}
        }
        true
    });

    if !b4.is_empty() {
        out.usage = parse_usage_proto(b4);
    }
    if out.model_enum == 0 {
        out.model_enum = out.usage.model_enum;
    }
    out.ttft_ms = parse_proto_duration_ms(b11);
    out.stream_ms = parse_proto_duration_ms(b12);
    Some(out)
}

#[cfg(test)]
pub(crate) mod test_encode {
    pub fn push_varint(buf: &mut Vec<u8>, mut val: u64) {
        loop {
            let mut b = (val & 0x7F) as u8;
            val >>= 7;
            if val != 0 {
                b |= 0x80;
            }
            buf.push(b);
            if val == 0 {
                break;
            }
        }
    }

    pub fn push_field_varint(buf: &mut Vec<u8>, field_num: u64, val: u64) {
        push_varint(buf, field_num << 3);
        push_varint(buf, val);
    }

    pub fn push_field_bytes(buf: &mut Vec<u8>, field_num: u64, payload: &[u8]) {
        push_varint(buf, (field_num << 3) | 2);
        push_varint(buf, payload.len() as u64);
        buf.extend_from_slice(payload);
    }

    pub fn push_field_string(buf: &mut Vec<u8>, field_num: u64, s: &str) {
        push_field_bytes(buf, field_num, s.as_bytes());
    }
}
