'use strict';

(function () {
  const NS = (window.__agymate = window.__agymate || {});
  const {
    $,
    esc,
    shellQuote,
    activeLocale,
    isEnglishUI,
    fmtTokens,
    fmtBytes,
    fmtMsShort,
    fmtMoney,
    fmtResetShort,
    fmtResetLeft,
    fmtDurationZh,
    fmtDockSec,
    fmtFleetDir,
    fmtDeadlineCountdown,
    fmtCpTime,
    localizeUpdaterIssue,
    renderEmptyState,
    RING_C,
    renderRingItem,
    fleetModelBadge,
    fleetStatusBadge,
    renderFleetModelSplit,
  } = NS;
  const getState = () => NS.state || {};
  const getRenderFp = () => NS.renderFp || {};

// ---- 视图 2：账单与趋势 ----
NS.telReqSeq = NS.telReqSeq || 0;

function buildUpdaterCardHtml(mode) {
  const u = getState().updater;
  const isSettings = mode === 'settings';
  if (!u) {
    if (!isSettings || !getState().updaterError) return '';
    return `
      <div class="updater-card is-ok">
        <div class="updater-head">
          <div class="updater-head-left">
            <b>AGY 更新助手</b>
            <span class="badge">暂不可用</span>
            <span class="updater-meta">${esc(getState().updaterError)}</span>
          </div>
          <div class="updater-acts">
            <button type="button" class="text ghost" data-updater-act="refresh">重新检测</button>
          </div>
        </div>
      </div>
    `;
  }
  if (u.supported === false) {
    if (!isSettings) return '';
    return `
      <div class="updater-card is-ok">
        <div class="updater-head">
          <div class="updater-head-left">
            <b>AGY 更新助手</b>
            <span class="badge">当前环境不支持</span>
          </div>
          <div class="updater-acts">
            <button type="button" class="text ghost" data-updater-act="refresh">重新检测</button>
          </div>
        </div>
      </div>
    `;
  }

  const issues = Array.isArray(u.issues) ? u.issues : [];
  const hasMismatch = !!u.ownershipMismatch;
  const hasUpdate = !!u.updateAvailable && u.sha512Valid && u.state !== 'corrupted_pending';
  const actionableIssues = issues.filter((it) => {
    if (!it) return false;
    const sev = String(it.severity || '').toLowerCase();
    if (sev === 'info' && !hasUpdate && !hasMismatch) return false;
    return true;
  });
  const hasErrorIssue = actionableIssues.some((it) => it.severity === 'error' || it.severity === 'critical');
  const needsAttention = hasMismatch || hasUpdate || actionableIssues.length > 0;
  if (!isSettings && !needsAttention) return '';
  const toneCls = (hasMismatch || hasErrorIssue) ? 'is-err' : (needsAttention ? 'is-warn' : 'is-ok');

  let statusBadge = '<span class="badge ok">已是最新</span>';
  if (hasMismatch) statusBadge = '<span class="badge err">目录属主异常</span>';
  else if (hasUpdate) statusBadge = '<span class="badge warn">发现新版本</span>';
  else if (actionableIssues.length > 0) statusBadge = `<span class="badge warn">待处理 (${actionableIssues.length})</span>`;

  const verParts = [];
  if (u.installedVersion) verParts.push(`当前 v${u.installedVersion}`);
  else if (u.appExists === false) verParts.push('未检测到 Antigravity.app');
  if (u.pendingExists && u.pendingVersion) {
    const sizeTxt = Number(u.pendingSizeBytes || 0) > 0 ? ` (${fmtBytes(u.pendingSizeBytes)})` : '';
    verParts.push(`待装 v${u.pendingVersion}${sizeTxt}`);
  }
  if (u.ownerName) {
    verParts.push(hasMismatch && u.currentUser ? `属主 ${u.ownerName} ≠ ${u.currentUser}` : `属主 ${u.ownerName}`);
  }
  const shaBadge = u.pendingExists
    ? (u.sha512Valid === false
      ? '<span class="badge err">校验失败</span>'
      : (u.sha512Valid === true ? '<span class="badge ok">SHA-512 已校验</span>' : ''))
    : '';

  const issueItems = [];
  if (hasMismatch) {
    const ownerTxt = u.ownerName || 'root:wheel';
    const userTxt = u.currentUser || '当前用户';
    issueItems.push(`
      <div class="updater-issue-item">
        <strong>应用归属 ${esc(ownerTxt)}，可能影响自动更新</strong>
        <span>可直接更新或单独修复属主为 ${esc(userTxt)}，原应用将保留备份。</span>
      </div>
    `);
  }
  actionableIssues.forEach((it) => {
    const loc = localizeUpdaterIssue(it);
    if (!loc.summary && !loc.hint) return;
    issueItems.push(`
      <div class="updater-issue-item">
        ${loc.summary ? `<strong>${esc(loc.summary)}</strong>` : ''}
        ${loc.hint ? `<span>${esc(loc.hint)}</span>` : ''}
      </div>
    `);
  });

  const cmdHtml = (needsAttention && u.fixCommand)
    ? `<div class="updater-cmd-row">
        <pre class="dock-alert-cmd mono" data-no-i18n><code>${esc(u.fixCommand)}</code></pre>
        <button type="button" class="text ghost" data-updater-act="copy-cmd">复制命令</button>
      </div>`
    : '';

  const acts = [];
  if (hasMismatch) {
    acts.push(`<button type="button" class="text ${hasUpdate ? '' : 'primary'}" data-updater-act="fix-permissions">修复目录权限</button>`);
  }
  if (hasUpdate) {
    acts.push('<button type="button" class="text primary" data-updater-act="apply">一键安全更新</button>');
  }
  acts.push('<button type="button" class="text ghost" data-updater-act="refresh">重新检测</button>');

  return `
    <div class="updater-card ${toneCls}">
      <div class="updater-head">
        <div class="updater-head-left">
          <b>AGY 更新助手</b>
          ${statusBadge}
          ${shaBadge}
          ${verParts.length ? `<span class="updater-meta mono" data-no-i18n>${esc(verParts.join(' · '))}</span>` : ''}
        </div>
        <div class="updater-acts">${acts.join('')}</div>
      </div>
      ${issueItems.length ? `<div class="updater-issues">${issueItems.join('')}</div>` : ''}
      ${cmdHtml}
    </div>
  `;
}


function renderDockRadar(dockSnap, accounts, fleetSnap) {
  if (typeof NS.syncDockNavBadge === 'function') NS.syncDockNavBadge(dockSnap);
  const host = $('dock-radar-host');
  if (!host) return;
  const fl = fleetSnap || getState().fleet || null;
  const fleetActive = Number(fl?.activeCount || 0);
  const fleetRuns24 = Number(fl?.totalRuns24h || 0);
  const hasFleetSignal = Boolean(fl && fl.available && (fleetActive > 0 || fleetRuns24 > 0));
  if ((!dockSnap || !dockSnap.platform?.supported) && !hasFleetSignal) {
    host.innerHTML = '';
    return;
  }
  const running = Math.max((dockSnap?.runningTasks || []).length, fleetActive);
  const queued = (dockSnap?.queuedTasks || []).length;
  const attn = (dockSnap?.runningTasks || []).filter((t) => t.app_state === 'needs_attention').length;
  const paused = !!dockSnap?.health?.paused;
  const idleSlots = Number(dockSnap?.pool?.idle || 0);
  const totalSlots = Number(dockSnap?.pool?.total || 0);
  const warnPct = Number(getState().config?.quotaWarnPct || 20);
  let hasLowQuota = false;
  for (const a of accounts || []) {
    for (const b of a.buckets || []) {
      if (!b.disabled && Number(b.remainingPct) <= warnPct) {
        hasLowQuota = true;
        break;
      }
    }
    if (hasLowQuota) break;
  }

  if (!paused && running === 0 && queued === 0 && !hasFleetSignal && !(hasLowQuota && idleSlots > 0)) {
    if (getRenderFp().dockRadar !== 'off') {
      getRenderFp().dockRadar = 'off';
      host.innerHTML = '';
    }
    return;
  }

  const fleetRate = fleetRuns24 > 0 ? `${Number(fl.successRate || 0).toFixed(0)}%` : '';
  const fleetLat = Number(fl?.avgLatencySec || 0) > 0 ? fmtDockSec(fl.avgLatencySec) : '';
  const dockFp = [paused ? 1 : 0, running, queued, attn, idleSlots, totalSlots, hasLowQuota ? 1 : 0, dockSnap?.health?.pause?.reason || '', fleetRuns24, fleetRate, fleetLat].join('|');
  if (getRenderFp().dockRadar === dockFp) return;
  getRenderFp().dockRadar = dockFp;

  let cls = '';
  let pill = `<span class="badge pill ok"><i class="b-dot"></i>空闲 ${idleSlots} 槽</span>`;
  let msg = `主配额偏低，可将单测/文档/局部修改卸载至 Gemini.app 后台执行`;
  if (paused) {
    cls = ' err';
    pill = `<span class="badge pill err"><i class="b-dot"></i>停工熔断</span>`;
    msg = `连续同类失败触发保护（${dockSnap.health?.pause?.reason || '已暂停'}）`;
  } else if (attn > 0) {
    cls = ' warn';
    pill = `<span class="badge pill warn"><i class="b-dot"></i>等待确认 ${attn}</span>`;
    msg = `有 ${attn} 个后台任务正等待人工确认，请检查 Gemini.app`;
  } else if (running > 0 || queued > 0 || hasFleetSignal) {
    pill = running > 0
      ? `<span class="badge pill ok"><i class="b-dot"></i>运行 ${running}${queued ? ` · 排队 ${queued}` : ''}</span>`
      : `<span class="badge pill ok"><i class="b-dot"></i>空闲</span>`;
    const parts = [];
    if (totalSlots > 0) parts.push(`槽位空闲 ${idleSlots}/${totalSlots}`);
    if (fleetRuns24 > 0) parts.push(`24h ${fleetRuns24} 次${fleetRate ? ` (${fleetRate})` : ''}`);
    if (fleetLat) parts.push(`均值 ${fleetLat}`);
    msg = parts.join(' · ') || '子代理就绪';
  }

  host.innerHTML = `
    <div class="dock-radar-card${cls}">
      <div class="dock-radar-left">
        <b>子代理</b>
        ${pill}
        <span class="dock-radar-meta">${esc(msg)}</span>
      </div>
      <div class="acts">
        ${paused ? '<button type="button" class="text" data-dock-radar-act="resume">恢复派发</button>' : ''}
        <button type="button" class="text ghost" data-dock-radar-act="open">进入子代理</button>
      </div>
    </div>
  `;
}


function renderDockFleet() {
  const fl = getState().fleet || getState().overview?.geminiDockFleet;
  const metaHost = $('dock-fleet-meta');
  const summaryHost = $('dock-fleet-summary');
  const tasksHost = $('dock-fleet-tasks');
  if (!summaryHost || !tasksHost) return;

  if (!fl || !fl.available) {
    if (metaHost) {
      metaHost.innerHTML = `<span class="badge">空闲</span>${fl?.stateDir ? `<span class="badge mono" data-no-i18n>${esc(fl.stateDir)}</span>` : ''}<button type="button" class="text ghost" data-fleet-act="refresh">刷新遥测</button>`;
    }
    summaryHost.innerHTML = '';
    tasksHost.innerHTML = renderEmptyState('暂无 Dock 任务记录');
    return;
  }

  const active = Number(fl.activeCount || 0);
  const runs24 = Number(fl.totalRuns24h || 0);
  const runs7d = Number(fl.totalRuns7d || 0);
  const rate = runs24 > 0 ? `${Number(fl.successRate || 0).toFixed(1)}%` : '--';
  const lat = Number(fl.avgLatencySec || 0) > 0 ? fmtDockSec(fl.avgLatencySec) : '--';
  const fb = Number(fl.fallbackCount || 0);
  const dist = runs24 > 0 ? fl.modelDistribution : (fl.window7d?.modelDistribution || fl.modelDistribution || {});
  const profDist = runs24 > 0 ? (fl.window24h?.profileDistribution || fl.profileDistribution) : (fl.window7d?.profileDistribution || fl.profileDistribution);
  const splitLabel = runs24 > 0 ? '模型分布 (24h)' : '模型分布 (7d)';

  if (metaHost) {
    const pill = active > 0
      ? `<span class="badge pill accent"${fl.stateDir ? ` data-tip="${esc(fl.stateDir)}"` : ''}><i class="b-dot"></i>运行 ${active}</span>`
      : `<span class="badge pill ok"${fl.stateDir ? ` data-tip="${esc(fl.stateDir)}"` : ''}><i class="b-dot"></i>空闲</span>`;
    metaHost.innerHTML = `${pill}<button type="button" class="text ghost" data-fleet-act="refresh">刷新遥测</button>`;
  }

  const fmtShortBatchId = (rawId, prefix = '') => {
    const s = String(rawId || '').trim();
    if (!s) return prefix || 'batch';
    const norm = prefix && !s.toLowerCase().startsWith(`${prefix.toLowerCase()}-`) && !s.toLowerCase().startsWith(`${prefix.toLowerCase()}:`)
      ? `${prefix}-${s}`
      : s;
    const m = norm.match(/^([a-zA-Z]+)[-_:]\d{8}[-_](\d{2})(\d{2})\d{2}(?:[-_].*)?$/);
    if (m) return `${m[1]} ${m[2]}:${m[3]}`;
    const m2 = norm.match(/^([a-zA-Z]+)[-_:](\d{4})(\d{2})(\d{2})[-_](.+)$/);
    if (m2) return `${m2[1]} ${m2[3]}-${m2[4]}`;
    const m3 = norm.match(/^([a-zA-Z]+)[-_:](\S+)$/);
    if (m3 && norm.length > 18) return `${m3[1]} ${m3[2].slice(0, 6)}…${m3[2].slice(-4)}`;
    if (norm.length > 18) return `${norm.slice(0, 8)}…${norm.slice(-4)}`;
    return norm;
  };

  const activeBatches = fl.activeBatches || [];
  const recentBatches = (fl.recentBatches || []).slice(0, 3);
  const activeSwarms = (fl.activeSwarms || []).filter((sw) => sw.activeNodes > 0 || sw.status === 'running');
  const activeGroupCount = activeBatches.length + activeSwarms.length;
  const batchesHtml = (activeBatches.length > 0 || activeSwarms.length > 0 || recentBatches.length > 0)
    ? `<div class="fleet-batches-bar">
        ${activeBatches.map((b) => {
          const fullId = String(b.batchId || 'batch');
          return `<span class="badge accent mono" data-no-i18n title="${esc(fullId)}" data-tip="${esc(fullId)}">${esc(fmtShortBatchId(fullId))} · ${b.done}/${b.total}</span>`;
        }).join('')}
        ${activeSwarms.map((sw) => {
          const fullId = `swarm:${sw.runId || ''}`;
          return `<span class="badge accent mono" data-no-i18n title="${esc(fullId)}" data-tip="${esc(fullId)}">${esc(fmtShortBatchId(sw.runId, 'swarm'))} · ${sw.doneNodes}/${sw.totalNodes}</span>`;
        }).join('')}
        ${activeBatches.length === 0 ? recentBatches.map((b) => {
          const fullId = String(b.batchId || b.id || 'batch');
          return `<span class="badge mono" data-no-i18n title="${esc(fullId)}" data-tip="${esc(fullId)}">${esc(fmtShortBatchId(fullId))} · ${b.done ?? b.completed ?? 0}/${b.total ?? 0}</span>`;
        }).join('') : ''}
      </div>`
    : '';

  summaryHost.innerHTML = `
    <div class="fleet-summary-panel">
      <div class="fleet-metrics">
        <div class="fleet-metric">
          <span class="fleet-metric-label">并行批次</span>
          <span class="fleet-metric-val">${activeGroupCount}</span>
          <span class="fleet-metric-sub">${active > 0 ? `运行 ${active} 节点` : '当前空闲'}</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">24h 运行</span>
          <span class="fleet-metric-val">${runs24}</span>
          <span class="fleet-metric-sub">7d 累计 ${runs7d}</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">成功率</span>
          <span class="fleet-metric-val">${rate}</span>
          <span class="fleet-metric-sub">完成 ${fl.window24h?.doneCount || 0} / 失败 ${fl.window24h?.failedCount || 0}</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">平均耗时</span>
          <span class="fleet-metric-val">${lat}</span>
          <span class="fleet-metric-sub">${fb > 0 ? `模型回退 ${fb} 次` : '无降级回退'}</span>
        </div>
      </div>
      ${renderFleetModelSplit(dist, splitLabel, profDist)}
      ${batchesHtml}
    </div>
  `;

  const recent = fl.recentTasks || [];
  if (recent.length === 0) {
    tasksHost.innerHTML = renderEmptyState('暂无 Dock 任务记录');
    return;
  }

  tasksHost.innerHTML = recent.map((t) => {
    const tsTxt = t.timestamp ? new Date(t.timestamp * 1000).toLocaleTimeString(activeLocale(), { hour12: false }) : '';
    const subParts = [];
    if (t.dir) subParts.push(`<span data-no-i18n>${esc(t.dir)}</span>`);
    subParts.push(`<span>耗时 ${esc(fmtDockSec(t.elapsedSec))}</span>`);
    if (t.profile) subParts.push(`<span data-no-i18n>${esc(t.profile)}</span>`);
    if (t.batchId) subParts.push(`<span data-no-i18n title="${esc(t.batchId)}" data-tip="${esc(t.batchId)}">${esc(fmtShortBatchId(t.batchId))}</span>`);
    if (tsTxt) subParts.push(`<span data-no-i18n>${esc(tsTxt)}</span>`);
    if (t.error) subParts.push(`<span data-no-i18n>${esc(t.error)}</span>`);

    return `
      <div class="row">
        <div class="who">
          <div class="name" data-no-i18n>${esc(fmtFleetDir(t.dir))} <span class="mono dock-task-id">${esc(t.taskId)}</span></div>
          <div class="sub mono">${subParts.join(' · ')}</div>
        </div>
        <div class="acts">
          ${t.fallbackFrom ? `<span class="badge warn" data-no-i18n>← ${esc(t.fallbackFrom)}</span>` : ''}
          ${fleetModelBadge(t.actualModel)}
          ${fleetStatusBadge(t.status, t.exitCode)}
        </div>
      </div>
    `;
  }).join('');
}

// ---- Dock 深度控制平面 (Guardian / 对话台账 / Skills 清单) ----

  Object.assign(NS, {
    buildUpdaterCardHtml,
    renderDockRadar,
    renderDockFleet,
  });
})();
