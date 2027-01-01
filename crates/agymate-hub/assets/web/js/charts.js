'use strict';

(function () {
  const NS = (window.__agymate = window.__agymate || {});
  const {
    $,
    esc,
    fmtTokens,
    fmtMoney,
    fmtMsShort,
    localizeContextGroup,
    localizeGranularity,
    localizeBustReason,
    localizeCompactAdvice,
    renderEmptyState,
    fleetModelBadge,
  } = NS;
  const getState = () => NS.state || {};

function renderHeatmapCard(hm) {
  const card = $('tel-heatmap-card');
  const host = $('tel-heatmap-host');
  if (!card || !host) return;
  const days = hm?.days || [];
  if (!days.length) {
    card.hidden = true;
    return;
  }
  card.hidden = false;
  let cols = '';
  for (let i = 0; i < days.length; i += 7) {
    const colDays = days.slice(i, i + 7);
    cols += `<div class="hm-col-7">${colDays.map((d) => {
      const tip = `${d.date} · ${d.calls} 次调用 · ${fmtTokens(d.tokens)} tok · ${fmtMoney(d.costUsd)}`;
      return `<span class="hm-dot" data-l="${d.level || 0}" data-tip="${esc(tip)}"></span>`;
    }).join('')}</div>`;
  }
  host.innerHTML = cols;
  host.onmouseover = (e) => {
    const cell = e.target.closest?.('.hm-dot[data-tip]');
    if (cell && $('hm-tooltip')) $('hm-tooltip').textContent = cell.getAttribute('data-tip') || '';
  };
  host.onmouseleave = () => {
    if ($('hm-tooltip')) $('hm-tooltip').textContent = '';
  };
}

function renderTrendSVG(trend) {
  const host = $('tel-chart-host');
  const pop = $('chart-hover-pop');
  if (pop) pop.hidden = true;
  if (!trend.length) {
    host.innerHTML = renderEmptyState('暂无趋势数据', '可切换顶部时间区间（如「近7天」或「本月」）查看用量分布');
    return;
  }

  const availW = Math.max(320, (host.clientWidth || 640));
  const maxTok = Math.max(1, ...trend.map((b) => (b.inputTokens || 0) + (b.cacheTokens || 0) + (b.outputTokens || 0)));
  const H = 192;
  const padL = 68;
  const padR = 12;
  const padB = 26;
  const padT = 12;
  const chartH = H - padB - padT;
  const plotW = Math.max(220, availW - padL - padR);
  const n = trend.length;
  const minSlot = n > 24 ? 14 : 24;
  const innerW = Math.max(plotW, n * minSlot);
  const W = padL + innerW + padR;
  const slotW = innerW / Math.max(1, n);
  const barW = Math.max(9, Math.min(36, Math.round(slotW * 0.56)));

  const gridYs = [
    { y: padT, lbl: fmtTokens(maxTok) },
    { y: padT + chartH * 0.5, lbl: fmtTokens(maxTok * 0.5) },
    { y: padT + chartH, lbl: '0' },
  ];
  const gridHtml = gridYs.map((g, idx) => `
    <line x1="${padL}" y1="${g.y.toFixed(1)}" x2="${W - padR}" y2="${g.y.toFixed(1)}" stroke="${idx === 2 ? 'var(--tone-border)' : 'var(--tone-border-subtle)'}" stroke-width="1"></line>
    <text x="${padL - 8}" y="${(g.y + 4).toFixed(1)}" text-anchor="end" font-size="12" font-family="var(--tone-font-sans)" fill="var(--tone-ink-faint)" style="font-variant-numeric:tabular-nums">${esc(g.lbl)}</text>
  `).join('');

  const clipDefs = [];
  const bars = trend.map((b, i) => {
    const slotX = padL + i * slotW;
    const x = slotX + (slotW - barW) / 2;
    const tot = (b.inputTokens || 0) + (b.cacheTokens || 0) + (b.outputTokens || 0);
    const rawCache = Math.round(((b.cacheTokens || 0) / maxTok) * chartH);
    const rawIn = Math.round(((b.inputTokens || 0) / maxTok) * chartH);
    const rawOut = Math.round(((b.outputTokens || 0) / maxTok) * chartH);
    const hCache = (b.cacheTokens || 0) > 0 ? Math.max(2, rawCache) : 0;
    const hIn = (b.inputTokens || 0) > 0 ? Math.max(2, rawIn) : 0;
    const hOut = (b.outputTokens || 0) > 0 ? Math.max(2, rawOut) : 0;
    const totalH = Math.min(chartH, hCache + hIn + hOut);
    const scale = (hCache + hIn + hOut) > chartH ? chartH / (hCache + hIn + hOut) : 1;
    const sCache = hCache * scale;
    const sIn = hIn * scale;
    const sOut = hOut * scale;
    const yBase = H - padB;
    const yTop = yBase - totalH;
    const yCache = yBase - sCache;
    const yIn = yCache - sIn;
    const yOut = yIn - sOut;
    const clipId = `tb-clip-${i}`;
    if (totalH > 0) {
      clipDefs.push(`<clipPath id="${clipId}"><rect x="${x.toFixed(1)}" y="${yTop.toFixed(1)}" width="${barW}" height="${(totalH + 6).toFixed(1)}" rx="4"></rect></clipPath>`);
    }
    const maxLabels = availW < 420 ? 6 : 12;
    const showLbl = n <= maxLabels || i % Math.ceil(n / maxLabels) === 0;
    return `
      <g class="tbar" data-tbar-idx="${i}" data-x="${(x + barW / 2).toFixed(1)}">
        <rect x="${slotX.toFixed(1)}" y="${padT}" width="${slotW.toFixed(1)}" height="${chartH}" rx="4" fill="transparent"></rect>
        ${tot > 0 ? `
        <g clip-path="url(#${clipId})">
          <rect x="${x.toFixed(1)}" y="${yCache.toFixed(1)}" width="${barW}" height="${sCache.toFixed(1)}" fill="var(--c3)"></rect>
          <rect x="${x.toFixed(1)}" y="${yIn.toFixed(1)}" width="${barW}" height="${sIn.toFixed(1)}" fill="var(--c2)"></rect>
          <rect x="${x.toFixed(1)}" y="${yOut.toFixed(1)}" width="${barW}" height="${sOut.toFixed(1)}" fill="var(--c4)"></rect>
        </g>` : ''}
        ${showLbl ? `<text x="${(x + barW / 2).toFixed(1)}" y="${H - 6}" text-anchor="middle" font-size="12" font-family="var(--tone-font-sans)" fill="var(--tone-ink-faint)" style="font-variant-numeric:tabular-nums">${esc(b.label)}</text>` : ''}
      </g>`;
  }).join('');

  host.innerHTML = `<svg viewBox="0 0 ${W} ${H}" width="${W}" height="${H}" style="display:block;min-width:100%"><defs>${clipDefs.join('')}</defs>${gridHtml}${bars}</svg>`;

  const showBarTip = (g) => {
    const idx = Number(g.dataset.tbarIdx);
    const b = trend[idx];
    if (!b) return;
    const tot = (b.inputTokens || 0) + (b.cacheTokens || 0) + (b.outputTokens || 0);
    $('chart-tooltip').textContent = `${b.label} · ${b.calls || 0} 次调用 · ${fmtMoney(b.totalUsd)} · 共 ${fmtTokens(tot)}`;
    if (!pop) return;
    pop.innerHTML = `
      <div class="chart-pop-head">
        <span>${esc(b.label)}（${b.calls || 0} 次调用）</span>
        <em>${fmtMoney(b.totalUsd)}</em>
      </div>
      <div class="chart-pop-row"><span><i class="chart-swatch-cache"></i>缓存命中</span><b>${fmtTokens(b.cacheTokens)}</b></div>
      <div class="chart-pop-row"><span><i class="chart-swatch-in"></i>输入</span><b>${fmtTokens(b.inputTokens)}</b></div>
      <div class="chart-pop-row"><span><i class="chart-swatch-out"></i>输出</span><b>${fmtTokens(b.outputTokens)}</b></div>
    `;
    pop.hidden = false;
    const stageW = host.parentElement ? host.parentElement.clientWidth : availW;
    const popW = pop.offsetWidth || 184;
    const barCenter = Number(g.dataset.x || 0) - (host.scrollLeft || 0);
    const left = Math.max(6, Math.min(stageW - popW - 6, Math.round(barCenter - popW / 2)));
    pop.style.left = left + 'px';
  };

  host.querySelectorAll('.tbar').forEach((g) => {
    g.addEventListener('mouseenter', () => showBarTip(g));
    g.addEventListener('click', () => showBarTip(g));
  });
  host.addEventListener('mouseleave', () => {
    if (pop) pop.hidden = true;
    $('chart-tooltip').textContent = getState().defaultChartMeta;
  });
}

function renderFleetModelSplit(dist, labelText, profileDist) {
  const d = dist || {};
  const he = Number(d.Helium || 0);
  const ne = Number(d.Neon || 0);
  const ca = Number(d.Carbon || 0);
  const sum = he + ne + ca;
  if (sum > 0) {
    const pct = (v) => ((v * 100) / sum).toFixed(1);
    return `
      <div class="fleet-split-wrap">
        <div class="fleet-split-head">
          <span>${esc(labelText || '模型分布 (24h)')}</span>
          <div class="fleet-split-legend">
            <span class="fleet-legend-item"><i class="fleet-legend-dot helium"></i><span data-no-i18n>Helium</span> ${he}</span>
            <span class="fleet-legend-item"><i class="fleet-legend-dot neon"></i><span data-no-i18n>Neon</span> ${ne}</span>
            <span class="fleet-legend-item"><i class="fleet-legend-dot carbon"></i><span data-no-i18n>Carbon</span> ${ca}</span>
          </div>
        </div>
        <div class="fleet-split-bar" role="img" aria-label="Helium ${he}, Neon ${ne}, Carbon ${ca}">
          ${he > 0 ? `<span class="fleet-seg-helium" style="width:${pct(he)}%"></span>` : ''}
          ${ne > 0 ? `<span class="fleet-seg-neon" style="width:${pct(ne)}%"></span>` : ''}
          ${ca > 0 ? `<span class="fleet-seg-carbon" style="width:${pct(ca)}%"></span>` : ''}
        </div>
      </div>
    `;
  }
  const profEntries = Object.entries(profileDist || {}).filter(([, v]) => Number(v || 0) > 0);
  if (profEntries.length === 0) return '';
  const pSum = profEntries.reduce((acc, [, v]) => acc + Number(v || 0), 0);
  const pTitle = String(labelText || '').includes('7d') ? '任务画像 (7d)' : '任务画像 (24h)';
  return `
    <div class="fleet-split-wrap">
      <div class="fleet-split-head">
        <span>${esc(pTitle)}</span>
        <div class="fleet-split-legend">
          ${profEntries.map(([k, v], i) => `<span class="fleet-legend-item"><i class="fleet-legend-dot ${i === 0 ? 'neon' : i === 1 ? 'helium' : 'carbon'}"></i><span data-no-i18n>${esc(k)}</span> ${Number(v)}</span>`).join('')}
        </div>
      </div>
      <div class="fleet-split-bar" aria-hidden="true">
        ${profEntries.map(([, v], i) => `<span class="${i === 0 ? 'fleet-seg-neon' : i === 1 ? 'fleet-seg-helium' : 'fleet-seg-carbon'}" style="width:${((Number(v) * 100) / pSum).toFixed(1)}%"></span>`).join('')}
      </div>
    </div>
  `;
}


function render100DotGridHTML(groups, maxTok) {
  if (!Array.isArray(groups) || !groups.length || !maxTok) return '';
  const colors = {
    system: 'var(--c7)',
    custom: 'var(--c6)',
    user: 'var(--c2)',
    agent: 'var(--c1)',
    tool: 'var(--c4)',
  };
  const buckets = { system: 0, custom: 0, user: 0, agent: 0, tool: 0 };
  for (const g of groups) {
    const key = String(g.key || '').toLowerCase();
    const name = String(g.name || '').toLowerCase();
    const tok = Number(g.numTokens || 0);
    if (key === 'mcp' || key === 'skills' || key === 'rules' || key === 'subagents' || key === 'workflows' || key === 'plugins' || /mcp|技能|规则|子代理|插件/i.test(name)) buckets.custom += tok;
    else if (key === 'user' || key === 'chat' || /用户输入|对话/i.test(name)) buckets.user += tok;
    else if (key === 'agent' || key === 'thinking' || /模型|思考/i.test(name)) buckets.agent += tok;
    else if (key === 'tool_output' || /工具结果|工具输出/i.test(name)) buckets.tool += tok;
    else buckets.system += tok;
  }
  const order = [
    ['system', '系统与工具'],
    ['custom', '规则/技能/MCP'],
    ['user', '用户与对话'],
    ['agent', '模型与思考'],
    ['tool', '工具输出'],
  ];
  let counts = order.map(([k]) => (buckets[k] > 0 ? Math.max(1, Math.floor((buckets[k] / maxTok) * 100)) : 0));
  const sum = counts.reduce((a, b) => a + b, 0);
  if (sum > 100) counts = counts.map((c) => Math.floor((c * 100) / sum));
  const free = Math.max(0, 100 - counts.reduce((a, b) => a + b, 0));
  let html = '<div class="dot-grid-100">';
  counts.forEach((n, idx) => {
    const [k, label] = order[idx];
    for (let i = 0; i < n; i++) html += `<span class="dg-dot" style="background:${colors[k]}" data-tip="${esc(label)}: ${fmtTokens(buckets[k])}"></span>`;
  });
  for (let i = 0; i < free; i++) html += '<span class="dg-dot" data-tip="空闲"></span>';
  html += '</div>';
  return html;
}

// 原始 transcript 被客户端修剪后，正文仍留在 conversation_summaries.db 的
// conversations_fts 索引里。这里按分块顺序还原成可读对话稿。
function renderRestoredTranscriptHTML(detail) {
  if (!detail?.restored) return '';
  const chunks = detail.restoredChunks || [];
  if (!chunks.length) {
    return '<div class="transcript-empty">该会话正文未进入全文索引，仅保留标题与元数据。</div>';
  }
  const blocks = chunks.map((c) => `
    ${c.user ? `<div class="transcript-bubble user">
      <div class="transcript-head">用户 · 分块 ${c.index}</div>
      <pre class="transcript-pre">${esc(c.user)}</pre>
    </div>` : ''}
    ${c.agent ? `<div class="transcript-bubble agent">
      <div class="transcript-head">助手 · 分块 ${c.index}</div>
      <pre class="transcript-pre">${esc(c.agent)}</pre>
    </div>` : ''}
  `).join('');
  return `<div class="dtl-section-title">全文索引还原 · ${chunks.length} 个分块</div>
    <div class="tone-scrollbar transcript-scroll">${blocks}</div>`;
}


function renderForensicsHTML(detail) {
  const f = detail?.forensics;
  if (!f) return '';
  const gradeMap = {
    healthy: ['健康', 'ok'],
    watch: ['关注', 'warn'],
    critical: ['偏高', 'err'],
  };
  const [gradeLabel, gradeCls] = gradeMap[f.healthGrade] || gradeMap.healthy;
  const topTools = Array.isArray(f.topTools) ? f.topTools.slice(0, 5) : [];
  const maxToolTok = Math.max(1, ...topTools.map((tl) => tl.totalTokens || 0));
  const toolsSection = topTools.length ? `
    <div>
      <div class="dtl-section-title" style="margin-top:2px">最吃上下文的工具排行</div>
      <div class="forensics-tools">
        ${topTools.map((tl) => {
          const w = Math.max(4, Math.round(((tl.totalTokens || 0) / maxToolTok) * 100));
          return `
            <div class="ftool-row" title="${esc(tl.sample || tl.name)}">
              <span class="mono clip" style="color:var(--fg)">${esc(tl.name)} ×${tl.calls || 0}</span>
              <span class="ftool-bar"><i style="width:${w}%"></i></span>
              <span class="mono" style="text-align:right;color:var(--muted)">${fmtTokens(tl.totalTokens)}</span>
            </div>`;
        }).join('')}
      </div>
    </div>` : '';

  return `
    <div class="forensics-card">
      <div class="forensics-head">
        <span class="dtl-section-title" style="margin:0">上下文法医诊断</span>
        <span class="badge pill ${gradeCls}">${gradeLabel}</span>
      </div>
      <div class="forensics-metrics">
        <div class="forensics-metric">
          <span class="k">峰值上下文</span>
          <span class="v">${fmtTokens(f.peakPromptTokens)}</span>
        </div>
        <div class="forensics-metric">
          <span class="k">膨胀拐点</span>
          <span class="v${f.spikeCount > 0 ? ' warn' : ''}">${f.spikeCount || 0} 次</span>
        </div>
        <div class="forensics-metric">
          <span class="k">缓存断崖</span>
          <span class="v${f.cacheBustCount > 0 ? ' err' : ''}">${f.cacheBustCount || 0} 次</span>
        </div>
        <div class="forensics-metric">
          <span class="k">估算缓存浪费</span>
          <span class="v${f.estimatedWastedUsd >= 0.05 ? ' err' : ''}">${fmtMoney(f.estimatedWastedUsd || 0)}</span>
        </div>
      </div>
      ${f.compactRecommended ? `<div class="forensics-advice">${esc(localizeCompactAdvice(f.compactReason))}</div>` : ''}
      ${toolsSection}
    </div>`;
}

function renderExportToolbarHTML(cascadeId, instId) {
  if (!cascadeId) return '';
  return `
    <div class="export-toolbar" data-exp-cid="${esc(cascadeId)}" data-exp-inst="${esc(instId || 'all')}">
      <div class="export-toolbar-left">
        <label class="redact-toggle">
          <input type="checkbox" data-exp-redact="1" checked>
          <span>脱敏路径与密钥</span>
        </label>
      </div>
      <div class="export-toolbar-right">
        <button type="button" class="text" data-exp-act="digest">精简 Markdown</button>
        <button type="button" class="text" data-exp-act="full">完整 Markdown</button>
        <button type="button" class="text primary" data-exp-act="handoff">复制交接简报</button>
      </div>
    </div>`;
}


function renderTurnCurveAndListHTML(detail, maxTok) {
  const exportBar = renderExportToolbarHTML(detail?.cascadeId, detail?.instanceId);
  const restoredHtml = renderRestoredTranscriptHTML(detail);
  if (restoredHtml) return exportBar + restoredHtml;
  const turns = detail?.turns || [];
  if (!turns.length) return exportBar;
  const forensicsHtml = renderForensicsHTML(detail);
  const W = 440;
  const H = 98;
  const padL = 6;
  const padR = 8;
  const padT = 8;
  const padB = 20;
  const maxY = Math.max(maxTok ? maxTok * 0.25 : 0, ...turns.map((t) => t.promptTokens || 0), 1000);
  const pts = turns.map((t, i) => {
    const x = padL + (i / Math.max(1, turns.length - 1)) * (W - padL - padR);
    const y = padT + (H - padT - padB) - (Math.min(maxY, t.promptTokens || 0) / maxY) * (H - padT - padB);
    return { x, y, t };
  });
  const poly = pts.map((p) => `${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ');
  const area = `${padL},${H - padB} ${poly} ${pts[pts.length - 1].x.toFixed(1)},${H - padB}`;
  const markers = pts.filter((p) => p.t.compacted).map((p) => `<line x1="${p.x.toFixed(1)}" y1="${padT}" x2="${p.x.toFixed(1)}" y2="${H - padB}" stroke="var(--tone-ai)" stroke-dasharray="3 2" stroke-width="1"></line>`).join('');
  const dots = pts.map((p) => {
    const isBust = p.t.cacheBust && p.t.cacheBustReason !== 'compaction';
    const fill = isBust ? 'var(--tone-danger)' : p.t.compacted ? 'var(--tone-ai)' : p.t.spike ? 'var(--tone-warning)' : 'var(--accent)';
    const r = (isBust || p.t.spike) ? 3.2 : 2.1;
    const flags = [
      p.t.spike ? `膨胀 +${fmtTokens(p.t.contextDelta)}` : '',
      isBust ? `缓存断崖(${localizeBustReason(p.t.cacheBustReason)})` : '',
      p.t.compacted ? '已压缩' : '',
    ].filter(Boolean).join(' · ');
    return `<circle cx="${p.x.toFixed(1)}" cy="${p.y.toFixed(1)}" r="${r}" fill="${fill}"><title>Turn #${p.t.turn} · ${fmtTokens(p.t.promptTokens)}${p.t.tps ? ` · ${p.t.tps} t/s` : ''}${flags ? ` · ${flags}` : ''}</title></circle>`;
  }).join('');
  const curveHtml = turns.length >= 2 ? `
    <div class="dtl-section-title">上下文增长曲线（轮次 × Prompt）</div>
    <div class="curve-box">
      <svg viewBox="0 0 ${W} ${H}">
        ${markers}
        <polygon points="${area}" fill="color-mix(in srgb, var(--accent) 16%, transparent)"></polygon>
        <polyline fill="none" stroke="var(--accent)" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round" points="${poly}"></polyline>
        ${dots}
        <text x="${padL}" y="${H - 3}" font-size="12" font-family="var(--tone-font-sans)" fill="var(--muted)">Turn ${turns[0].turn}</text>
        <text x="${W - padR}" y="${H - 3}" font-size="12" font-family="var(--tone-font-sans)" text-anchor="end" fill="var(--muted)">Turn ${turns[turns.length - 1].turn} · 均速 ${detail.avgTps || '--'} t/s · 峰值 ${detail.peakTps || '--'} t/s</text>
      </svg>
    </div>` : '';

  const spikeCnt = turns.filter((t) => t.spike).length;
  const bustCnt = turns.filter((t) => t.cacheBust && t.cacheBustReason !== 'compaction').length;
  const cmpCnt = turns.filter((t) => t.compacted).length;
  const filterBar = (spikeCnt + bustCnt + cmpCnt > 0) ? `
    <div class="turn-filter-bar" role="group" aria-label="轮次筛选">
      <button type="button" class="turn-pill on" data-turn-filter="all">全部 (${turns.length})</button>
      ${spikeCnt > 0 ? `<button type="button" class="turn-pill" data-turn-filter="spike">膨胀拐点 (${spikeCnt})</button>` : ''}
      ${bustCnt > 0 ? `<button type="button" class="turn-pill" data-turn-filter="bust">缓存断崖 (${bustCnt})</button>` : ''}
      ${cmpCnt > 0 ? `<button type="button" class="turn-pill" data-turn-filter="compact">压缩点 (${cmpCnt})</button>` : ''}
    </div>` : '';

  const listHtml = `
    <div class="dtl-section-title">每轮调用与速度审计（共 ${turns.length} 轮）</div>
    ${filterBar}
    <div class="turn-acc-list">
      ${turns.slice().reverse().slice(0, 24).map((t) => {
        const delta = t.contextDelta > 0 ? `+${fmtTokens(t.contextDelta)}` : (t.contextDelta < 0 ? fmtTokens(t.contextDelta) : '0');
        const isBust = t.cacheBust && t.cacheBustReason !== 'compaction';
        const tagsHtml = [
          t.spike ? '<span class="turn-tag spike">膨胀</span>' : '',
          isBust ? `<span class="turn-tag bust">断崖 · ${esc(localizeBustReason(t.cacheBustReason))}</span>` : '',
          t.compacted ? '<span class="turn-tag compact">压缩</span>' : '',
        ].filter(Boolean).join('');
        const toolsHtml = (t.tools || []).map((tl) => `<div class="dtl-tool-row"><span class="mono dtl-tool-name">${esc(tl.name)}</span><span class="dtl-tool-sum">${esc(tl.summary || '')}</span><span class="tabular">${tl.tokens ? fmtTokens(tl.tokens) : ''}</span></div>`).join('');
        return `
          <details class="turn-acc" data-t-spike="${t.spike ? '1' : '0'}" data-t-bust="${isBust ? '1' : '0'}" data-t-compact="${t.compacted ? '1' : '0'}">
            <summary>
              <span class="mono muted-text">#${t.turn}</span>
              <span class="dtl-turn-title">${esc(t.userSnippet || t.modelName || '模型生成')}${tagsHtml}</span>
              <span class="mono ${t.spike ? 'warn-text' : 'muted-text'}">${esc(delta)}</span>
              <span class="mono dtl-turn-tps">${t.tps > 0 ? `${t.tps.toFixed(1)} t/s` : '--'}</span>
              <span class="mono muted-text">${fmtMsShort(t.ttftMs)}</span>
            </summary>
            <div class="t-body">
              <div class="dtl-turn-meta">
                <span>输入/缓存：<b>${fmtTokens(t.inputTokens)} / ${fmtTokens(t.cacheTokens)}</b>（命中 ${Math.round(t.cacheHitPct || 0)}%）</span>
                <span>输出(思/答)：<b>${fmtTokens(t.thinkingTokens)} / ${fmtTokens(t.responseTokens)}</b></span>
                <span>TTFT/流式：<b>${fmtMsShort(t.ttftMs)} / ${fmtMsShort(t.streamMs)}</b></span>
                <span>费用：<b class="ok">${fmtMoney(t.costUsd)}</b>${t.wastedUsd >= 0.01 ? ` · 浪费 <b class="err">${fmtMoney(t.wastedUsd)}</b>` : ''}</span>
              </div>
              ${toolsHtml}
            </div>
          </details>`;
      }).join('')}
    </div>`;
  return exportBar + forensicsHtml + curveHtml + listHtml;
}


  Object.assign(NS, {
    renderHeatmapCard,
    renderTrendSVG,
    renderFleetModelSplit,
    render100DotGridHTML,
    renderRestoredTranscriptHTML,
    renderForensicsHTML,
    renderExportToolbarHTML,
    renderTurnCurveAndListHTML,
  });
})();
