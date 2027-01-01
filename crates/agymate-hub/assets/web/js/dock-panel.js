'use strict';

// ============================================================
// AgyMate 子代理（GeminiDock）控制面、舰队与交互模块
// 通过 window.__agymate 与 app.js 共享契约；不在顶层解构 app.js 后挂载符号
// ============================================================

(function () {
  const NS = (window.__agymate = window.__agymate || {});
  const {
    $,
    esc,
    humanizeError,
    getSwitch,
    setSwitch,
    renderEmptyState,
    fmtDockSec,
    fmtFleetDir,
    fleetModelBadge,
    fleetStatusBadge,
    fmtCpTime,
    isActiveConvStatus,
    fmtDeadlineCountdown,
    localizeBustReason,
    localizeCompactAdvice,
    syncActiveTipAfterRender,
    showStatus,
    copyText,
    syncSegThumb,
    openModal,
    closeModal,
    setBtnBusy,
    openConfirmModal,
    openDetailModal,
    renderDockRadar,
    renderDockFleet,
  } = NS;

  const getState = () => NS.state || {};
  const getRenderFp = () => NS.renderFp || {};
  const api = (...args) => NS.api(...args);
  const switchView = (...args) => NS.switchView(...args);
  const loadOverview = (...args) => NS.loadOverview(...args);

  let dockInFlight = null;
  let fleetInFlight = null;
  let dockGuardianInFlight = null;
  let dockConversationsInFlight = null;
  let dockSkillsInFlight = null;

  function normalizeDockOffloadMode(dockSnap) {
    const raw = String(dockSnap?.offloadMode || '').trim().toLowerCase();
    if (raw === 'auto' || raw === 'on' || raw === 'off') return raw;
    if (dockSnap && dockSnap.enabled === false) return 'off';
    return 'auto';
  }

  function syncDockOffloadControls(dockSnap) {
    const snap = dockSnap || getState().dock || getState().overview?.dock || {};
    const mode = normalizeDockOffloadMode(snap);
    const runningCount = Number(
      snap.slotsRunning ?? (Array.isArray(snap.runningTasks) ? snap.runningTasks.length : (snap.pool?.busy || 0))
    );
    const maxRunning = Math.max(1, Number(snap.maxRunning || 15));
    const slotText = `${runningCount}/${maxRunning}`;
    const appRunning = Boolean(snap.platform?.appRunning);

    ['dock-mode-seg', 'sidecar-dock-mode-seg'].forEach((segId) => {
      const seg = $(segId);
      if (!seg) return;
      seg.querySelectorAll('.opt').forEach((btn) => {
        const on = btn.dataset.dockMode === mode;
        btn.classList.toggle('on', on);
        btn.setAttribute('aria-pressed', on ? 'true' : 'false');
      });
      if (typeof syncSegThumb === 'function') {
        syncSegThumb(seg, true);
      }
    });

    const mainCounter = $('dock-slot-counter');
    if (mainCounter) mainCounter.textContent = slotText;
    const sidecarCounter = $('sidecar-dock-slots');
    if (sidecarCounter) sidecarCounter.textContent = slotText;

    const quitBtn = $('btn-dock-quit-app');
    if (quitBtn) {
      quitBtn.hidden = !(appRunning && mode !== 'off');
    }

    const noteEl = $('dock-mode-note');
    if (noteEl) {
      if (mode === 'off') {
        noteEl.textContent = '已关闭下放，原生 Swarm 优先';
        noteEl.hidden = false;
      } else if (mode === 'auto' && !appRunning) {
        noteEl.textContent = '当前走原生模式（Gemini.app 未运行）';
        noteEl.hidden = false;
      } else {
        noteEl.textContent = '';
        noteEl.hidden = true;
      }
    }
  }

  async function setDockOffloadMode(mode, { quitApp = false, triggerBtn = null } = {}) {
    const nextMode = (mode === 'on' || mode === 'off') ? mode : 'auto';
    const payload = quitApp ? { offloadMode: nextMode, quitApp: true } : { offloadMode: nextMode };
    if (triggerBtn) setBtnBusy(triggerBtn, true);
    try {
      const res = await api('/api/dock/mode', {
        method: 'POST',
        body: JSON.stringify(payload),
      });
      const updatedDock = res?.dock || Object.assign({}, getState().dock || {}, {
        offloadMode: nextMode,
        enabled: nextMode !== 'off',
      });
      getState().dock = updatedDock;
      if (getState().overview) {
        getState().overview.dock = updatedDock;
      }
      syncDockOffloadControls(updatedDock);
      if (getState().view === 'dock') {
        renderDock();
      }
      if (quitApp) {
        showStatus('已关闭下放并退出 Gemini.app', 'ok');
      } else if (nextMode === 'on') {
        showStatus('下放模式已切换为：强制开', 'ok');
      } else if (nextMode === 'off') {
        showStatus('下放模式已切换为：关闭', 'ok');
      } else {
        showStatus('下放模式已切换为：自动跟随', 'ok');
      }
    } catch (err) {
      syncDockOffloadControls(getState().dock);
      showStatus('切换下放模式失败：' + humanizeError(err), 'err');
    } finally {
      if (triggerBtn) setBtnBusy(triggerBtn, false);
    }
  }

  function syncDockNavBadge(dockSnap) {
    syncDockOffloadControls(dockSnap);
    const badge = $('badge-dock');
    if (!badge) return;
    if (!dockSnap) {
      badge.hidden = true;
      return;
    }
    const active = (dockSnap.runningTasks || []).length + (dockSnap.queuedTasks || []).length;
    const attn = (dockSnap.runningTasks || []).filter((t) => t.app_state === 'needs_attention').length;
    const paused = !!dockSnap.health?.paused;
    if (paused) {
      badge.textContent = '!';
      badge.className = 'opt-badge warn';
      badge.hidden = false;
    } else if (attn > 0) {
      badge.textContent = String(attn);
      badge.className = 'opt-badge warn';
      badge.hidden = false;
    } else if (active > 0) {
      badge.textContent = String(active);
      badge.className = 'opt-badge';
      badge.hidden = false;
    } else {
      badge.hidden = true;
    }
  }
  function renderOverviewFleet() {
    // 概览页已将子代理舰队关键指标收口至单行 dock-radar-host，完整遥测与控制面保留在「子代理」视图，确保首屏聚焦账号与配额。
    const host = $('geminidock-fleet-host');
    if (!host) return;
    if (getRenderFp().fleetOverview !== 'compact') {
      getRenderFp().fleetOverview = 'compact';
      host.innerHTML = '';
    }
  }

  async function loadGeminiDockFleet(refresh = false) {
    if (!refresh && fleetInFlight) return fleetInFlight;
    const run = (async () => {
      try {
        const snap = await api('/api/geminidock/fleet' + (refresh ? '?refresh=1' : ''));
        getState().fleet = snap;
        renderDockFleet();
        renderDockGuardianPane();
        if (getState().dock) renderDock();
      } catch (err) {
        if (refresh) showStatus('加载 Dock 舰队遥测失败：' + humanizeError(err), 'err');
      } finally {
        fleetInFlight = null;
      }
    })();
    fleetInFlight = run;
    return run;
  }

  function setDockCpTab(tab) {
    const next = (tab === 'conversations' || tab === 'skills') ? tab : 'guardian';
    getState().dockCpTab = next;
    document.querySelectorAll('#dock-cp-tabs .settings-tab[data-dcptab]').forEach((b) => {
      const on = b.dataset.dcptab === next;
      b.classList.toggle('on', on);
      b.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    document.querySelectorAll('#dock-control-plane .dock-cp-pane[data-dcppane]').forEach((p) => {
      p.hidden = p.dataset.dcppane !== next;
    });
    if (next === 'guardian') {
      if (!getState().dockGuardian) loadDockGuardian(false);
      else renderDockGuardianPane();
    } else if (next === 'conversations') {
      if (!getState().dockConversations) loadDockConversations(false);
      else renderDockConversationsPane();
    } else if (next === 'skills') {
      if (!getState().dockSkills) loadDockSkills(false);
      else renderDockSkillsPane();
    }
  }

  async function loadDockGuardian(refresh = false) {
    if (!refresh && dockGuardianInFlight) return dockGuardianInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/geminidock/guardian' + (refresh ? '?refresh=1' : ''));
        getState().dockGuardian = res?.guardian || res || null;
        getState().dockGuardianErr = '';
        renderDockGuardianPane();
      } catch (err) {
        getState().dockGuardianErr = humanizeError(err);
        renderDockGuardianPane();
        if (refresh) showStatus('加载 Guardian 状态失败：' + getState().dockGuardianErr, 'err');
      } finally {
        dockGuardianInFlight = null;
      }
    })();
    dockGuardianInFlight = run;
    return run;
  }

  async function loadDockConversations(refresh = false) {
    if (!refresh && dockConversationsInFlight) return dockConversationsInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/geminidock/conversations' + (refresh ? '?refresh=1' : ''));
        getState().dockConversations = res || { total: 0, conversations: [] };
        getState().dockConversationsErr = '';
        renderDockConversationsPane();
      } catch (err) {
        getState().dockConversationsErr = humanizeError(err);
        renderDockConversationsPane();
        if (refresh) showStatus('加载对话台账失败：' + getState().dockConversationsErr, 'err');
      } finally {
        dockConversationsInFlight = null;
      }
    })();
    dockConversationsInFlight = run;
    return run;
  }

  async function loadDockSkills(refresh = false) {
    if (!refresh && dockSkillsInFlight) return dockSkillsInFlight;
    const run = (async () => {
      try {
        const res = await api('/api/geminidock/skills' + (refresh ? '?refresh=1' : ''));
        getState().dockSkills = res || { total: 0, visibleCount: 0, isolatedCount: 0, skills: [] };
        getState().dockSkillsErr = '';
        renderDockSkillsPane();
      } catch (err) {
        getState().dockSkillsErr = humanizeError(err);
        renderDockSkillsPane();
        if (refresh) showStatus('加载本机 Skills 清单失败：' + getState().dockSkillsErr, 'err');
      } finally {
        dockSkillsInFlight = null;
      }
    })();
    dockSkillsInFlight = run;
    return run;
  }

  function loadDockControlPlane(refresh = false) {
    loadDockGuardian(refresh);
    if (getState().dockCpTab === 'conversations' || refresh) loadDockConversations(refresh);
    if (getState().dockCpTab === 'skills' || refresh) loadDockSkills(refresh);
  }

  function renderDockGuardianPane() {
    const host = $('dock-cp-guardian');
    if (!host) return;
    const fl = getState().fleet || getState().overview?.geminiDockFleet || {};
    const tc = fl.toolchain || getState().dockGuardian?.toolchain || null;
    const gd = getState().dockGuardian || fl.guardian || null;

    const tcInstalled = !!tc?.installed;
    const tcCmds = Array.isArray(tc?.commands)
      ? tc.commands.map((c) => ({ name: String(c), tag: '' }))
      : (tc?.commands && typeof tc.commands === 'object'
        ? Object.entries(tc.commands).map(([k, v]) => ({ name: k, tag: v === 'native' ? '原生' : String(v || '') }))
        : []);
    const tcHtml = `
      <div class="dock-cp-card">
        <div class="dock-cp-head">
          <div class="dock-cp-head-left">
            <b>工具链就绪度</b>
            ${tc ? (tcInstalled ? '<span class="badge pill ok"><i class="b-dot"></i>已就绪</span>' : '<span class="badge warn">未安装</span>') : '<span class="badge">未检测到</span>'}
            ${tc?.binDir ? `<span class="badge mono" data-no-i18n>${esc(tc.binDir)}</span>` : ''}
          </div>
          <div class="dock-cp-chips">
            ${tcCmds.length > 0 ? tcCmds.map((c) => `<span class="badge mono" data-no-i18n>${esc(c.name)}${c.tag ? ` · ${esc(c.tag)}` : ''}</span>`).join('') : '<span class="dock-cp-sub">暂无已注册 CLI 命令</span>'}
          </div>
        </div>
      </div>
    `;

    if (!gd && getState().dockGuardianErr) {
      host.innerHTML = tcHtml + renderEmptyState('自动审批接口暂不可用', getState().dockGuardianErr);
      return;
    }
    const installed = Boolean(gd?.launchAgentInstalled ?? gd?.installed);
    const running = !!gd?.running;
    const mode = String(gd?.mode || 'balanced').toLowerCase();
    const approved24 = Number(gd?.approvedCount ?? gd?.approvedCount24h ?? 0);
    const blocked24 = Number(gd?.blockedCount ?? gd?.blockedCount24h ?? 0);
    const approvals = Array.isArray(gd?.recentApprovals) ? gd.recentApprovals : [];
    const axObserverOn = Boolean(gd?.axObserverActive);

    const modeLabels = {
      strict: '严格',
      balanced: '均衡',
      auto: '自动',
      all: '全部放行',
      managed: '仅托管',
      pause: '暂停',
      off: '已关闭',
    };
    const modeLabel = modeLabels[mode] || mode;

    let statusBadge = '<span class="badge">未安装</span>';
    if (installed && running) statusBadge = '<span class="badge pill ok"><i class="b-dot"></i>运行中</span>';
    else if (installed) statusBadge = '<span class="badge warn">已停止</span>';

    const modes = [
      { id: 'strict', label: '严格' },
      { id: 'balanced', label: '均衡' },
      { id: 'auto', label: '自动' },
      { id: 'all', label: '全部放行' },
    ];

    const gc = getState().dockGcResult;
    let gcBoxHtml = '';
    if (gc) {
      const title = gc._dryRun ? 'GC 预览结果（未删除）' : 'GC 执行完成';
      const summary = gc.summary || gc.message || `扫描 ${Number(gc.scanned ?? gc.total ?? 0)} 项 · 候选/清理 ${Number(gc.removed ?? gc.deleted ?? gc.candidates ?? 0)} 项 · 保留 ${Number(gc.kept ?? gc.retained ?? 0)} 项`;
      gcBoxHtml = `
        <div class="dock-cp-gc-box">
          <strong>${esc(title)}</strong>
          <span class="mono" data-no-i18n>${esc(summary)}</span>
        </div>
      `;
    }

    const auditHtml = approvals.length > 0
      ? `<div class="list">${approvals.map((a) => {
          const dec = String(a.decision || a.action || a.status || 'approved').toLowerCase();
          const isBlocked = dec.includes('block') || dec.includes('deny') || dec.includes('reject');
          const badge = isBlocked ? '<span class="badge err">已拦截</span>' : '<span class="badge ok">已审批</span>';
          const title = a.title || a.cardTitle || a.tool || a.command || a.summary || a.reason || '审批事件';
          const subParts = [];
          if (a.reason && a.reason !== title) subParts.push(esc(a.reason));
          if (a.convId) subParts.push(`<span data-no-i18n>${esc(a.convId)}</span>`);
          if (a.mode) subParts.push(`<span data-no-i18n>${esc(a.mode)}</span>`);
          if (a.timestamp || a.at || a.createdAt) subParts.push(`<span data-no-i18n>${esc(fmtCpTime(a.timestamp || a.at || a.createdAt))}</span>`);
          return `
            <div class="row">
              <div class="who">
                <div class="name" data-no-i18n>${esc(title)}</div>
                ${subParts.length ? `<div class="sub mono">${subParts.join(' · ')}</div>` : ''}
              </div>
              <div class="acts">${badge}</div>
            </div>
          `;
        }).join('')}</div>`
      : renderEmptyState('暂无近期自动审批审计记录');

    host.innerHTML = `
      ${tcHtml}
      <div class="dock-cp-card">
        <div class="dock-cp-head">
          <div class="dock-cp-head-left">
            <b>自动审批守护 (Guardian)</b>
            ${statusBadge}
            ${running && axObserverOn ? '<span class="badge pill ok"><i class="b-dot"></i>事件驱动已启</span>' : ''}
            ${running && gd?.pid ? `<span class="badge mono" data-no-i18n>PID ${esc(gd.pid)}</span>` : ''}
          </div>
          <div class="dock-cp-toolbar-right">
            <div class="dock-cp-mode-group" role="group" aria-label="自动审批模式">
              ${modes.map((m) => `<button type="button" class="dock-cp-mode-btn ${mode === m.id ? 'on' : ''}" data-guardian-act="mode" data-mode="${m.id}">${m.label}</button>`).join('')}
            </div>
            ${installed
              ? '<button type="button" class="text danger-outline" data-guardian-act="uninstall">卸载守护</button>'
              : '<button type="button" class="text primary" data-guardian-act="install">安装守护</button>'}
          </div>
        </div>
        <div class="fleet-metrics">
          <div class="fleet-metric">
            <span class="fleet-metric-label">守护状态</span>
            <span class="fleet-metric-val">${running ? '运行中' : (installed ? '已停止' : '未安装')}</span>
            <span class="fleet-metric-sub">策略：${esc(modeLabel)}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">自动审批</span>
            <span class="fleet-metric-val">${approved24}</span>
            <span class="fleet-metric-sub">${axObserverOn ? 'AXObserver 实时监听' : '放行安全操作'}</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">拦截次数</span>
            <span class="fleet-metric-val">${blocked24}</span>
            <span class="fleet-metric-sub">高危卡片阻断</span>
          </div>
          <div class="fleet-metric">
            <span class="fleet-metric-label">审计记录</span>
            <span class="fleet-metric-val">${approvals.length}</span>
            <span class="fleet-metric-sub">${gd?.lastSweepAt ? `最近巡检 ${esc(fmtCpTime(gd.lastSweepAt))}` : '最近审批流水'}</span>
          </div>
        </div>
        <div class="dock-cp-toolbar">
          <div class="dock-cp-toolbar-left">
            <button type="button" class="text primary" data-guardian-act="approve-all">审批当前卡片</button>
            <button type="button" class="text" data-guardian-act="gc-preview">预览 GC</button>
            <button type="button" class="text danger-outline" data-guardian-act="gc-exec">执行 GC</button>
          </div>
          <span class="dock-cp-sub">默认策略：保留最近 15 条，清理超过 6 小时的旧归档</span>
        </div>
        ${gcBoxHtml}
      </div>
      <div class="section-block" style="margin-bottom:0">
        <div class="row-head">
          <span class="label">近期自动审批审计</span>
          <span class="badge mono" data-no-i18n>${approvals.length}</span>
        </div>
        ${auditHtml}
      </div>
    `;
  }

  function renderDockConversationsPane() {
    const host = $('dock-cp-conversations');
    if (!host) return;
    if (!getState().dockConversations && getState().dockConversationsErr) {
      host.innerHTML = renderEmptyState('对话台账暂不可用', getState().dockConversationsErr);
      return;
    }
    const data = getState().dockConversations || { total: 0, conversations: [] };
    const all = Array.isArray(data.conversations) ? data.conversations : [];
    const filter = getState().dockConvFilter || 'all';
    const filtered = all.filter((c) => {
      if (filter === 'dock') return !!c.ownedByGeminiDock;
      if (filter === 'active') return isActiveConvStatus(c.status);
      return true;
    });
    const dockCount = all.filter((c) => c.ownedByGeminiDock).length;
    const activeCount = all.filter((c) => isActiveConvStatus(c.status)).length;

    const rowsHtml = filtered.length > 0
      ? `<div class="list">${filtered.map((c, idx) => {
          const key = c.convId || c.taskId || `conv-${idx}`;
          const actionId = c.taskId || c.convId || '';
          const active = isActiveConvStatus(c.status);
          const expanded = !!getState().dockConvExpanded[key];
          const preview = String(c.resultPreview || '').trim();
          const subParts = [];
          if (c.dir) subParts.push(`<span data-no-i18n>${esc(c.dir)}</span>`);
          if (c.createdAt) subParts.push(`<span>创建 ${esc(fmtCpTime(c.createdAt))}</span>`);
          if (c.finishedAt) subParts.push(`<span>结束 ${esc(fmtCpTime(c.finishedAt))}</span>`);
          const previewHtml = preview
            ? (expanded
              ? `<button type="button" class="dock-conv-preview-btn" data-conv-act="toggle-preview" data-key="${esc(key)}">收起结果预览</button><div class="dock-conv-preview-full" data-no-i18n>${esc(preview)}</div>`
              : `<button type="button" class="dock-conv-preview-btn" data-conv-act="toggle-preview" data-key="${esc(key)}"><span class="dock-conv-preview-snippet" data-no-i18n>${esc(preview)}</span><span>展开</span></button>`)
            : '';
          const activeBtns = (active && actionId)
            ? `<button type="button" class="text" data-conv-act="steer" data-id="${esc(actionId)}">纠偏</button><button type="button" class="text danger-outline" data-conv-act="cancel" data-id="${esc(actionId)}">取消</button>`
            : '';
          return `
            <div class="row">
              <div class="who">
                <div class="name" data-no-i18n>
                  ${esc(fmtFleetDir(c.dir) || c.convId || '未命名会话')}
                  ${c.taskId ? `<span class="mono dock-task-id">${esc(c.taskId)}</span>` : ''}
                  ${c.convId && c.convId !== c.taskId ? `<span class="mono dock-task-id">${esc(c.convId)}</span>` : ''}
                </div>
                ${subParts.length ? `<div class="sub mono">${subParts.join(' · ')}</div>` : ''}
                ${previewHtml}
              </div>
              <div class="acts">
                ${c.ownedByGeminiDock ? '<span class="badge accent">AI 工单</span>' : '<span class="badge">普通对话</span>'}
                ${c.model ? fleetModelBadge(c.model) : ''}
                ${fleetStatusBadge(c.status)}
                ${activeBtns}
              </div>
            </div>
          `;
        }).join('')}</div>`
      : renderEmptyState('暂无符合条件的对话记录');

    host.innerHTML = `
      <div class="dock-cp-toolbar">
        <div class="dock-cp-toolbar-left">
          <div class="dock-cp-mode-group" role="group" aria-label="对话筛选">
            <button type="button" class="dock-cp-mode-btn ${filter === 'all' ? 'on' : ''}" data-conv-act="filter" data-filter="all">全部 (${data.total || all.length})</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'dock' ? 'on' : ''}" data-conv-act="filter" data-filter="dock">AI 工单 (${dockCount})</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'active' ? 'on' : ''}" data-conv-act="filter" data-filter="active">活跃中 (${activeCount})</button>
          </div>
        </div>
        <div class="dock-cp-toolbar-right">
          <button type="button" class="text ghost" data-conv-act="refresh">刷新台账</button>
        </div>
      </div>
      ${rowsHtml}
    `;
  }

  function renderDockSkillsListOnly() {
    const listHost = $('dock-skills-list');
    if (!listHost) return;
    const data = getState().dockSkills || { skills: [] };
    const all = Array.isArray(data.skills) ? data.skills : [];
    const q = String(getState().dockSkillsQuery || '').trim().toLowerCase();
    const filter = getState().dockSkillsFilter || 'all';
    const filtered = all.filter((s) => {
      if (filter === 'visible' && !s.visibleInGeminiApp) return false;
      if (filter === 'isolated' && !s.isolatedAntiRecursion) return false;
      if (!q) return true;
      return String(s.name || '').toLowerCase().includes(q)
        || String(s.path || '').toLowerCase().includes(q)
        || String(s.targetPath || '').toLowerCase().includes(q);
    });
    if (filtered.length === 0) {
      listHost.innerHTML = renderEmptyState('未找到匹配的本机 Skill');
      return;
    }
    listHost.innerHTML = filtered.map((s) => {
      const tipParts = [];
      if (s.path) tipParts.push(`源路径: ${s.path}`);
      if (s.targetPath) tipParts.push(`目标路径: ${s.targetPath}`);
      const tipText = tipParts.join(' → ');
      return `
        <div class="row">
          <div class="who">
            <div class="name mono" data-no-i18n>${esc(s.name || 'unnamed')}</div>
            <div class="dock-skill-paths mono" data-no-i18n title="${esc(tipText)}">
              ${s.path ? `<span class="dock-skill-path-chip" data-tip="${esc(s.path)}">${esc(s.path)}</span>` : ''}
              ${s.targetPath ? `<span>→</span><span class="dock-skill-path-chip" data-tip="${esc(s.targetPath)}">${esc(s.targetPath)}</span>` : ''}
            </div>
          </div>
          <div class="acts">
            ${s.visibleInGeminiApp ? '<span class="badge ok">Gemini.app 可见</span>' : '<span class="badge">未暴露</span>'}
            ${s.inAgentsDir ? '<span class="badge mono" data-no-i18n>.agents</span>' : ''}
            ${s.isolatedAntiRecursion ? '<span class="badge warn">防递归隔离</span>' : ''}
            ${s.path ? `<button type="button" class="text ghost" data-skill-copy="${esc(s.path)}">复制路径</button>` : ''}
          </div>
        </div>
      `;
    }).join('');
  }

  function renderDockSkillsPane() {
    const host = $('dock-cp-skills');
    if (!host) return;
    if (!getState().dockSkills && getState().dockSkillsErr) {
      host.innerHTML = renderEmptyState('本机 Skills 清单暂不可用', getState().dockSkillsErr);
      return;
    }
    const data = getState().dockSkills || { total: 0, visibleCount: 0, isolatedCount: 0, skills: [] };
    const total = Number(data.total ?? (data.skills || []).length);
    const visible = Number(data.visibleCount ?? 0);
    const isolated = Number(data.isolatedCount ?? 0);
    const filter = getState().dockSkillsFilter || 'all';

    host.innerHTML = `
      <div class="fleet-metrics" style="grid-template-columns:repeat(3,minmax(0,1fr))">
        <div class="fleet-metric">
          <span class="fleet-metric-label">本机 Skills 总数</span>
          <span class="fleet-metric-val">${total}</span>
          <span class="fleet-metric-sub">已扫描技能目录</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">Gemini.app 可见</span>
          <span class="fleet-metric-val">${visible}</span>
          <span class="fleet-metric-sub">可直接调用</span>
        </div>
        <div class="fleet-metric">
          <span class="fleet-metric-label">防递归隔离</span>
          <span class="fleet-metric-val">${isolated}</span>
          <span class="fleet-metric-sub">子代理安全隔离</span>
        </div>
      </div>
      <div class="dock-cp-toolbar">
        <div class="dock-cp-toolbar-left">
          <input type="search" class="set-field dock-skills-search" id="dock-skills-search" placeholder="按名称或路径筛选 Skills…" value="${esc(getState().dockSkillsQuery || '')}">
          <div class="dock-cp-mode-group" role="group" aria-label="Skills 筛选">
            <button type="button" class="dock-cp-mode-btn ${filter === 'all' ? 'on' : ''}" data-skill-filter="all">全部</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'visible' ? 'on' : ''}" data-skill-filter="visible">可见 (${visible})</button>
            <button type="button" class="dock-cp-mode-btn ${filter === 'isolated' ? 'on' : ''}" data-skill-filter="isolated">已隔离 (${isolated})</button>
          </div>
        </div>
        <div class="dock-cp-toolbar-right">
          <button type="button" class="text ghost" data-skill-act="refresh">刷新清单</button>
        </div>
      </div>
      <div class="list" id="dock-skills-list"></div>
    `;
    renderDockSkillsListOnly();
  }

  async function loadDock(refresh = false) {
    if (!refresh && dockInFlight) return dockInFlight;
    const btn = $('btn-dock-check');
    if (refresh && btn) setBtnBusy(btn, true, '检测中…');
    loadGeminiDockFleet(refresh);
    loadDockControlPlane(refresh);
    const run = (async () => {
      try {
        const snap = await api('/api/dock' + (refresh ? '?refresh=1' : ''));
        getState().dock = snap;
        renderDock();
        renderDockFleet();
        if (refresh) showStatus('已完成子代理环境检测', 'ok');
      } catch (err) {
        showStatus('加载子代理状态失败：' + humanizeError(err), 'err');
      } finally {
        if (refresh && btn) setBtnBusy(btn, false);
        dockInFlight = null;
      }
    })();
    dockInFlight = run;
    return run;
  }

  function renderDock() {
    const snap = getState().dock;
    if (!snap) return;
    syncDockNavBadge(snap);

    const plat = snap.platform || {};
    const pool = snap.pool || { slots: [] };
    const health = snap.health || {};
    const running = snap.runningTasks || [];
    const queued = snap.queuedTasks || [];
    const recent = snap.recentTasks || [];

    // 顶部告警/引导横幅
    const banner = $('dock-alert-banner');
    if (banner) {
      if (!plat.supported) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert warn">
            <div class="dock-alert-text">
              <b>不支持本地 Gemini.app 驱动</b>
              <span>${esc(plat.unsupportedMsg || '需 Apple Silicon macOS 15+')}</span>
            </div>
          </div>`;
      } else if (!plat.appInstalled) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert warn">
            <div class="dock-alert-text">
              <b>未安装 Gemini.app</b>
              <span>请先安装并登录 /Applications/Gemini.app。</span>
            </div>
          </div>`;
      } else if (health.paused) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert err">
            <div class="dock-alert-text">
              <b>已触发停工熔断（${esc(health.pause?.reason || 'paused')}）</b>
              <span>排查权限或挂载后恢复派发。</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text primary" data-dock-banner="resume">恢复派发</button>
            </div>
          </div>`;
      } else if (!plat.helperBuilt) {
        banner.hidden = false;
        banner.innerHTML = `
          <div class="dock-alert warn">
            <div class="dock-alert-text">
              <b>辅助助手未编译</b>
              <span>${plat.swiftcPath ? '点击右侧即可编译。' : '请先运行 xcode-select --install。'}</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text primary" data-dock-banner="build-helper">编译助手</button>
            </div>
          </div>`;
      } else if (snap.trusted === false) {
        const fl = getState().fleet || getState().overview?.geminiDockFleet || {};
        const cliSwarmActive = running.length > 0 || Number(fl.activeCount || 0) > 0 || Number(fl.totalRuns24h || 0) > 0;
        banner.hidden = false;
        if (cliSwarmActive) {
          banner.innerHTML = `
          <div class="dock-alert">
            <div class="dock-alert-text">
              <b>Web 后台直派需辅助功能权限 · CLI / Swarm 通道已就绪</b>
              <span>当前 CLI / Swarm 通道运行正常；如需 Web 后台直接派发，可在「系统设置 → 隐私与安全性 → 辅助功能」勾选 AgyMate 与助手。</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text" data-dock-banner="recheck">重新检测</button>
            </div>
          </div>`;
        } else {
          banner.innerHTML = `
          <div class="dock-alert err">
            <div class="dock-alert-text">
              <b>缺少辅助功能权限</b>
              <span>在「系统设置 → 隐私与安全性 → 辅助功能」勾选 AgyMate 与助手。</span>
            </div>
            <div class="dock-alert-acts">
              <button type="button" class="text" data-dock-banner="recheck">重新检测</button>
            </div>
          </div>`;
        }
      } else {
        banner.hidden = true;
        banner.innerHTML = '';
      }
    }

    syncDockOffloadControls(snap);

    // 4 KPI Cards
    const kpiHost = $('dock-kpis');
    if (kpiHost) {
      const appVal = !plat.supported ? '不支持' : !plat.appInstalled ? '未安装' : plat.appRunning ? '运行中' : '待唤醒';
      const appSub = plat.appRunning
        ? `<span>已运行 ${esc(fmtDockSec(plat.appUptimeSec))}</span>${snap.activeUserAlias ? ` · <span data-no-i18n>${esc(snap.activeUserAlias)}</span>` : ''}`
        : (snap.activeUserAlias ? `<span>账号</span> <span data-no-i18n>${esc(snap.activeUserAlias)}</span>` : '派活时纯后台拉起');
      const attnCount = running.filter((t) => t.app_state === 'needs_attention').length;
      const medSec = Number(health.convStatusMedianSec || 0);
      const medLabel = medSec > 0
        ? (medSec < 1 ? `${Math.round(medSec * 1000)}ms` : `${medSec.toFixed(1)}s`)
        : '--';
      const perfTip = [
        health.sampleCount ? `采样 ${health.sampleCount} 次` : '',
        health.lastRestartReason ? `上次自愈：${health.lastRestartReason}` : '',
      ].filter(Boolean).join(' · ');
      kpiHost.innerHTML = `
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">Gemini.app</span></div>
          <div class="kpi-val"><b>${esc(appVal)}</b></div>
          <span class="kpi-sub">${appSub}</span>
        </div>
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">复用槽位池</span></div>
          <div class="kpi-val"><b>${pool.idle || 0}</b><span class="u">/ ${pool.total || 0}</span></div>
          <span class="kpi-sub">运行 ${pool.busy || 0} · 保留 ${pool.reserved || 0} · 异常 ${pool.unhealthy || 0}</span>
        </div>
        <div class="kpi">
          <div class="kpi-head"><span class="kpi-label">活跃任务</span></div>
          <div class="kpi-val"><b>${running.length}</b>${queued.length ? `<span class="u">+${queued.length}</span>` : ''}</div>
          <span class="kpi-sub">${attnCount > 0 ? `等待确认 ${attnCount} 件` : `最近记录 ${recent.length} 件`}</span>
        </div>
        <div class="kpi"${perfTip ? ` data-tip="${esc(perfTip)}"` : ''}>
          <div class="kpi-head"><span class="kpi-label">AX 性能</span></div>
          <div class="kpi-val"><b>${esc(medLabel)}</b></div>
          <span class="kpi-sub">${health.slow ? '响应偏慢' : '响应正常'}${health.sampleCount ? ` · ${health.sampleCount} 次采样` : ''} · 自愈 ${health.restartCount || 0} 次</span>
        </div>
      `;
    }

    // 已连接父目录列表
    const foldersHost = $('dock-folders-list');
    if (foldersHost) {
      const folders = snap.connectedFolders || [];
      if (folders.length === 0) {
        foldersHost.innerHTML = renderEmptyState('暂无已连接父目录');
      } else {
        foldersHost.innerHTML = folders.map((f) => `
          <div class="row">
            <div class="who">
              <div class="name mono" data-no-i18n>${esc(f)}</div>
              <div class="sub"><span>当前激活账号</span> ${snap.activeUserAlias ? `<span data-no-i18n>${esc(snap.activeUserAlias)}</span>` : '<span>默认</span>'} <span>已授权</span></div>
            </div>
            <div class="acts">
              <button type="button" class="text ghost" data-dock-folder-act="prepare" data-dir="${esc(f)}">预建 2 槽</button>
              <button type="button" class="text" data-dock-folder-act="dispatch" data-dir="${esc(f)}">派活</button>
            </div>
          </div>
        `).join('');
      }
    }

    // 槽位池
    const poolMeta = $('dock-pool-meta');
    if (poolMeta) {
      poolMeta.innerHTML = `<span class="badge mono"${snap.stateDir ? ` data-tip="状态目录：${esc(snap.stateDir)}"` : ''}>空闲 ${pool.idle || 0} / 总计 ${pool.total || 0}</span>`;
    }
    const poolHost = $('dock-pool-list');
    if (poolHost) {
      const slots = pool.slots || [];
      if (slots.length === 0) {
        poolHost.innerHTML = renderEmptyState('暂无复用槽位');
      } else {
        poolHost.innerHTML = slots.map((sl) => {
          let pill = '<span class="badge pill ok"><i class="b-dot"></i>空闲</span>';
          if (sl.status === 'busy') pill = `<span class="badge pill accent"><i class="b-dot"></i>运行中 · PID ${sl.busyPid}</span>`;
          else if (sl.status === 'reserved') pill = `<span class="badge pill warn"><i class="b-dot"></i>保留 ${fmtDockSec(sl.reservedLeftSec)}</span>`;
          else if (sl.status === 'unhealthy') pill = `<span class="badge pill err"><i class="b-dot"></i>异常 (${esc(sl.lastOutcome || 'unfinished')})</span>`;

          const titleText = sl.convTitle ? `${sl.convTitle} (${sl.convId})` : sl.convId;
          return `
            <div class="row">
              <div class="who">
                <div class="name mono" data-no-i18n>${esc(titleText)}</div>
                <div class="sub"><span>挂载</span> <span data-no-i18n>${esc(sl.mountDir || '-')}</span> · <span>累计 ${sl.turns || 0} 轮</span>${sl.taskId ? ` · <span>任务</span> <span data-no-i18n>${esc(sl.taskId)}</span>` : ''}</div>
              </div>
              <div class="acts">
                ${pill}
                ${sl.status !== 'busy' ? `<button type="button" class="text ghost" data-dock-slot-act="followup" data-cid="${esc(sl.convId)}" data-dir="${esc(sl.mountDir || '')}">追问</button>` : ''}
                ${(sl.status === 'reserved' || sl.status === 'unhealthy') ? `<button type="button" class="text ghost" data-dock-slot-act="reset" data-cid="${esc(sl.convId)}">释放回池</button>` : ''}
                ${sl.status !== 'busy' ? `<button type="button" class="text ghost" data-dock-slot-act="remove" data-cid="${esc(sl.convId)}">移出池</button>` : ''}
              </div>
            </div>
          `;
        }).join('');
      }
    }

    // 任务列表（排队 + 运行中 + 最近历史）
    const tasksMeta = $('dock-tasks-meta');
    if (tasksMeta) {
      tasksMeta.innerHTML = `<span class="badge">共 ${queued.length + running.length + recent.length} 条</span>`;
    }
    const tasksHost = $('dock-tasks-list');
    if (tasksHost) {
      const combined = [
        ...queued.map((t) => ({ ...t, _group: 'queued' })),
        ...running.map((t) => ({ ...t, _group: 'running' })),
        ...recent.map((t) => ({ ...t, _group: 'recent' })),
      ];
      if (combined.length === 0) {
        tasksHost.innerHTML = renderEmptyState('暂无任务记录');
      } else {
        const nowSec = Date.now() / 1000;
        tasksHost.innerHTML = combined.map((t) => {
          const isRunning = t._group === 'running';
          const isQueued = t._group === 'queued';
          let badge = '<span class="badge">未知</span>';
          if (isQueued) badge = '<span class="badge pill">排队中</span>';
          else if (isRunning && t.app_state === 'needs_attention') badge = '<span class="badge pill warn"><i class="b-dot"></i>等待确认</span>';
          else if (isRunning) badge = '<span class="badge pill accent"><i class="b-dot"></i>运行中</span>';
          else if (t.status === 'done') badge = '<span class="badge pill ok"><i class="b-dot"></i>已完成</span>';
          else if (t.status === 'timeout') badge = '<span class="badge pill warn">超时</span>';
          else if (t.status === 'cancelled') badge = '<span class="badge">已取消</span>';
          else badge = `<span class="badge pill err">失败${t.exit_code ? ` (${t.exit_code})` : ''}</span>`;

          const durSec = t.elapsed_sec != null
            ? t.elapsed_sec
            : (isRunning || isQueued)
              ? Math.max(0, nowSec - Number(t.dispatched_at || t.started_ts || nowSec))
              : 0;
          const extras = [];
          if (t.conv_id) extras.push(`<span>会话</span> <span data-no-i18n>${esc(t.conv_id)}</span>`);
          if (t.continue_count > 0) extras.push(`<span>续跑 ${t.continue_count}</span>`);
          if (t.steered > 0) extras.push(`<span>插话 ${t.steered}</span>`);
          if (t.extended > 0) extras.push(`<span>延时 ${t.extended}</span>`);
          if (t.error) extras.push(`<span data-no-i18n>${esc(t.error)}</span>`);

          return `
            <div class="row">
              <div class="who">
                <div class="name" data-no-i18n>${esc(t.conv_title || t.task_id)} <span class="mono dock-task-id">${esc(t.task_id)}</span></div>
                <div class="sub mono">${t.dir ? `<span data-no-i18n>${esc(t.dir)}</span> · ` : ''}<span>耗时 ${esc(fmtDockSec(durSec))}</span>${extras.length ? ' · ' + extras.join(' · ') : ''}</div>
              </div>
              <div class="acts">
                ${badge}
                <button type="button" class="text ghost" data-dock-task-act="view" data-tid="${esc(t.task_id)}">查看结果</button>
                ${isRunning ? `<button type="button" class="text ghost" data-dock-task-act="steer" data-tid="${esc(t.task_id)}" data-cid="${esc(t.conv_id || '')}">插话</button>` : ''}
                ${(isRunning || isQueued) ? `<button type="button" class="text danger" data-dock-task-act="stop" data-tid="${esc(t.task_id)}" data-cid="${esc(t.conv_id || '')}">停止</button>` : ''}
                ${(!isRunning && !isQueued && t.conv_id) ? `<button type="button" class="text ghost" data-dock-task-act="followup" data-cid="${esc(t.conv_id)}" data-dir="${esc(t.dir || '')}">继续追问</button>` : ''}
              </div>
            </div>
          `;
        }).join('');
      }
    }
    syncActiveTipAfterRender();
  }

  function openDockDispatchModal(preset = {}) {
    const modal = $('dock-dispatch-modal');
    if (!modal) return;
    $('dd-error').hidden = true;
    $('dd-dir').value = preset.dir || (getState().dock?.connectedFolders?.[0] || '');
    $('dd-conv-id').value = preset.convId || '';
    $('dd-conv-title').value = preset.convTitle || '';
    $('dd-timeout').value = getState().config?.dock?.defaultTimeoutMin || 15;
    $('dd-brief').value = preset.briefText || '';
    const mountHint = $('dd-mount-hint');
    if (mountHint) {
      mountHint.textContent = '';
      mountHint.hidden = true;
    }
    $('dd-title').textContent = preset.convId ? `同一对话追问 (${preset.convId})` : '派发后台任务';
    setSwitch('dd-quality-gate', false);
    setSwitch('dd-allow-menu', false);
    openModal(modal, preset.dir ? $('dd-brief') : $('dd-dir'));
  }

  function openDockPrepareModal(defaultDir = '') {
    const modal = $('dock-prepare-modal');
    if (!modal) return;
    $('dp-error').hidden = true;
    $('dp-dir').value = defaultDir || (getState().dock?.connectedFolders?.[0] || '');
    $('dp-count').value = 2;
    openModal(modal, $('dp-dir'));
  }

  async function openDockTaskResult(taskId) {
    try {
      const art = await api('/api/dock/tasks/' + encodeURIComponent(taskId));
      const t = art.task || {};
      const bodyHtml = `
        <div class="dtl-grid">
          <div class="dtl-row"><span class="dtl-k">任务 ID</span><span class="dtl-val mono">${esc(t.task_id || taskId)}</span></div>
          <div class="dtl-row"><span class="dtl-k">状态</span><span class="dtl-val">${esc(t.status || '-')} (${esc(t.app_state || '-')})</span></div>
          <div class="dtl-row"><span class="dtl-k">会话 ID</span><span class="dtl-val mono">${esc(t.conv_id || '-')}</span></div>
          <div class="dtl-row"><span class="dtl-k">目录</span><span class="dtl-val mono">${esc(t.dir || '-')}</span></div>
          <div class="dtl-row"><span class="dtl-k">结果状态</span><span class="dtl-val">${art.resultDone ? '已完成 (DONE)' : esc(art.resultNote || '尚未生成')}</span></div>
        </div>
        <div class="dtl-block-gap">
          <div class="dtl-section-title">result.md 输出</div>
          <pre class="dock-pre">${esc(art.resultText || '（暂无 result.md 输出）')}</pre>
        </div>
        ${art.briefText ? `
        <div class="dtl-block-gap">
          <div class="dtl-section-title">brief.md 任务书</div>
          <pre class="dock-pre">${esc(art.briefText)}</pre>
        </div>` : ''}
      `;
      const actions = [];
      if (art.resultText) {
        actions.push({ label: '复制结果', onClick: () => copyText(art.resultText, 'result.md') });
      }
      if (t.result_path) {
        actions.push({ label: '复制路径', onClick: () => copyText(t.result_path, '结果路径') });
      }
      if (t.conv_id) {
        actions.push({
          label: '继续追问',
          cls: 'primary',
          closeOnDone: true,
          onClick: () => openDockDispatchModal({ dir: t.dir, convId: t.conv_id }),
        });
      }
      openDetailModal({
        title: t.conv_title || `任务 ${taskId}`,
        sub: t.result_path || '',
        bodyHtml,
        actions,
      });
    } catch (err) {
      showStatus('读取任务结果失败：' + humanizeError(err), 'err');
    }
  }

  function wireDockEvents(ctx) {
    const _api = (ctx && ctx.api) || api;
    const _switchView = (ctx && ctx.switchView) || switchView;
    const _loadOverview = (ctx && ctx.loadOverview) || loadOverview;
    void _api;
    void _switchView;
    void _loadOverview;

    // 子代理（GeminiDock）操作事件绑定
    $('dock-radar-host')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-dock-radar-act]');
      if (!btn) return;
      const act = btn.dataset.dockRadarAct;
      if (act === 'open') {
        switchView('dock');
      } else if (act === 'resume') {
        setBtnBusy(btn, true, '恢复中…');
        try {
          await api('/api/dock/resume', { method: 'POST' });
          showStatus('已解除子代理停工熔断', 'ok');
          loadOverview(false);
        } catch (err) {
          showStatus('恢复失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      }
    });
    $('geminidock-fleet-host')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-fleet-act]');
      if (!btn) return;
      if (btn.dataset.fleetAct === 'open') {
        switchView('dock');
      }
    });
    $('dock-fleet-meta')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-fleet-act]');
      if (!btn) return;
      if (btn.dataset.fleetAct === 'refresh') {
        loadGeminiDockFleet(true);
      }
    });
    $('dock-cp-tabs')?.addEventListener('click', (e) => {
      const tabBtn = e.target.closest('button[data-dcptab]');
      if (!tabBtn) return;
      setDockCpTab(tabBtn.dataset.dcptab);
    });
    $('btn-dock-cp-refresh')?.addEventListener('click', () => {
      loadGeminiDockFleet(true);
      loadDockControlPlane(true);
    });
    $('dock-cp-guardian')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-guardian-act]');
      if (!btn) return;
      const act = btn.dataset.guardianAct;
      if (act === 'install') {
        setBtnBusy(btn, true, '安装中…');
        try {
          await api('/api/geminidock/guardian/install', { method: 'POST', body: '{}' });
          showStatus('Guardian 已安装并启动', 'ok');
          await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
        } catch (err) {
          showStatus('安装 Guardian 失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'uninstall') {
        openConfirmModal({
          title: '卸载 Guardian 守护进程',
          desc: '将停止并移除 Guardian 后台审批守护进程，之后所有卡片需手动审批。',
          danger: true,
          okLabel: '确认卸载',
          onConfirm: async () => {
            setBtnBusy(btn, true, '卸载中…');
            try {
              await api('/api/geminidock/guardian/uninstall', { method: 'POST', body: '{}' });
              showStatus('Guardian 已卸载', 'ok');
              await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
            } finally {
              setBtnBusy(btn, false);
            }
          },
        });
      } else if (act === 'mode') {
        const nextMode = btn.dataset.mode;
        if (!nextMode) return;
        btn.disabled = true;
        try {
          await api('/api/geminidock/guardian/mode', {
            method: 'POST',
            body: JSON.stringify({ mode: nextMode }),
          });
          showStatus(`Guardian 模式已切换为 ${nextMode}`, 'ok');
          await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
        } catch (err) {
          showStatus('切换 Guardian 模式失败：' + humanizeError(err), 'err');
        } finally {
          btn.disabled = false;
        }
      } else if (act === 'approve-all') {
        setBtnBusy(btn, true, '审批中…');
        try {
          const res = await api('/api/geminidock/guardian/approve-all', {
            method: 'POST',
            body: JSON.stringify({ dryRun: false }),
          });
          const cnt = Number(res?.approved ?? res?.count ?? 0);
          showStatus(cnt > 0 ? `已审批当前 ${cnt} 张卡片` : '已执行当前卡片审批', 'ok');
          await Promise.all([loadDockGuardian(true), loadGeminiDockFleet(true)]);
        } catch (err) {
          showStatus('审批当前卡片失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'gc-preview') {
        setBtnBusy(btn, true, '预览中…');
        try {
          const res = await api('/api/geminidock/gc', {
            method: 'POST',
            body: JSON.stringify({ maxAgeHours: 6, keep: 15, dryRun: true }),
          });
          getState().dockGcResult = Object.assign({ _dryRun: true }, res || {});
          renderDockGuardianPane();
          showStatus('已生成 GC 清理预览', 'ok');
        } catch (err) {
          showStatus('GC 预览失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'gc-exec') {
        openConfirmModal({
          title: '执行 GeminiDock 归档 GC',
          desc: '将按默认策略（保留最近 15 条，清理超过 6 小时的旧归档）执行真实清理。',
          danger: true,
          okLabel: '执行清理',
          onConfirm: async () => {
            setBtnBusy(btn, true, '清理中…');
            try {
              const res = await api('/api/geminidock/gc', {
                method: 'POST',
                body: JSON.stringify({ maxAgeHours: 6, keep: 15, dryRun: false }),
              });
              getState().dockGcResult = Object.assign({ _dryRun: false }, res || {});
              renderDockGuardianPane();
              showStatus('GC 清理已完成', 'ok');
              loadDockConversations(true);
              loadGeminiDockFleet(true);
            } finally {
              setBtnBusy(btn, false);
            }
          },
        });
      }
    });
    $('dock-cp-conversations')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-conv-act]');
      if (!btn) return;
      const act = btn.dataset.convAct;
      if (act === 'filter') {
        getState().dockConvFilter = btn.dataset.filter || 'all';
        renderDockConversationsPane();
      } else if (act === 'refresh') {
        loadDockConversations(true);
      } else if (act === 'toggle-preview') {
        const key = btn.dataset.key || '';
        if (!key) return;
        getState().dockConvExpanded[key] = !getState().dockConvExpanded[key];
        renderDockConversationsPane();
      } else if (act === 'cancel') {
        const id = btn.dataset.id || '';
        if (!id) return;
        openConfirmModal({
          title: '取消活跃任务',
          sub: id,
          desc: '将向 GeminiDock 发送取消指令以中止该活跃任务。',
          danger: true,
          okLabel: '确认取消',
          onConfirm: async () => {
            await api(`/api/geminidock/tasks/${encodeURIComponent(id)}/cancel`, { method: 'POST', body: '{}' });
            showStatus(`已取消任务 (${id})`, 'ok');
            loadDockConversations(true);
            loadGeminiDockFleet(true);
          },
        });
      } else if (act === 'steer') {
        const id = btn.dataset.id || '';
        if (!id) return;
        openDetailModal({
          title: '运行中纠偏指令',
          sub: `任务 ${id}`,
          bodyHtml: `
            <div class="dock-brief-block" style="border-top:none;padding:0">
              <label class="label" for="dock-cp-steer-input">输入新的纠偏或补充指令</label>
              <textarea id="dock-cp-steer-input" class="dock-textarea" rows="5" placeholder="例如：聚焦修复测试失败，忽略无关文件。"></textarea>
            </div>
          `,
          actions: [
            {
              label: '发送纠偏',
              cls: 'primary',
              closeOnDone: true,
              onClick: async () => {
                const msg = $('dock-cp-steer-input')?.value.trim() || '';
                if (!msg) {
                  showStatus('纠偏内容不能为空', 'warn');
                  $('dock-cp-steer-input')?.focus();
                  return false;
                }
                await api(`/api/geminidock/tasks/${encodeURIComponent(id)}/steer`, {
                  method: 'POST',
                  body: JSON.stringify({ message: msg }),
                });
                showStatus('已发送纠偏指令', 'ok');
                loadDockConversations(true);
                loadGeminiDockFleet(true);
              },
            },
          ],
        });
      }
    });
    $('dock-cp-skills')?.addEventListener('input', (e) => {
      if (e.target && e.target.id === 'dock-skills-search' && !e.isComposing) {
        getState().dockSkillsQuery = e.target.value || '';
        renderDockSkillsListOnly();
      }
    });
    $('dock-cp-skills')?.addEventListener('compositionend', (e) => {
      if (e.target && e.target.id === 'dock-skills-search') {
        getState().dockSkillsQuery = e.target.value || '';
        renderDockSkillsListOnly();
      }
    });
    $('dock-cp-skills')?.addEventListener('click', (e) => {
      const filterBtn = e.target.closest('button[data-skill-filter]');
      if (filterBtn) {
        getState().dockSkillsFilter = filterBtn.dataset.skillFilter || 'all';
        renderDockSkillsPane();
        return;
      }
      const actBtn = e.target.closest('button[data-skill-act]');
      if (actBtn && actBtn.dataset.skillAct === 'refresh') {
        loadDockSkills(true);
        return;
      }
      const copyBtn = e.target.closest('button[data-skill-copy]');
      if (copyBtn) {
        const p = copyBtn.dataset.skillCopy || '';
        if (p) copyText(p, 'Skill 路径');
      }
    });
    ['dock-mode-seg', 'sidecar-dock-mode-seg'].forEach((segId) => {
      $(segId)?.addEventListener('click', (e) => {
        const btn = e.target.closest('button[data-dock-mode]');
        if (!btn) return;
        const mode = btn.dataset.dockMode;
        const curMode = normalizeDockOffloadMode(getState().dock || getState().overview?.dock);
        if (mode === curMode) return;
        setDockOffloadMode(mode);
      });
    });
    $('btn-dock-quit-app')?.addEventListener('click', () => {
      openConfirmModal({
        title: '关闭下放并退出 Gemini.app',
        message: '将把下放模式切换为「关闭（原生优先）」并退出正在运行的 Gemini.app。',
        confirmText: '关闭并退出',
        onConfirm: () => setDockOffloadMode('off', { quitApp: true, triggerBtn: $('btn-dock-quit-app') }),
      });
    });
    $('btn-dock-check')?.addEventListener('click', () => loadDock(true));
    $('btn-dock-dispatch')?.addEventListener('click', () => openDockDispatchModal());
    $('btn-dock-prepare')?.addEventListener('click', () => openDockPrepareModal());

    $('btn-dock-connect')?.addEventListener('click', async () => {
      const dir = $('dock-connect-dir')?.value.trim();
      if (!dir) {
        showStatus('请输入要关联的父目录路径', 'warn');
        return;
      }
      const btn = $('btn-dock-connect');
      setBtnBusy(btn, true, '关联中…');
      try {
        const res = await api('/api/dock/connect-folder', { method: 'POST', body: JSON.stringify({ dir }) });
        getState().dock = res.dock || getState().dock;
        $('dock-connect-dir').value = '';
        renderDock();
        showStatus('父目录已关联就绪', 'ok');
      } catch (err) {
        showStatus('关联目录失败：' + humanizeError(err), 'err');
      } finally {
        setBtnBusy(btn, false);
      }
    });

    $('dock-alert-banner')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-dock-banner]');
      if (!btn) return;
      const act = btn.dataset.dockBanner;
      if (act === 'recheck') {
        loadDock(true);
      } else if (act === 'resume') {
        setBtnBusy(btn, true, '恢复中…');
        try {
          const res = await api('/api/dock/resume', { method: 'POST' });
          getState().dock = res.dock || getState().dock;
          renderDock();
          showStatus('已解除停工熔断', 'ok');
        } catch (err) {
          showStatus('恢复失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'build-helper') {
        setBtnBusy(btn, true, '编译中…');
        try {
          const res = await api('/api/dock/build-helper', { method: 'POST' });
          getState().dock = res.dock || getState().dock;
          renderDock();
          showStatus('内置 Swift 助手编译完成', 'ok');
        } catch (err) {
          showStatus('编译失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      }
    });

    $('dock-folders-list')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-dock-folder-act]');
      if (!btn) return;
      const act = btn.dataset.dockFolderAct;
      const dir = btn.dataset.dir || '';
      if (act === 'prepare') openDockPrepareModal(dir);
      else if (act === 'dispatch') openDockDispatchModal({ dir });
    });

    $('dock-pool-list')?.addEventListener('click', async (e) => {
      const btn = e.target.closest('button[data-dock-slot-act]');
      if (!btn) return;
      const act = btn.dataset.dockSlotAct;
      const cid = btn.dataset.cid || '';
      const dir = btn.dataset.dir || '';
      if (act === 'followup') {
        openDockDispatchModal({ dir, convId: cid });
      } else if (act === 'reset') {
        setBtnBusy(btn, true, '释放中…');
        try {
          const res = await api(`/api/dock/pool/${encodeURIComponent(cid)}/reset`, { method: 'POST' });
          getState().dock = res.dock || getState().dock;
          renderDock();
          showStatus(`槽位 ${cid} 已释放回池`, 'ok');
        } catch (err) {
          showStatus('释放失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      } else if (act === 'remove') {
        setBtnBusy(btn, true, '移除中…');
        try {
          const res = await api(`/api/dock/pool/${encodeURIComponent(cid)}/remove`, { method: 'POST' });
          getState().dock = res.dock || getState().dock;
          renderDock();
          showStatus(`槽位 ${cid} 已移出复用池`, 'ok');
        } catch (err) {
          showStatus('移除失败：' + humanizeError(err), 'err');
        } finally {
          setBtnBusy(btn, false);
        }
      }
    });

    $('dock-tasks-list')?.addEventListener('click', (e) => {
      const btn = e.target.closest('button[data-dock-task-act]');
      if (!btn) return;
      const act = btn.dataset.dockTaskAct;
      const tid = btn.dataset.tid || '';
      const cid = btn.dataset.cid || '';
      const dir = btn.dataset.dir || '';
      if (act === 'view') {
        openDockTaskResult(tid);
      } else if (act === 'followup') {
        openDockDispatchModal({ dir, convId: cid });
      } else if (act === 'stop') {
        openConfirmModal({
          title: '停止子代理任务',
          sub: tid,
          desc: '将向 Gemini.app 发送停止指令并释放对应会话槽位，已落盘的中间结果会保留在 .gemini-task 目录中。',
          danger: true,
          okLabel: '确认停止',
          onConfirm: async () => {
            const res = await api(`/api/dock/tasks/${encodeURIComponent(tid)}/stop`, {
              method: 'POST',
              body: JSON.stringify({ convId: cid }),
            });
            getState().dock = res.dock || getState().dock;
            renderDock();
            showStatus(`已发送停止指令 (${tid})`, 'ok');
          },
        });
      } else if (act === 'steer') {
        openDetailModal({
          title: '运行中插话改派',
          sub: `任务 ${tid}`,
          bodyHtml: `
            <div class="dock-brief-block" style="border-top:none;padding:0">
              <label class="label" for="dock-steer-input">输入新的修正或改派指令</label>
              <textarea id="dock-steer-input" class="dock-textarea" rows="5" placeholder="例如：跳过文档修改，优先补齐单元测试并跑通 go test。"></textarea>
            </div>
          `,
          actions: [
            {
              label: '发送插话指令',
              cls: 'primary',
              closeOnDone: true,
              onClick: async () => {
                const msg = $('dock-steer-input')?.value.trim() || '';
                if (!msg) {
                  showStatus('插话内容不能为空', 'warn');
                  $('dock-steer-input')?.focus();
                  return false;
                }
                await api(`/api/dock/tasks/${encodeURIComponent(tid)}/steer`, {
                  method: 'POST',
                  body: JSON.stringify({ convId: cid, message: msg }),
                });
                showStatus('已下发中途插话指令', 'ok');
                loadDock(false);
              },
            },
          ],
        });
      }
    });

    // 派发模态框事件
    $('dd-close-btn')?.addEventListener('click', () => closeModal($('dock-dispatch-modal')));
    $('dd-cancel-btn')?.addEventListener('click', () => closeModal($('dock-dispatch-modal')));
    $('dd-check-mount')?.addEventListener('click', async () => {
      const dir = $('dd-dir')?.value.trim();
      if (!dir) return;
      const hint = $('dd-mount-hint');
      hint.hidden = false;
      hint.textContent = '校验挂载中…';
      try {
        const res = await api('/api/dock/resolve-mount', { method: 'POST', body: JSON.stringify({ dir }) });
        const r = res.result || {};
        if (r.folder_mode === 'exact' || r.folder_mode === 'parent') {
          hint.textContent = `✓ 已命中（${r.folder_mode}）→ ${r.mount_dir}`;
        } else {
          hint.textContent = '⚠ 未在当前账号的已连接父目录内，请先关联父目录';
        }
      } catch (err) {
        hint.textContent = '校验失败：' + humanizeError(err);
      }
    });
    $('dock-dispatch-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const errBox = $('dd-error');
      const submitBtn = $('dd-submit-btn');
      errBox.hidden = true;
      const body = {
        dir: $('dd-dir').value.trim(),
        briefText: $('dd-brief').value,
        convId: $('dd-conv-id').value.trim(),
        convTitle: $('dd-conv-title').value.trim(),
        timeoutMin: Number($('dd-timeout').value || 15),
        qualityGate: getSwitch('dd-quality-gate'),
        allowFolderMenu: getSwitch('dd-allow-menu'),
      };
      setBtnBusy(submitBtn, true, '派发中…');
      try {
        const res = await api('/api/dock/dispatch', { method: 'POST', body: JSON.stringify(body) });
        getState().dock = res.dock || getState().dock;
        closeModal($('dock-dispatch-modal'));
        renderDock();
        showStatus(`后台任务已入队 (${res.taskId || 'ok'})`, 'ok');
      } catch (err) {
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      } finally {
        setBtnBusy(submitBtn, false);
      }
    });

    // 预建槽位模态框事件
    $('dp-close-btn')?.addEventListener('click', () => closeModal($('dock-prepare-modal')));
    $('dp-cancel-btn')?.addEventListener('click', () => closeModal($('dock-prepare-modal')));
    $('dock-prepare-form')?.addEventListener('submit', async (e) => {
      e.preventDefault();
      const errBox = $('dp-error');
      const submitBtn = $('dp-submit-btn');
      errBox.hidden = true;
      setBtnBusy(submitBtn, true, '预建中…');
      try {
        const res = await api('/api/dock/pool/prepare', {
          method: 'POST',
          body: JSON.stringify({
            dir: $('dp-dir').value.trim(),
            count: Number($('dp-count').value || 2),
          }),
        });
        getState().dock = res.dock || getState().dock;
        closeModal($('dock-prepare-modal'));
        renderDock();
        showStatus(`已预建 ${(res.created || []).length} 个复用槽位`, 'ok');
      } catch (err) {
        errBox.textContent = humanizeError(err);
        errBox.hidden = false;
      } finally {
        setBtnBusy(submitBtn, false);
      }
    });
  }

  Object.assign(NS, {
    syncDockOffloadControls,
    syncDockNavBadge,
    renderOverviewFleet,
    loadGeminiDockFleet,
    setDockCpTab,
    loadDockGuardian,
    loadDockConversations,
    loadDockSkills,
    loadDockControlPlane,
    renderDockGuardianPane,
    renderDockConversationsPane,
    renderDockSkillsListOnly,
    renderDockSkillsPane,
    loadDock,
    renderDock,
    openDockDispatchModal,
    openDockPrepareModal,
    openDockTaskResult,
    wireDockEvents,
  });
})();
