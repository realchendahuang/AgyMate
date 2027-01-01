import Cocoa
import ApplicationServices
import Darwin
import Foundation
import IOKit.pwr_mgt

func handleCmdConvOps(cmd: String, args: [String]) {
    if cmd == "conv-status-batch" {
        var requestedIds: [String] = []
        var requestedSet: Set<String> = []
        var hasExplicitFilter = false
        var i = 1
        while i < args.count {
            if args[i] == "--conv-id" || args[i] == "--conv-ids" {
                hasExplicitFilter = true
                if i + 1 < args.count {
                    for part in args[i + 1].split(separator: ",") {
                        let cid = String(part).trimmingCharacters(in: .whitespacesAndNewlines)
                        if !cid.isEmpty && !requestedSet.contains(cid) {
                            requestedIds.append(cid)
                            requestedSet.insert(cid)
                        }
                    }
                    i += 2
                } else {
                    i += 1
                }
            } else {
                i += 1
            }
        }
        if hasExplicitFilter && requestedIds.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "conv-status-batch 的 --conv-id 参数不能为空"))
        }
        func makeNotFoundBatchMap(_ ids: [String]) -> [String: BatchConvStatus] {
            var out: [String: BatchConvStatus] = [:]
            for cid in ids {
                out[cid] = BatchConvStatus(
                    conv_found: false,
                    in_progress: false,
                    needs_attention: false,
                    sidebar_desc: ""
                )
            }
            return out
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "Gemini.app 未运行",
                gemini_running: false,
                conversations: makeNotFoundBatchMap(requestedIds)
            ))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        // 真密码锁屏/入口状态未知时禁止触碰侧边栏，保持 ok=true/code=0 契约并附带锁屏/息屏诊断字段。
        let entrySnap = readScreenLockSleepSnapshot()
        if entrySnap.isPasswordRequiredFailSafe {
            let failure = snapshotFailureContext(entrySnap)
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "未能读取 Gemini 主窗口或侧边栏",
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                conversations: makeNotFoundBatchMap(requestedIds)
            ))
        }
        let tScan0 = CFAbsoluteTimeGetCurrent()
        guard let mw0 = getMainWindow(axApp) else {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "未能读取 Gemini 主窗口或侧边栏",
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                conversations: makeNotFoundBatchMap(requestedIds)
            ))
        }
        let activeFilter: Set<String>? = hasExplicitFilter ? requestedSet : nil
        var items = listSidebarConversations(mw0, filterIds: activeFilter)
        if items.isEmpty && !hasAnySidebarConversation(mw0) {
            if ensureSidebarVisible(axApp), let mw1 = getMainWindow(axApp) {
                items = listSidebarConversations(mw1, filterIds: activeFilter)
            } else if getMainWindow(axApp) == nil {
                let failure = snapshotFailureContext()
                emitAndExit(JSONResult(
                    ok: true,
                    code: 0,
                    message: "未能读取 Gemini 主窗口或侧边栏",
                    gemini_running: true,
                    screen_locked: failure.snapshot.screenLocked,
                    display_asleep: failure.snapshot.displayAsleep,
                    password_required: failure.snapshot.isPasswordRequiredFailSafe,
                    keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                    grace_remaining_sec: failure.snapshot.graceRemainingSec,
                    screen_saver_running: failure.snapshot.screenSaverRunning,
                    window_unavailable_reason: failure.reason.rawValue,
                    conversations: makeNotFoundBatchMap(requestedIds)
                ))
            }
        }
        let sidebarScanMs = round((CFAbsoluteTimeGetCurrent() - tScan0) * 10000.0) / 10.0

        var conversations: [String: BatchConvStatus] = [:]
        if hasExplicitFilter {
            var byId: [String: SidebarConvItem] = [:]
            for it in items where byId[it.id] == nil {
                byId[it.id] = it
            }
            for cid in requestedIds {
                if let item = byId[cid] {
                    let needsAttention = isSidebarItemNeedsAttention(item.desc)
                    let sidebarBusy = isSidebarItemBusy(item.desc)
                    let rl = detectRateLimitNotice(item.desc) != nil
                    conversations[cid] = BatchConvStatus(
                        conv_found: true,
                        in_progress: sidebarBusy,
                        needs_attention: needsAttention,
                        sidebar_desc: item.desc,
                        rate_limited: rl ? true : nil
                    )
                } else {
                    conversations[cid] = BatchConvStatus(
                        conv_found: false,
                        in_progress: false,
                        needs_attention: false,
                        sidebar_desc: "",
                        rate_limited: nil
                    )
                }
            }
        } else {
            for item in items where conversations[item.id] == nil {
                let needsAttention = isSidebarItemNeedsAttention(item.desc)
                let sidebarBusy = isSidebarItemBusy(item.desc)
                let rl = detectRateLimitNotice(item.desc) != nil
                conversations[item.id] = BatchConvStatus(
                    conv_found: true,
                    in_progress: sidebarBusy,
                    needs_attention: needsAttention,
                    sidebar_desc: item.desc,
                    rate_limited: rl ? true : nil
                )
            }
        }

        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "已批量读取侧边栏会话状态（共 \(conversations.count) 条）",
            gemini_running: true,
            step_timings_ms: [
                "sidebar_scan_ms": sidebarScanMs,
            ],
            conversations: conversations
        ))
    }

    if cmd == "conv-status" {
        var convId = ""
        var allowTool = false
        var policyPathArg: String? = nil
        var stateDirArg: String? = nil
        var i = 1
        while i < args.count {
            if args[i] == "--conv-id", i + 1 < args.count {
                convId = args[i + 1]
                i += 2
            } else if args[i] == "--allow-tool-confirmation" {
                allowTool = true
                i += 1
            } else if args[i] == "--policy", i + 1 < args.count {
                policyPathArg = args[i + 1]
                i += 2
            } else if args[i] == "--state-dir", i + 1 < args.count {
                stateDirArg = args[i + 1]
                i += 2
            } else {
                i += 1
            }
        }
        if convId.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "conv-status 需要 --conv-id 参数"))
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "Gemini.app 未运行",
                gemini_running: false,
                conv_id: convId,
                conv_found: false,
                in_progress: false,
                needs_attention: false
            ))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        // 真密码锁屏/入口状态未知时禁止触碰侧边栏，同时保持 conv-status 原 ok=true/code=0 契约并附带锁屏/息屏诊断字段。
        let entrySnap = readScreenLockSleepSnapshot()
        if entrySnap.isPasswordRequiredFailSafe {
            let failure = snapshotFailureContext(entrySnap)
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "未能读取 Gemini 主窗口或侧边栏",
                gemini_running: true,
                conv_id: convId,
                conv_found: false,
                in_progress: false,
                needs_attention: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        let tSidebar0 = CFAbsoluteTimeGetCurrent()
        guard ensureSidebarVisible(axApp), getMainWindow(axApp) != nil else {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "未能读取 Gemini 主窗口或侧边栏",
                gemini_running: true,
                conv_id: convId,
                conv_found: false,
                in_progress: false,
                needs_attention: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        let ensureSidebarMs = round((CFAbsoluteTimeGetCurrent() - tSidebar0) * 10000.0) / 10.0
        let tFind0 = CFAbsoluteTimeGetCurrent()
        let search = findSidebarConversationWithScroll(axApp, convId: convId)
        let findConvMs = round((CFAbsoluteTimeGetCurrent() - tFind0) * 10000.0) / 10.0
        guard let item = search.item else {
            let tRestore0 = CFAbsoluteTimeGetCurrent()
            let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
            let restoreMs = round((CFAbsoluteTimeGetCurrent() - tRestore0) * 10000.0) / 10.0
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "侧边栏未找到该会话",
                gemini_running: true,
                conv_id: convId,
                conv_found: false,
                in_progress: false,
                needs_attention: false,
                sidebar_scrolled: search.scrolled,
                sidebar_scroll_before: search.scrollBefore,
                sidebar_scroll_after: scrollAfter,
                step_timings_ms: [
                    "ensure_sidebar_ms": ensureSidebarMs,
                    "find_conv_ms": findConvMs,
                    "restore_scroll_ms": restoreMs,
                ]
            ))
        }
        let needsAttention = isSidebarItemNeedsAttention(item.desc)
        let sidebarBusy = isSidebarItemBusy(item.desc)
        let sel = isElementOrRowSelected(item.element)
        let isSelected = sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected
        var toolAllowed: String?
        if needsAttention && allowTool {
            if !isSelected { axPress(item.element) }
            let selected = waitUntil(timeoutSec: kConvSwitchTimeoutSec) {
                guard let window = getMainWindow(axApp),
                      let current = findSidebarConversationById(window, convId: convId) else { return false }
                let state = isElementOrRowSelected(current.element)
                return state.btnSelected || state.btnValueSelected || state.parentRowSelected
            }
            if !isSelected && selected {
                // 给 SwiftUI 内容区 180ms 完成确认卡片渲染，避免切完会话立刻扫空再干等下一个巡检周期
                usleep(180_000)
            }
            if selected, let window = getMainWindow(axApp) {
                toolAllowed = allowToolConfirmation(window, policyPath: policyPathArg, stateDir: stateDirArg, convId: convId)
            }
        }
        let tStop0 = CFAbsoluteTimeGetCurrent()
        let mwNow = getMainWindow(axApp)
        let stopRoot = mwNow.flatMap { findContentContainer($0) } ?? mwNow
        let stopDepth = (mwNow != nil && stopRoot === mwNow!) ? 18 : 14
        let hasStop = (isSelected && stopRoot != nil) ? (axFind(stopRoot!, maxDepth: stopDepth, pred: { axString($0, "AXIdentifier") == "stop_button" }) != nil) : false
        let stopCheckMs = round((CFAbsoluteTimeGetCurrent() - tStop0) * 10000.0) / 10.0
        let inProgress = sidebarBusy || hasStop
        var limitHint = detectRateLimitNotice(item.desc)
        if limitHint == nil, isSelected, let wRate = mwNow {
            limitHint = detectRateLimitInContent(wRate)
        }
        var taskLimitHint = detectTaskLimitNotice(item.desc)
        if taskLimitHint == nil, isSelected, let wRate = mwNow {
            taskLimitHint = detectTaskLimitInContent(wRate)
        }
        let rateLimited = (limitHint != nil)
        let taskLimitReached = (taskLimitHint != nil)
        let tRestore0 = CFAbsoluteTimeGetCurrent()
        let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        let restoreMs = round((CFAbsoluteTimeGetCurrent() - tRestore0) * 10000.0) / 10.0
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: taskLimitReached ? "Gemini.app 已达同时运行任务上限(15)" : (rateLimited ? "会话触发配额或速率限制" : (needsAttention ? "会话需要注意(等待确认)" : (inProgress ? "会话进行中" : "会话已停止"))),
            gemini_running: true,
            conv_id: convId,
            conv_found: true,
            in_progress: inProgress,
            needs_attention: needsAttention,
            sidebar_busy: sidebarBusy,
            has_stop_button: hasStop,
            sidebar_desc: item.desc,
            sidebar_scrolled: search.scrolled,
            sidebar_scroll_before: search.scrollBefore,
            sidebar_scroll_after: scrollAfter,
            tool_allowed: toolAllowed,
            step_timings_ms: [
                "ensure_sidebar_ms": ensureSidebarMs,
                "find_conv_ms": findConvMs,
                "stop_button_ms": stopCheckMs,
                "restore_scroll_ms": restoreMs,
            ],
            rate_limited: rateLimited,
            task_limit_reached: taskLimitReached ? true : nil,
            limit_hint: limitHint ?? taskLimitHint
        ))
    }

    if cmd == "continue-conv" {
        var convId = ""
        var mountDir = ""
        var prompt = ""
        var targetModel = ""
        var requestedTool = ""
        var requestedMode = ""
        var attachments: [String] = []
        var i = 1
        while i < args.count {
            if args[i] == "--conv-id", i + 1 < args.count {
                convId = args[i + 1]
                i += 2
            } else if args[i] == "--mount-dir", i + 1 < args.count {
                mountDir = args[i + 1]
                i += 2
            } else if args[i] == "--prompt", i + 1 < args.count {
                prompt = args[i + 1]
                i += 2
            } else if args[i] == "--model", i + 1 < args.count {
                targetModel = args[i + 1]
                i += 2
            } else if args[i] == "--attach", i + 1 < args.count {
                attachments.append(canonicalPath(args[i + 1]))
                i += 2
            } else if args[i] == "--tool", i + 1 < args.count {
                requestedTool = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
                i += 2
            } else if args[i] == "--mode", i + 1 < args.count {
                requestedMode = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                i += 2
            } else {
                i += 1
            }
        }
        if convId.isEmpty || mountDir.isEmpty || prompt.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "continue-conv 需要 --conv-id、--mount-dir 与 --prompt 参数"))
        }
        if !kValidDispatchModes.contains(requestedMode) {
            emitAndExit(JSONResult(ok: false, code: 2, error: "continue-conv 不支持的 --mode 参数：\(requestedMode)（支持 task|chat|research|image|video|music）"))
        }
        for att in attachments {
            if !FileManager.default.fileExists(atPath: att) {
                emitAndExit(JSONResult(ok: false, code: 2, error: "continue-conv 附件文件不存在：\(att)"))
            }
        }
        let mountCanonical = canonicalPath(mountDir)
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法续跑", conv_id: convId, continued: false))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        // 先走统一安全窗口获取与 fail-safe 校验：真密码锁屏或唤醒失败时立刻 code=11 早退，严禁继续操作侧边栏。
        let mw0: AXUIElement
        switch getMainWindowWithSafeWakeDetailed(axApp) {
        case .window(let win):
            mw0 = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法续跑", context: failure),
                conv_id: convId,
                continued: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
        registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
        defer { _ = runPendingDesktopRestoreIfNeeded() }
        guard ensureSidebarVisible(axApp), getMainWindow(axApp) != nil else {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法续跑", context: failure),
                conv_id: convId,
                continued: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        dismissStaleDialogs(axApp)

        let search = findSidebarConversationWithScroll(axApp, convId: convId)
        func finishContinue(_ res: JSONResult) -> Never {
            var out = res
            let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
            out.sidebar_scrolled = search.scrolled
            out.sidebar_scroll_before = search.scrollBefore
            out.sidebar_scroll_after = scrollAfter
            emitAndExit(out)
        }

        guard let foundItem = search.item else {
            finishContinue(JSONResult(
                ok: false,
                code: 13,
                error: "防串话护栏拦截：侧边栏未找到本件租用的会话 \(convId)",
                mount_dir: mountCanonical,
                conv_id: convId,
                conv_found: false,
                continued: false
            ))
        }
        let btnNow = foundItem.element

        let descNow = axString(btnNow, kAXDescriptionAttribute)
        if isSidebarItemNeedsAttention(descNow) {
            finishContinue(JSONResult(
                ok: true,
                code: 0,
                message: "侧边栏显示会话需要注意(等待确认)，跳过续跑",
                mount_dir: mountCanonical,
                conv_id: convId,
                conv_found: true,
                in_progress: false,
                needs_attention: true,
                sidebar_busy: false,
                sidebar_desc: descNow,
                continued: false
            ))
        }
        if isSidebarItemBusy(descNow) {
            finishContinue(JSONResult(
                ok: true,
                code: 0,
                message: "侧边栏显示会话仍在进行中，跳过续跑",
                mount_dir: mountCanonical,
                conv_id: convId,
                conv_found: true,
                in_progress: true,
                needs_attention: false,
                sidebar_busy: true,
                sidebar_desc: descNow,
                continued: false
            ))
        }

        let allConnected = readAuthorizedConnectedFolders()
        var pressFallbackSelected = false
        let pressErr = axPress(btnNow)
        if pressErr != .success {
            let alreadySelected: Bool
            if let wNow = getMainWindow(axApp) {
                alreadySelected = isSidebarConversationAlreadySelected(
                    btnNow,
                    convId: convId,
                    window: wNow,
                    mountCanonical: mountCanonical,
                    allConnected: allConnected
                )
            } else {
                alreadySelected = false
            }
            if alreadySelected {
                pressFallbackSelected = true
            } else {
                finishContinue(JSONResult(
                    ok: false,
                    code: 14,
                    error: "后台切换到会话 \(convId) 失败（AXError \(pressErr.rawValue)）",
                    mount_dir: mountCanonical,
                    conv_id: convId,
                    conv_found: true,
                    continued: false,
                    press_fallback_selected: false
                ))
            }
        }

        let settled = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
            guard let w2 = getMainWindow(axApp) else { return false }
            return findComposerTextArea(w2) != nil
        }
        guard settled else {
            finishContinue(JSONResult(
                ok: false,
                code: 14,
                error: "切换到会话 \(convId) 后等待输入框就绪超时",
                mount_dir: mountCanonical,
                conv_id: convId,
                conv_found: true,
                continued: false,
                press_fallback_selected: pressFallbackSelected
            ))
        }
        usleep(120_000) // 依据: 等待右侧正文与目录芯片完成渲染; 实测: 80-120ms 稳定

        guard let wCheck = getMainWindow(axApp) else {
            let failure = snapshotFailureContext()
            finishContinue(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("切换会话后主窗口句柄失效", context: failure),
                conv_id: convId,
                continued: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }

        // 切入本件会话后二次核对正文 stop_button，防止侧边栏文案滞后导致向仍在跑的会话发续跑
        if findStopButton(wCheck) != nil {
            finishContinue(JSONResult(
                ok: true,
                code: 0,
                message: "正文检测到 stop_button，会话仍在进行中，跳过续跑",
                mount_dir: mountCanonical,
                conv_id: convId,
                conv_found: true,
                in_progress: true,
                sidebar_busy: false,
                has_stop_button: true,
                sidebar_desc: descNow,
                continued: false,
                press_fallback_selected: pressFallbackSelected
            ))
        }

        if findBackupLimitContinueButton(wCheck) != nil {
            let skipped = dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: 0.0)
            if skipped {
                finishContinue(JSONResult(
                    ok: true,
                    code: 0,
                    message: "切入本件会话发现备份上限提示并已后台点击继续，暂不消耗续跑次数",
                    mount_dir: mountCanonical,
                    backup_skipped: true,
                    conv_id: convId,
                    conv_found: true,
                    in_progress: true,
                    sidebar_busy: false,
                    has_stop_button: false,
                    sidebar_desc: descNow,
                    continued: false,
                    press_fallback_selected: pressFallbackSelected
                ))
            }
        }

        // 防串话护栏：核对目录芯片与正文均含本件 mount_dir 完整路径
        if !conversationMatchesMountDir(wCheck, mountCanonical: mountCanonical, allConnected: allConnected) ||
           !conversationBodyHasMountPath(wCheck, mountCanonical: mountCanonical) {
            finishContinue(JSONResult(
                ok: false,
                code: 13,
                error: "防串话护栏拦截：会话 \(convId) 正文未包含本件挂载路径 \(mountCanonical) 或目录标签不匹配，拒绝发送续跑提示",
                mount_dir: mountCanonical,
                conv_id: convId,
                conv_found: true,
                in_progress: false,
                continued: false,
                press_fallback_selected: pressFallbackSelected
            ))
        }

        if !isConversationIdleAndReady(wCheck) {
            finishContinue(JSONResult(
                ok: false,
                code: 14,
                error: "会话 \(convId) 当前输入框不可用，无法发送续跑提示",
                mount_dir: mountCanonical,
                conv_id: convId,
                conv_found: true,
                in_progress: false,
                continued: false,
                press_fallback_selected: pressFallbackSelected
            ))
        }

        var finalModel = readCurrentModelName(axApp) ?? ""
        var modelChanged = false
        if !targetModel.isEmpty {
            let mRes = selectModelIfNeeded(axApp, targetModel: targetModel)
            finalModel = mRes.currentModel
            modelChanged = mRes.changed
            if !mRes.ok {
                finishContinue(JSONResult(
                    ok: false,
                    code: 14,
                    error: mRes.error ?? "在原会话切换模型失败",
                    mount_dir: mountCanonical,
                    conv_id: convId,
                    conv_found: true,
                    in_progress: false,
                    continued: false,
                    press_fallback_selected: pressFallbackSelected,
                    model_tier: finalModel,
                    model_readable: !finalModel.isEmpty,
                    model_changed: false,
                    available_models: mRes.availableModels.isEmpty ? nil : mRes.availableModels
                ))
            }
        }

        let effectiveToolCont = !requestedTool.isEmpty ? requestedTool : (kLightweightToolModes.contains(requestedMode) ? requestedMode : "")
        let toolAppliedCont: Bool? = effectiveToolCont.isEmpty ? nil : selectAttachToolIfAvailable(axApp, toolName: effectiveToolCont)
        let modeAppliedCont: Bool? = requestedMode.isEmpty ? nil : (requestedMode == "task" || requestedMode == "chat" || (toolAppliedCont == true))
        let attachViaUiCont: Bool? = attachments.isEmpty ? nil : false

        let sent = inputAndSendPromptBackground(axApp, prompt: prompt)
        if !sent.ok {
            finishContinue(JSONResult(
                ok: false,
                code: 14,
                error: sent.error ?? "在原会话发送续跑提示失败",
                mount_dir: mountCanonical,
                backup_skipped: sent.backupSkipped,
                conv_id: convId,
                conv_found: true,
                in_progress: false,
                continued: false,
                press_fallback_selected: pressFallbackSelected,
                model_tier: finalModel,
                model_readable: !finalModel.isEmpty,
                model_changed: modelChanged,
                attach_via_ui: attachViaUiCont,
                attachments: attachments.isEmpty ? nil : attachments,
                requested_tool: requestedTool.isEmpty ? nil : requestedTool,
                requested_mode: requestedMode.isEmpty ? nil : requestedMode,
                tool_applied: toolAppliedCont,
                mode_applied: modeAppliedCont,
                task_limit_reached: sent.taskLimitReached ? true : nil,
                limit_hint: sent.limitHint
            ))
        }

        finishContinue(JSONResult(
            ok: true,
            code: 0,
            message: pressFallbackSelected ? "会话已处于选中态，已在原会话发送续跑提示" : "已在原会话发送续跑提示",
            mount_dir: mountCanonical,
            backup_skipped: sent.backupSkipped,
            conv_id: convId,
            conv_found: true,
            in_progress: false,
            sidebar_busy: false,
            has_stop_button: false,
            sidebar_desc: descNow,
            continued: true,
            press_fallback_selected: pressFallbackSelected,
            model_tier: finalModel,
            model_readable: !finalModel.isEmpty,
            model_changed: modelChanged,
            attach_via_ui: attachViaUiCont,
            attachments: attachments.isEmpty ? nil : attachments,
            requested_tool: requestedTool.isEmpty ? nil : requestedTool,
            requested_mode: requestedMode.isEmpty ? nil : requestedMode,
            tool_applied: toolAppliedCont,
            mode_applied: modeAppliedCont
        ))
    }

    if cmd == "stop-conv" || cmd == "click-stop" {
        var convId = ""
        // 依据: 点击停止按钮后等待 Gemini.app 收起 stop_button 的默认上限 10 秒，兼顾响应速度与慢停场景。
        var waitSec: Double = 10.0
        var i = 1
        while i < args.count {
            if args[i] == "--conv-id", i + 1 < args.count {
                convId = args[i + 1]
                i += 2
            } else if args[i] == "--wait-sec", i + 1 < args.count {
                if let v = Double(args[i + 1]), v > 0 {
                    waitSec = v
                }
                i += 2
            } else {
                i += 1
            }
        }
        if convId.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "\(cmd) 需要 --conv-id 参数", stopped: false))
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法停止会话", conv_id: convId, stopped: false))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        // 先走统一安全窗口获取与 fail-safe 校验：真密码锁屏或唤醒失败时立刻 code=11 早退，严禁继续操作侧边栏。
        switch getMainWindowWithSafeWakeDetailed(axApp) {
        case .window:
            break
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法停止会话", context: failure),
                conv_id: convId,
                stopped: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        guard ensureSidebarVisible(axApp), getMainWindow(axApp) != nil else {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法停止会话", context: failure),
                conv_id: convId,
                stopped: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        let search = findSidebarConversationWithScroll(axApp, convId: convId)
        func finishStop(_ res: JSONResult) -> Never {
            var out = res
            let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
            out.sidebar_scrolled = search.scrolled
            out.sidebar_scroll_before = search.scrollBefore
            out.sidebar_scroll_after = scrollAfter
            emitAndExit(out)
        }
        guard let foundItem = search.item else {
            finishStop(JSONResult(
                ok: false,
                code: 13,
                error: "侧边栏未找到会话 \(convId)，无法停止",
                conv_id: convId,
                conv_found: false,
                in_progress: false,
                stopped: false
            ))
        }
        let btnNow = foundItem.element
        let sel0 = isElementOrRowSelected(btnNow)
        if !(sel0.btnSelected || sel0.btnValueSelected || sel0.parentRowSelected) {
            axPress(btnNow)
            let selected = waitUntil(timeoutSec: kConvSwitchTimeoutSec) {
                guard let mw = getMainWindow(axApp),
                      let current = listSidebarConversations(mw).first(where: { $0.id == convId }) else { return false }
                let state = isElementOrRowSelected(current.element)
                return state.btnSelected || state.btnValueSelected || state.parentRowSelected
            }
            guard selected else {
                finishStop(JSONResult(ok: false, code: 14, error: "未确认已切到目标会话", conv_id: convId, stopped: false))
            }
        }
        guard let mw = getMainWindow(axApp) else {
            let failure = snapshotFailureContext()
            finishStop(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("切换会话后主窗口句柄失效", context: failure),
                conv_id: convId,
                conv_found: true,
                stopped: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        let stopBtn = findStopButton(mw)
        let descBefore = axString(btnNow, kAXDescriptionAttribute)
        if stopBtn == nil && !isSidebarItemBusy(descBefore) {
            finishStop(JSONResult(
                ok: true,
                code: 0,
                message: "会话已处于停止状态",
                conv_id: convId,
                conv_found: true,
                in_progress: false,
                sidebar_busy: false,
                has_stop_button: false,
                sidebar_desc: descBefore,
                stopped: true
            ))
        }
        if let sbtn = stopBtn {
            let perr = axPress(sbtn)
            if perr != .success {
                finishStop(JSONResult(
                    ok: false,
                    code: 14,
                    error: "点击 stop_button 失败（AXError \(perr.rawValue)）",
                    conv_id: convId,
                    conv_found: true,
                    in_progress: true,
                    has_stop_button: true,
                    stopped: false
                ))
            }
        }
        // 依据: 每 200ms 轮询一次 stop_button 与侧边栏忙态，确认会话真正停下。
        let stoppedOk = waitUntil(timeoutSec: waitSec, intervalMs: 200) {
            guard let wNow = getMainWindow(axApp) else { return false }
            let hasStopNow = findStopButton(wNow) != nil
            let descNow = axString(btnNow, kAXDescriptionAttribute)
            return !hasStopNow && !isSidebarItemBusy(descNow)
        }
        let descAfter = axString(btnNow, kAXDescriptionAttribute)
        if stoppedOk {
            finishStop(JSONResult(
                ok: true,
                code: 0,
                message: "已点击停止并确认会话停下",
                conv_id: convId,
                conv_found: true,
                in_progress: false,
                sidebar_busy: false,
                has_stop_button: false,
                sidebar_desc: descAfter,
                stopped: true
            ))
        }
        finishStop(JSONResult(
            ok: false,
            code: 14,
            error: "点击停止后等待 \(String(format: "%.1f", waitSec))s 超时，会话仍在运行",
            conv_id: convId,
            conv_found: true,
            in_progress: true,
            sidebar_busy: isSidebarItemBusy(descAfter),
            has_stop_button: true,
            sidebar_desc: descAfter,
            stopped: false
        ))
    }

    if cmd == "rename-conv" {
        var convId = ""
        var newTitle = ""
        var i = 1
        while i < args.count {
            if args[i] == "--conv-id", i + 1 < args.count {
                convId = args[i + 1]
                i += 2
            } else if args[i] == "--title", i + 1 < args.count {
                newTitle = args[i + 1]
                i += 2
            } else {
                i += 1
            }
        }
        newTitle = newTitle.trimmingCharacters(in: .whitespacesAndNewlines)
        if convId.isEmpty || newTitle.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "rename-conv 需要 --conv-id 与 --title 参数", renamed: false))
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法重命名会话", conv_id: convId, renamed: false))
        }
        if app.isHidden {
            emitAndExit(JSONResult(
                ok: false,
                code: 14,
                error: "Gemini.app 当前处于最小化或隐藏状态，跳过重命名以避免 macOS 滞后弹出 AXSheet（保持普通后台窗口即可正常静默重命名）",
                conv_id: convId,
                renamed: false
            ))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        // 先尝试安全唤醒与 fail-safe 校验：真密码锁屏或唤醒失败时立刻 code=11 早退，严禁继续操作侧边栏；
        // 拿到主窗口后再校验最小化，防止免密护盾解除后暴露出的最小化窗口绕过 AXSheet 保护直接触发重命名。
        let mwPre: AXUIElement
        switch getMainWindowWithSafeWakeDetailed(axApp) {
        case .window(let win):
            mwPre = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法重命名会话", context: failure),
                conv_id: convId,
                renamed: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        if axBool(mwPre, kAXMinimizedAttribute) == true {
            emitAndExit(JSONResult(
                ok: false,
                code: 14,
                error: "Gemini.app 当前处于最小化或隐藏状态，跳过重命名以避免 macOS 滞后弹出 AXSheet（保持普通后台窗口即可正常静默重命名）",
                conv_id: convId,
                renamed: false
            ))
        }
        guard ensureSidebarVisible(axApp), getMainWindow(axApp) != nil else {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法重命名会话", context: failure),
                conv_id: convId,
                renamed: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        dismissStaleDialogs(axApp)
        let search = findSidebarConversationWithScroll(axApp, convId: convId)
        func finishRename(_ res: JSONResult) -> Never {
            var out = res
            let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
            out.sidebar_scrolled = search.scrolled
            out.sidebar_scroll_before = search.scrollBefore
            out.sidebar_scroll_after = scrollAfter
            emitAndExit(out)
        }
        guard let foundItem = search.item else {
            finishRename(JSONResult(
                ok: false,
                code: 13,
                error: "侧边栏未找到会话 \(convId)，无法重命名",
                conv_id: convId,
                conv_found: false,
                renamed: false
            ))
        }
        let btnNow = foundItem.element

        func findRenameMenuItem(_ menu: AXUIElement) -> AXUIElement? {
            var items: [AXUIElement] = []
            axFindAll(menu, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &items)
            for it in items {
                let t = axString(it, kAXTitleAttribute)
                let d = axString(it, kAXDescriptionAttribute)
                if isRenameMenuItem(title: t, desc: d) {
                    return it
                }
            }
            return nil
        }

        func findOpenContextMenu() -> AXUIElement? {
            // 实测(v1.153): Gemini 侧栏每个会话 AXCell 内自带与按钮同级的 AXMenu（id=sidebar.conversation.<cid>），
            // 优先在 btnNow 同级/父节点内按 convId 精确匹配，避免误命中其他会话的隐藏 AXMenu。
            if let parent = axParent(btnNow) {
                for child in axChildren(parent) {
                    if axString(child, kAXRoleAttribute) == "AXMenu" {
                        let mid = axString(child, "AXIdentifier")
                        let hasRename = findRenameMenuItem(child) != nil
                        let fw = Double(axFrame(child)?.size.width ?? 0)
                        if isMatchingConversationContextMenu(
                            menuId: mid,
                            hasRenameItem: hasRename,
                            frameWidth: fw,
                            targetConvId: convId,
                            inTargetCell: true
                        ) {
                            return child
                        }
                    }
                }
            }
            if let mw = getMainWindow(axApp) {
                var menus: [AXUIElement] = []
                axFindAll(mw, maxDepth: kRenameMenuScanDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
                for m in menus {
                    let mid = axString(m, "AXIdentifier")
                    let hasRename = findRenameMenuItem(m) != nil
                    let fw = Double(axFrame(m)?.size.width ?? 0)
                    if isMatchingConversationContextMenu(
                        menuId: mid,
                        hasRenameItem: hasRename,
                        frameWidth: fw,
                        targetConvId: convId,
                        inTargetCell: false
                    ) {
                        return m
                    }
                }
            }
            for child in axChildren(axApp) {
                if axString(child, kAXRoleAttribute) == "AXMenu" {
                    let mid = axString(child, "AXIdentifier")
                    let hasRename = findRenameMenuItem(child) != nil
                    let fw = Double(axFrame(child)?.size.width ?? 0)
                    if isMatchingConversationContextMenu(
                        menuId: mid,
                        hasRenameItem: hasRename,
                        frameWidth: fw,
                        targetConvId: convId,
                        inTargetCell: false
                    ) {
                        return child
                    }
                }
                var subMenus: [AXUIElement] = []
                axFindAll(child, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &subMenus)
                for m in subMenus {
                    let mid = axString(m, "AXIdentifier")
                    let hasRename = findRenameMenuItem(m) != nil
                    let fw = Double(axFrame(m)?.size.width ?? 0)
                    if isMatchingConversationContextMenu(
                        menuId: mid,
                        hasRenameItem: hasRename,
                        frameWidth: fw,
                        targetConvId: convId,
                        inTargetCell: false
                    ) {
                        return m
                    }
                }
            }
            return nil
        }

        func findSidebarMoreButton(_ convBtn: AXUIElement) -> AXUIElement? {
            var cur: AXUIElement? = convBtn
            for _ in 0..<kRenameParentMaxHops {
                guard let parent = cur.flatMap({ axParent($0) }) else { break }
                let role = axString(parent, kAXRoleAttribute)
                if role == "AXOutline" || role == "AXScrollArea" { break }
                var candidates: [AXUIElement] = []
                axFindAll(parent, maxDepth: kRenameParentMaxHops, pred: { el in
                    if CFEqual(el, convBtn) { return false }
                    let r = axString(el, kAXRoleAttribute)
                    if r == "AXMenuButton" { return true }
                    guard r == "AXButton" else { return false }
                    let id = axString(el, "AXIdentifier").lowercased()
                    let desc = axString(el, kAXDescriptionAttribute).lowercased()
                    let title = axString(el, kAXTitleAttribute).lowercased()
                    let help = axString(el, kAXHelpAttribute).lowercased()
                    let all = "\(id) \(desc) \(title) \(help)"
                    return all.contains("more") || all.contains("menu") || all.contains("options") ||
                           all.contains("ellipsis") || all.contains("更多") || all.contains("选项") || all.contains("菜单")
                }, out: &candidates)
                if let first = candidates.first {
                    return first
                }
                cur = parent
            }
            return nil
        }

        var openedMenu: AXUIElement? = nil
        if let moreBtn = findSidebarMoreButton(btnNow) {
            _ = axPress(moreBtn)
            _ = waitUntil(timeoutSec: kRenameMenuAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
                openedMenu = findOpenContextMenu()
                return openedMenu != nil
            }
        }
        if openedMenu == nil {
            // 实测(v1.153): 对侧栏按钮调用 AXShowMenu 可能返回 -25204，但同级 AXMenu 仍可被定位与点击。
            _ = AXUIElementPerformAction(btnNow, kAXShowMenuAction as CFString)
            _ = waitUntil(timeoutSec: kRenameMenuAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
                openedMenu = findOpenContextMenu()
                return openedMenu != nil
            }
        }
        if openedMenu == nil, let parent = axParent(btnNow) {
            _ = AXUIElementPerformAction(parent, kAXShowMenuAction as CFString)
            _ = waitUntil(timeoutSec: kRenameMenuAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
                openedMenu = findOpenContextMenu()
                return openedMenu != nil
            }
        }

        guard let menu = openedMenu else {
            finishRename(JSONResult(
                ok: false,
                code: 14,
                error: "未能打开侧边栏会话菜单（未找到更多菜单按钮且 AXShowMenu 未弹出菜单）",
                conv_id: convId,
                conv_found: true,
                renamed: false
            ))
        }
        guard let renameItem = findRenameMenuItem(menu) else {
            _ = axCancel(menu)
            finishRename(JSONResult(
                ok: false,
                code: 14,
                error: "侧边栏会话菜单未找到「重命名/Rename」菜单项，已取消不盲点",
                conv_id: convId,
                conv_found: true,
                renamed: false
            ))
        }

        let pressRenameErr = axPress(renameItem)
        if pressRenameErr != .success {
            _ = axCancel(menu)
            finishRename(JSONResult(
                ok: false,
                code: 14,
                error: "点击重命名菜单项失败（AXError \(pressRenameErr.rawValue)）",
                conv_id: convId,
                conv_found: true,
                renamed: false
            ))
        }

        func findRenameSheetOrDialog() -> AXUIElement? {
            if let mw = getMainWindow(axApp),
               let sheet = axFind(mw, maxDepth: kRenameMenuScanDepth, pred: {
                   let r = axString($0, kAXRoleAttribute)
                   return r == "AXSheet" || r == "AXDialog" || r == "AXPopover"
               }) {
                return sheet
            }
            for win in (axAttr(axApp, kAXWindowsAttribute) as? [AXUIElement] ?? []) {
                let sub = axString(win, kAXSubroleAttribute)
                let role = axString(win, kAXRoleAttribute)
                if sub == "AXDialog" || sub == "AXSystemDialog" || role == "AXSheet" || role == "AXDialog" {
                    return win
                }
            }
            return nil
        }

        func dismissRenameDialogIfPresent() {
            guard let sheet = findRenameSheetOrDialog() else { return }
            if let cancelBtn = axFind(sheet, maxDepth: kRenameMenuScanDepth, pred: {
                guard axString($0, kAXRoleAttribute) == "AXButton" else { return false }
                let id = axString($0, "AXIdentifier").trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                let t = axString($0, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                let d = axString($0, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                if id == "tab_stop_取消" || id == "tab_stop_cancel" { return true }
                return t == "取消" || t == "cancel" || d == "取消" || d == "cancel"
            }) {
                _ = axPress(cancelBtn)
                return
            }
            _ = axCancel(sheet)
        }

        var renameContainer: AXUIElement? = nil
        var renameField: AXUIElement? = nil
        _ = waitUntil(timeoutSec: kRenameFieldAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
            if let sheet = findRenameSheetOrDialog(),
               let tf = axFind(sheet, maxDepth: kRenameMenuScanDepth, pred: {
                   let r = axString($0, kAXRoleAttribute)
                   return r == "AXTextField" || r == "AXTextArea"
               }) {
                renameContainer = sheet
                renameField = tf
                return true
            }
            if let mw = getMainWindow(axApp),
               let area = findSidebarScrollArea(mw),
               let tf = axFind(area, maxDepth: kRenameMenuScanDepth, pred: {
                   axString($0, kAXRoleAttribute) == "AXTextField"
               }) {
                renameContainer = area
                renameField = tf
                return true
            }
            return false
        }

        guard let tf = renameField else {
            dismissRenameDialogIfPresent()
            finishRename(JSONResult(
                ok: false,
                code: 14,
                error: "点击重命名后未找到标题输入框(AXTextField)，已自动尝试关闭残留弹窗",
                conv_id: convId,
                conv_found: true,
                renamed: false
            ))
        }

        let setErr = AXUIElementSetAttributeValue(tf, kAXValueAttribute as CFString, newTitle as CFTypeRef)
        if setErr != .success {
            dismissRenameDialogIfPresent()
            finishRename(JSONResult(
                ok: false,
                code: 14,
                error: "写入重命名标题失败（AXError \(setErr.rawValue)）",
                conv_id: convId,
                conv_found: true,
                renamed: false
            ))
        }
        usleep(120_000) // 依据: 等待 SwiftUI AXTextField 绑定同步后再点击确认按钮

        var confirmed = false
        if let container = renameContainer,
           let confirmBtn = axFind(container, maxDepth: kRenameMenuScanDepth, pred: {
               guard axString($0, kAXRoleAttribute) == "AXButton" else { return false }
               return isRenameConfirmButton(
                   id: axString($0, "AXIdentifier"),
                   title: axString($0, kAXTitleAttribute),
                   desc: axString($0, kAXDescriptionAttribute),
                   enabled: axBool($0, kAXEnabledAttribute)
               )
           }) {
            if axPress(confirmBtn) == .success {
                confirmed = true
            }
        }
        if !confirmed {
            if AXUIElementPerformAction(tf, kAXConfirmAction as CFString) == .success {
                confirmed = true
            }
        }
        guard confirmed else {
            dismissRenameDialogIfPresent()
            finishRename(JSONResult(
                ok: false,
                code: 14,
                error: "未能确认提交重命名标题（未找到确认按钮且 AXConfirm 失败）",
                conv_id: convId,
                conv_found: true,
                renamed: false
            ))
        }

        _ = waitUntil(timeoutSec: kRenameConfirmWaitSec, intervalMs: kRenamePollIntervalMs) {
            guard let mw = getMainWindow(axApp) else { return false }
            if let current = listSidebarConversations(mw).first(where: { $0.id == convId }) {
                if current.desc.contains(newTitle) || axString(current.element, kAXTitleAttribute).contains(newTitle) {
                    return true
                }
            }
            let stillSheet = axFind(mw, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXSheet" }) != nil
            return !stillSheet
        }

        let descAfter: String
        if let mw = getMainWindow(axApp), let current = listSidebarConversations(mw).first(where: { $0.id == convId }) {
            descAfter = current.desc
        } else {
            descAfter = axString(btnNow, kAXDescriptionAttribute)
        }
        finishRename(JSONResult(
            ok: true,
            code: 0,
            message: "已重命名会话",
            conv_id: convId,
            conv_found: true,
            sidebar_desc: descAfter,
            renamed: true,
            conv_title: newTitle
        ))
    }


    if cmd == "delete-conv" {
        var requestedIds: [String] = []
        var requestedSet: Set<String> = []
        var dryRun = false
        var i = 1
        while i < args.count {
            if args[i] == "--conv-id" {
                if i + 1 < args.count {
                    for part in args[i + 1].split(separator: ",") {
                        let cid = String(part).trimmingCharacters(in: .whitespacesAndNewlines)
                        if !cid.isEmpty && !requestedSet.contains(cid) {
                            requestedIds.append(cid)
                            requestedSet.insert(cid)
                        }
                    }
                    i += 2
                } else {
                    emitAndExit(JSONResult(ok: false, code: 2, error: "delete-conv 的 --conv-id 参数不能为空"))
                }
            } else if args[i] == "--dry-run" {
                dryRun = true
                i += 1
            } else {
                i += 1
            }
        }
        if requestedIds.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "delete-conv 需要至少一个 --conv-id 参数"))
        }
        // 硬安全校验：绝不允许删除非 sidebar.conversation.* 或 notebooks/* 项
        for cid in requestedIds {
            if !isValidDeletableConversationId(cid) {
                emitAndExit(JSONResult(
                    ok: false,
                    code: 2,
                    error: "安全拦截：delete-conv 仅允许删除 sidebar.conversation.* 会话，拒绝非法 ID：\(cid)",
                    dry_run: dryRun,
                    failed: [cid]
                ))
            }
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: "Gemini.app 未运行，无法删除会话",
                gemini_running: false,
                dry_run: dryRun,
                failed: requestedIds
            ))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let entrySnap = readScreenLockSleepSnapshot()
        if entrySnap.isPasswordRequiredFailSafe {
            let failure = snapshotFailureContext(entrySnap)
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法删除会话", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                dry_run: dryRun,
                failed: requestedIds
            ))
        }
        guard let mw0 = getMainWindow(axApp) else {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法删除会话", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                dry_run: dryRun,
                failed: requestedIds
            ))
        }
        let snapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
        registerAutoDesktopRestore(snapshot: snapshot, app: app, axApp: axApp)
        defer { _ = runPendingDesktopRestoreIfNeeded() }

        func isConversationBusyInSidebarOrWindow(_ item: SidebarConvItem, window mw: AXUIElement) -> Bool {
            if isSidebarItemBusy(item.desc) { return true }
            let sel = isElementOrRowSelected(item.element)
            if sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected {
                if findStopButton(mw) != nil { return true }
            }
            return false
        }

        if dryRun {
            var visibleItems = listSidebarConversations(mw0, filterIds: requestedSet)
            if visibleItems.isEmpty && !hasAnySidebarConversation(mw0) {
                if ensureSidebarVisible(axApp), let mw1 = getMainWindow(axApp) {
                    visibleItems = listSidebarConversations(mw1, filterIds: requestedSet)
                }
            }
            let mwCheck = getMainWindow(axApp) ?? mw0
            var byId: [String: SidebarConvItem] = [:]
            for it in visibleItems where byId[it.id] == nil { byId[it.id] = it }
            var matchedIds: [String] = []
            var missingIds: [String] = []
            var skippedBusyIds: [String] = []
            for cid in requestedIds {
                guard let item = byId[cid] else {
                    missingIds.append(cid)
                    continue
                }
                if isConversationBusyInSidebarOrWindow(item, window: mwCheck) {
                    skippedBusyIds.append(cid)
                } else {
                    matchedIds.append(cid)
                }
            }
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "delete-conv dry-run 完成（未执行删除：可删 \(matchedIds.count) 条，忙碌跳过 \(skippedBusyIds.count) 条，未找到 \(missingIds.count) 条）",
                gemini_running: true,
                dry_run: true,
                matched: matchedIds,
                missing: missingIds,
                skipped_busy: skippedBusyIds
            ))
        }

        guard ensureSidebarVisible(axApp), let mwReady = getMainWindow(axApp) else {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口或侧边栏，无法删除会话", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                dry_run: false,
                failed: requestedIds
            ))
        }

        let origScrollPos = readSidebarScrollPos(mwReady)
        var didAnyScroll = false
        dismissStaleDialogs(axApp)

        func findDeleteDialog() -> AXUIElement? {
            if let mw = getMainWindow(axApp),
               let sheet = axFind(mw, maxDepth: 10, pred: {
                   let r = axString($0, kAXRoleAttribute)
                   return r == "AXSheet" || r == "AXDialog"
               }) {
                return sheet
            }
            for win in (axAttr(axApp, kAXWindowsAttribute) as? [AXUIElement] ?? []) {
                let sub = axString(win, kAXSubroleAttribute)
                let role = axString(win, kAXRoleAttribute)
                if sub == "AXDialog" || sub == "AXSystemDialog" || role == "AXSheet" || role == "AXDialog" {
                    return win
                }
            }
            return nil
        }

        func findDeleteItemInMenu(_ menu: AXUIElement) -> AXUIElement? {
            var mItems: [AXUIElement] = []
            axFindAll(menu, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &mItems)
            for it in mItems {
                if isDeleteMenuItem(title: axString(it, kAXTitleAttribute), desc: axString(it, kAXDescriptionAttribute)) {
                    return it
                }
            }
            return nil
        }

        func findDeleteMenuItemInOpenMenus(btnNow: AXUIElement, targetConvId: String) -> (menu: AXUIElement, item: AXUIElement)? {
            // 实测(v1.153+): 侧栏每个会话 AXCell 内自带隐藏的同级 AXMenu（id=sidebar.conversation.<cid>），
            // 必须按 targetConvId 与可见宽度精确匹配，避免误命中其他会话或未展开的 AXMenu。
            if let parent = axParent(btnNow) {
                for child in axChildren(parent) {
                    if axString(child, kAXRoleAttribute) == "AXMenu",
                       let delItem = findDeleteItemInMenu(child) {
                        let mid = axString(child, "AXIdentifier")
                        let fw = Double(axFrame(child)?.size.width ?? 0)
                        if isMatchingConversationContextMenu(
                            menuId: mid,
                            hasRenameItem: true,
                            frameWidth: fw,
                            targetConvId: targetConvId,
                            inTargetCell: true
                        ) {
                            return (child, delItem)
                        }
                    }
                }
            }
            for child in axChildren(axApp) {
                if axString(child, kAXRoleAttribute) == "AXMenu",
                   let delItem = findDeleteItemInMenu(child) {
                    let mid = axString(child, "AXIdentifier")
                    let fw = Double(axFrame(child)?.size.width ?? 0)
                    if isMatchingConversationContextMenu(
                        menuId: mid,
                        hasRenameItem: true,
                        frameWidth: fw,
                        targetConvId: targetConvId,
                        inTargetCell: false
                    ) {
                        return (child, delItem)
                    }
                }
                var subMenus: [AXUIElement] = []
                axFindAll(child, maxDepth: kRenameMenuItemDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &subMenus)
                for m in subMenus {
                    if let delItem = findDeleteItemInMenu(m) {
                        let mid = axString(m, "AXIdentifier")
                        let fw = Double(axFrame(m)?.size.width ?? 0)
                        if isMatchingConversationContextMenu(
                            menuId: mid,
                            hasRenameItem: true,
                            frameWidth: fw,
                            targetConvId: targetConvId,
                            inTargetCell: false
                        ) {
                            return (m, delItem)
                        }
                    }
                }
            }
            if let mw = getMainWindow(axApp) {
                var menus: [AXUIElement] = []
                axFindAll(mw, maxDepth: kRenameMenuScanDepth, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
                for m in menus {
                    if let delItem = findDeleteItemInMenu(m) {
                        let mid = axString(m, "AXIdentifier")
                        let fw = Double(axFrame(m)?.size.width ?? 0)
                        if isMatchingConversationContextMenu(
                            menuId: mid,
                            hasRenameItem: true,
                            frameWidth: fw,
                            targetConvId: targetConvId,
                            inTargetCell: false
                        ) {
                            return (m, delItem)
                        }
                    }
                }
            }
            return nil
        }

        var deletedIds: [String] = []
        var missingIds: [String] = []
        var skippedBusyIds: [String] = []
        var failedIds: [String] = []

        // 单次全量预扫：连续 2 步无新增 ID 即早停，避免 missing ID 触发 25 屏无意义滚动
        var presentSet: Set<String>? = nil
        if !requestedIds.isEmpty {
            var seenIds = Set(listSidebarConversations(mwReady).map { $0.id })
            var scanInterrupted = false
            if !requestedSet.isSubset(of: seenIds), let origPos = origScrollPos {
                var targets: [Double] = []
                var pos = origPos + kSidebarScrollStep
                while pos < 1.0 && targets.count < kSidebarMaxScrollSteps {
                    targets.append(pos)
                    pos += kSidebarScrollStep
                }
                if origPos < 1.0 && targets.count < kSidebarMaxScrollSteps {
                    targets.append(1.0)
                }
                if origPos > 0.0 && targets.count < kSidebarMaxScrollSteps {
                    var topPos = 0.0
                    while topPos < origPos && targets.count < kSidebarMaxScrollSteps {
                        targets.append(topPos)
                        topPos += kSidebarScrollStep
                    }
                }
                var noNewStreak = 0
                for target in targets {
                    guard let wNow = getMainWindow(axApp) else {
                        scanInterrupted = true
                        break
                    }
                    if !setSidebarScrollPos(wNow, value: target) { break }
                    didAnyScroll = true
                    usleep(kSidebarScrollSettleUs)
                    guard let wAfter = getMainWindow(axApp) else {
                        scanInterrupted = true
                        break
                    }
                    let beforeCount = seenIds.count
                    for item in listSidebarConversations(wAfter) {
                        seenIds.insert(item.id)
                    }
                    if requestedSet.isSubset(of: seenIds) {
                        break
                    }
                    if seenIds.count == beforeCount {
                        noNewStreak += 1
                        if noNewStreak >= 2 {
                            break
                        }
                    } else {
                        noNewStreak = 0
                    }
                }
            }
            if !scanInterrupted {
                presentSet = seenIds
            }
        }

        for cid in requestedIds {
            if let knownPresent = presentSet, !knownPresent.contains(cid) {
                missingIds.append(cid)
                continue
            }
            let search = findSidebarConversationWithScroll(axApp, convId: cid)
            if search.scrolled { didAnyScroll = true }
            guard let item = search.item, let mwCur = getMainWindow(axApp) else {
                missingIds.append(cid)
                continue
            }
            if isConversationBusyInSidebarOrWindow(item, window: mwCur) {
                skippedBusyIds.append(cid)
                continue
            }

            var btnNow = item.element
            // 实测(v1.159.5): 侧栏 AXOutline 会在树中暴露视口外行，直接对视口外行 AXShowMenu 不会弹菜单。
            // 先尝试 AXScrollToVisible；若首次 AXShowMenu 未弹菜单，再后台 AXPress 选中（会滚入视口）并重试 AXShowMenu 或工具栏 more_button。
            _ = AXUIElementPerformAction(btnNow, "AXScrollToVisible" as CFString)
            if let parentRow = axParent(btnNow) {
                _ = AXUIElementPerformAction(parentRow, "AXScrollToVisible" as CFString)
            }

            func triggerRowContextMenu(_ targetBtn: AXUIElement, waitSec: Double) -> (menu: AXUIElement, item: AXUIElement)? {
                let sem = DispatchSemaphore(value: 0)
                DispatchQueue.global(qos: .userInteractive).async {
                    AXUIElementSetMessagingTimeout(targetBtn, 2.5)
                    _ = AXUIElementPerformAction(targetBtn, kAXShowMenuAction as CFString)
                    sem.signal()
                }
                var found: (menu: AXUIElement, item: AXUIElement)? = nil
                _ = waitUntil(timeoutSec: waitSec, intervalMs: kRenamePollIntervalMs) {
                    found = findDeleteMenuItemInOpenMenus(btnNow: targetBtn, targetConvId: cid)
                    return found != nil
                }
                if found == nil {
                    _ = sem.wait(timeout: .now() + 1.5)
                }
                return found
            }

            func triggerToolbarMoreMenu() -> (menu: AXUIElement, item: AXUIElement)? {
                guard let mwNow = getMainWindow(axApp),
                      let moreBtn = axFind(mwNow, maxDepth: 8, pred: {
                          axString($0, kAXRoleAttribute) == "AXButton" && axString($0, "AXIdentifier") == "more_button"
                      }) else {
                    return nil
                }
                let sem = DispatchSemaphore(value: 0)
                DispatchQueue.global(qos: .userInteractive).async {
                    AXUIElementSetMessagingTimeout(moreBtn, 2.5)
                    let err = AXUIElementPerformAction(moreBtn, kAXPressAction as CFString)
                    if err != .success {
                        _ = AXUIElementPerformAction(moreBtn, kAXShowMenuAction as CFString)
                    }
                    sem.signal()
                }
                var found: (menu: AXUIElement, item: AXUIElement)? = nil
                _ = waitUntil(timeoutSec: kDeleteMenuAppearTimeoutSec, intervalMs: kRenamePollIntervalMs) {
                    for ch in axChildren(axApp) {
                        if axString(ch, kAXRoleAttribute) == "AXMenu", let delItem = findDeleteItemInMenu(ch) {
                            found = (ch, delItem)
                            return true
                        }
                    }
                    if let mwMenu = getMainWindow(axApp) {
                        var menus: [AXUIElement] = []
                        axFindAll(mwMenu, maxDepth: 10, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
                        for m in menus {
                            let mid = axString(m, "AXIdentifier")
                            if mid.hasPrefix("sidebar.conversation.") { continue }
                            if let delItem = findDeleteItemInMenu(m) {
                                found = (m, delItem)
                                return true
                            }
                        }
                    }
                    return false
                }
                if found == nil {
                    _ = sem.wait(timeout: .now() + 1.5)
                }
                return found
            }

            func isButtonInVisibleViewport(_ el: AXUIElement, window: AXUIElement) -> Bool {
                guard let ef = axFrame(el), let wf = axFrame(window), ef.size.height > 1 else { return false }
                return ef.origin.y >= wf.origin.y + 40 && (ef.origin.y + ef.size.height) <= (wf.origin.y + wf.size.height - 16)
            }

            var foundPair: (menu: AXUIElement, item: AXUIElement)? = nil
            if isButtonInVisibleViewport(btnNow, window: mwCur) {
                foundPair = triggerRowContextMenu(btnNow, waitSec: 0.9)
            }
            if foundPair == nil {
                // 回退路径：后台 AXPress 选中该会话，等待 SwiftUI 平滑滚动动画落定后再弹菜单
                let scrollBeforeSelect = readSidebarScrollPos(mwCur) ?? -1
                _ = axPress(btnNow)
                var lastScroll = scrollBeforeSelect
                var stableTicks = 0
                _ = waitUntil(timeoutSec: 1.4, intervalMs: 90) {
                    guard let w = getMainWindow(axApp) else { return false }
                    let curScroll = readSidebarScrollPos(w) ?? lastScroll
                    if abs(curScroll - lastScroll) < 0.001 {
                        stableTicks += 1
                    } else {
                        stableTicks = 0
                        lastScroll = curScroll
                    }
                    if let ref = findSidebarConversationById(w, convId: cid),
                       isButtonInVisibleViewport(ref.element, window: w),
                       stableTicks >= 2 {
                        return true
                    }
                    return stableTicks >= 4
                }
                usleep(180_000)
                if let mwRef = getMainWindow(axApp), let refreshed = findSidebarConversationById(mwRef, convId: cid) {
                    btnNow = refreshed.element
                    if isConversationBusyInSidebarOrWindow(refreshed, window: mwRef) {
                        skippedBusyIds.append(cid)
                        continue
                    }
                }
                foundPair = triggerRowContextMenu(btnNow, waitSec: 1.4) ?? triggerToolbarMoreMenu()
            }

            guard let pair = foundPair else {
                failedIds.append(cid)
                continue
            }

            let pressErr = axPress(pair.item)
            if pressErr != .success {
                _ = axCancel(pair.menu)
                failedIds.append(cid)
                continue
            }

            // 若弹出二次确认弹窗（AXSheet/AXDialog），自动点击确认删除；若无需确认则直接验证侧边栏已消失
            var dialogEl: AXUIElement? = nil
            var goneEarly = false
            _ = waitUntil(timeoutSec: kDeleteConfirmTimeoutSec, intervalMs: 50) {
                if let d = findDeleteDialog() {
                    dialogEl = d
                    return true
                }
                if let w = getMainWindow(axApp), findSidebarConversationById(w, convId: cid) == nil {
                    goneEarly = true
                    return true
                }
                return false
            }

            if !goneEarly, let dlg = dialogEl {
                if let confirmBtn = axFind(dlg, maxDepth: 10, pred: { el in
                    guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
                    return isDeleteConfirmButton(
                        id: axString(el, "AXIdentifier"),
                        title: axString(el, kAXTitleAttribute),
                        desc: axString(el, kAXDescriptionAttribute),
                        enabled: axBool(el, kAXEnabledAttribute)
                    )
                }) {
                    _ = axPress(confirmBtn)
                } else {
                    _ = axCancel(dlg)
                    failedIds.append(cid)
                    continue
                }
            }

            let disappeared = goneEarly || waitUntil(timeoutSec: kDeleteDisappearTimeoutSec, intervalMs: 60) {
                guard let w = getMainWindow(axApp) else { return false }
                return findSidebarConversationById(w, convId: cid) == nil
            }
            if disappeared {
                deletedIds.append(cid)
            } else {
                dismissStaleDialogs(axApp)
                failedIds.append(cid)
            }
        }

        let scrollAfter = restoreSidebarScrollPosition(axApp, scrollBefore: origScrollPos, didScroll: didAnyScroll)
        let r = runPendingDesktopRestoreIfNeeded() ?? restoreDesktopAfterFolderMenu(snapshot: snapshot, app: app, axApp: axApp)
        let desktopRestored = r.restored
        let restoreSteps = r.steps

        let allOk = failedIds.isEmpty
        emitAndExit(JSONResult(
            ok: allOk,
            code: allOk ? 0 : 14,
            message: "delete-conv 完成（已删 \(deletedIds.count) 条，忙碌跳过 \(skippedBusyIds.count) 条，未找到 \(missingIds.count) 条，失败 \(failedIds.count) 条）",
            error: allOk ? nil : "部分会话删除失败：\(failedIds.joined(separator: ", "))",
            gemini_running: true,
            desktop_restored: desktopRestored,
            gemini_prev_state: snapshot.geminiPrevState,
            restore_steps: restoreSteps.isEmpty ? nil : restoreSteps,
            sidebar_scrolled: didAnyScroll,
            sidebar_scroll_before: origScrollPos,
            sidebar_scroll_after: scrollAfter,
            dry_run: false,
            missing: missingIds,
            deleted: deletedIds,
            skipped_busy: skippedBusyIds,
            failed: failedIds
        ))
    }

}
