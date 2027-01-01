import Cocoa
import ApplicationServices
import Darwin
import Foundation
import IOKit.pwr_mgt

// MARK: - Explicit Setup-Only New Task & Folder Menu (Never Called in Default Dispatch!)

func startNewTask(_ axApp: AXUIElement, _ mw: AXUIElement) -> Bool {
    var triggered = false
    if let mb = axAttr(axApp, kAXMenuBarAttribute) {
        let titles = Set(["发起新对话", "New Chat", "New chat"])
        if let item = axFind(mb as! AXUIElement, maxDepth: 4, pred: { titles.contains(axString($0, kAXTitleAttribute)) }) {
            if axPress(item) == .success { triggered = true }
        }
    }
    if !triggered {
        if let btn = axFind(mw, maxDepth: 12, pred: { el in
            guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
            let d = axString(el, kAXDescriptionAttribute)
            return d == "发起新对话" || d == "New chat" || d == "New Chat"
        }) {
            if axPress(btn) == .success { triggered = true }
        }
    }
    if !triggered { return false }

    let ready = waitUntil(timeoutSec: kWindowAppearTimeoutSec, intervalMs: 80) {
        guard let curWin = getMainWindow(axApp) else { return false }
        return isInTaskMode(curWin) ||
               axFind(curWin, maxDepth: 15, pred: { axString($0, "AXIdentifier") == "chat-input-mode-assign" }) != nil
    }
    if !ready { return false }

    guard let curWin = getMainWindow(axApp) else { return false }
    if !isInTaskMode(curWin) {
        if let taskBtn = axFind(curWin, maxDepth: 15, pred: { axString($0, "AXIdentifier") == "chat-input-mode-assign" }) {
            axPress(taskBtn)
        } else if let mb = axAttr(axApp, kAXMenuBarAttribute),
                  let swItem = axFind(mb as! AXUIElement, maxDepth: 4, pred: {
                      let t = axString($0, kAXTitleAttribute)
                      return t == "切换到任务" || t.lowercased().contains("switch to task")
                  }) {
            axPress(swItem)
        }
        let switched = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
            guard let w = getMainWindow(axApp) else { return false }
            return isInTaskMode(w)
        }
        if !switched { return false }
    }

    if let w = getMainWindow(axApp),
       let rmBtn = axFind(w, maxDepth: 15, pred: { el in
           guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
           let h = axString(el, kAXHelpAttribute)
           let d = axString(el, kAXDescriptionAttribute)
           return h == "移除此选择" || h == "Remove this selection" || (d == "移除" && h.contains("选择"))
       }) {
        axPress(rmBtn)
        _ = waitUntil(timeoutSec: 2.0, intervalMs: 60) {
            guard let w2 = getMainWindow(axApp) else { return false }
            return findFolderButton(w2) != nil
        }
    }

    return true
}

// MARK: - Model Selector Helpers (Zero-Popup via AXMenuBar Next Model)

func findModelSelectorButton(_ window: AXUIElement) -> AXUIElement? {
    let root = findContentContainer(window) ?? window
    let depthLimit = (root === window) ? 18 : 14
    let matchById: (AXUIElement) -> Bool = { el in
        axString(el, "AXIdentifier") == "tab_stop_model_selector"
    }
    let matchByLabel: (AXUIElement) -> Bool = { el in
        let role = axString(el, kAXRoleAttribute)
        guard role == "AXButton" || role == "AXPopUpButton" || role == "AXMenuButton" else { return false }
        let desc = axString(el, kAXDescriptionAttribute).lowercased()
        let help = axString(el, kAXHelpAttribute).lowercased()
        return desc.contains("选择模型") || desc.contains("select model") ||
            help.contains("下一个模型") || help.contains("next model")
    }
    if let hit = axFind(root, maxDepth: depthLimit, pred: matchById)
        ?? axFind(root, maxDepth: depthLimit, pred: matchByLabel) {
        return hit
    }
    if root !== window {
        return axFind(window, maxDepth: 18, pred: matchById)
            ?? axFind(window, maxDepth: 18, pred: matchByLabel)
    }
    return nil
}

func parseModelNameFromSelector(_ btn: AXUIElement) -> String {
    let raw = [
        axString(btn, kAXDescriptionAttribute),
        axString(btn, kAXTitleAttribute),
        axString(btn, kAXValueAttribute),
    ].first { !$0.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty } ?? ""
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty { return "" }
    let suffixes = ["，选择模型", ", 选择模型", "，Select model", ", Select model", "选择模型", "Select model"]
    for s in suffixes {
        if let r = trimmed.range(of: s, options: [.caseInsensitive]) {
            let head = String(trimmed[..<r.lowerBound]).trimmingCharacters(in: CharacterSet(charactersIn: " ,，\t\n"))
            if !head.isEmpty { return head }
        }
    }
    return trimmed
}

func readCurrentModelName(_ axApp: AXUIElement) -> String? {
    guard let mw = getMainWindow(axApp), let btn = findModelSelectorButton(mw) else { return nil }
    let name = parseModelNameFromSelector(btn)
    return name.isEmpty ? nil : name
}

func modelMatches(_ actual: String, target: String) -> Bool {
    let a = actual.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let t = target.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if a.isEmpty || t.isEmpty { return false }
    return a == t || a.contains(t)
}

func findNextModelMenuItem(_ axApp: AXUIElement) -> AXUIElement? {
    guard let mbObj = axAttr(axApp, kAXMenuBarAttribute),
          CFGetTypeID(mbObj) == AXUIElementGetTypeID() else {
        return nil
    }
    let menuBar = mbObj as! AXUIElement
    return axFind(menuBar, maxDepth: 6, pred: { el in
        let t = axString(el, kAXTitleAttribute)
        return t == "下一个模型" || t == "Next Model"
    })
}

func pressNextModelAndWait(_ axApp: AXUIElement, nextItem: AXUIElement, prevModel: String) -> String {
    _ = axPress(nextItem)
    let deadline = CFAbsoluteTimeGetCurrent() + 1.5
    var cur = prevModel
    while CFAbsoluteTimeGetCurrent() < deadline {
        usleep(40_000)
        if let now = readCurrentModelName(axApp), !now.isEmpty {
            cur = now
            if now != prevModel {
                return now
            }
        }
    }
    return cur
}

func selectModelIfNeeded(
    _ axApp: AXUIElement,
    targetModel: String
) -> (ok: Bool, currentModel: String, changed: Bool, availableModels: [String], error: String?) {
    let candidates = targetModel
        .split(separator: ",")
        .map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
        .filter { !$0.isEmpty }
    let startModel = readCurrentModelName(axApp) ?? ""
    if candidates.isEmpty {
        return (true, startModel, false, [], nil)
    }
    if !startModel.isEmpty && modelMatches(startModel, target: candidates[0]) {
        return (true, startModel, false, [startModel], nil)
    }
    guard let nextItem = findNextModelMenuItem(axApp) else {
        return (false, startModel, false, [], "未在 Gemini 菜单栏找到「下一个模型 / Next Model」菜单项")
    }
    var seen: [String] = []
    if !startModel.isEmpty { seen.append(startModel) }
    var cur = startModel
    // 单候选时边切边命中即停；多候选时先优先匹配首个候选，若未命中则在已见列表里按优先级回落匹配
    let singleTarget = candidates.count == 1 ? candidates[0] : nil
    var matched = false
    for _ in 0..<10 {
        let nxt = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
        cur = nxt
        if !nxt.isEmpty && !seen.contains(nxt) {
            seen.append(nxt)
        }
        if let st = singleTarget, !nxt.isEmpty && modelMatches(nxt, target: st) {
            matched = true
            break
        }
        if singleTarget == nil, !nxt.isEmpty && modelMatches(nxt, target: candidates[0]) {
            matched = true
            break
        }
        if nxt.isEmpty || nxt == startModel {
            break
        }
    }
    if !matched && candidates.count > 1 {
        // 按候选优先级挑选第一个真实存在的模型，再切过去
        if let chosen = candidates.first(where: { cand in seen.contains(where: { modelMatches($0, target: cand) }) }) {
            if !cur.isEmpty && modelMatches(cur, target: chosen) {
                matched = true
            } else {
                for _ in 0..<10 {
                    let nxt = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
                    cur = nxt
                    if !nxt.isEmpty && modelMatches(nxt, target: chosen) {
                        matched = true
                        break
                    }
                    if nxt.isEmpty || nxt == startModel {
                        break
                    }
                }
            }
        }
    }
    if !matched {
        // 恢复原模型，避免残留状态变更
        for _ in 0..<10 where !startModel.isEmpty && cur != startModel {
            cur = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
        }
        let avail = seen.joined(separator: ", ")
        let wanted = candidates.joined(separator: " / ")
        return (false, cur, false, seen, "当前模式/账号无法切换到模型「\(wanted)」，当前可切换模型：\(avail)")
    }
    return (true, cur, cur != startModel, seen, nil)
}

func withBackgroundFolderMenu<T>(
    _ axApp: AXUIElement,
    _ handler: (AXUIElement, [AXUIElement]) -> (result: T, keepOpenForOpenPanel: Bool)
) -> (ok: Bool, value: T?, error: String?) {
    guard let mw = getMainWindow(axApp) else {
        return (false, nil, "未找到 Gemini 主窗口")
    }
    guard let folderBtn = findFolderButton(mw) else {
        return (false, nil, "未在任务模式界面找到「文件夹」按钮")
    }

    let sem = DispatchSemaphore(value: 0)
    DispatchQueue.global(qos: .userInteractive).async {
        AXUIElementSetMessagingTimeout(folderBtn, kFolderMenuPressTimeoutSec)
        _ = AXUIElementPerformAction(folderBtn, kAXPressAction as CFString)
        sem.signal()
    }

    var foundMenu: AXUIElement? = nil
    var items: [AXUIElement] = []
    let appeared = waitUntil(timeoutSec: kFolderMenuAppearTimeoutSec, intervalMs: kMenuPollIntervalMs) {
        guard let w = getMainWindow(axApp) else { return false }
        var menus: [AXUIElement] = []
        axFindAll(w, maxDepth: 15, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
        for m in menus {
            var curItems: [AXUIElement] = []
            axFindAll(m, maxDepth: 8, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &curItems)
            let hasFolderContent = curItems.contains { it in
                !axString(it, kAXValueAttribute).isEmpty || axString(it, "AXIdentifier") == "performAction"
            }
            if hasFolderContent {
                foundMenu = m
                items = curItems
                return true
            }
        }
        return false
    }

    guard appeared, let menu = foundMenu else {
        if let w = getMainWindow(axApp),
           let staleMenu = axFind(w, maxDepth: 15, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }) {
            axCancel(staleMenu)
        }
        _ = sem.wait(timeout: .now() + kMenuCloseWaitSec)
        return (false, nil, "点击「文件夹」按钮后未出现已填充的文件夹菜单(AXMenu)")
    }

    let (val, keepOpen) = handler(menu, items)
    if !keepOpen {
        if let w = getMainWindow(axApp),
           let stillMenu = axFind(w, maxDepth: 15, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }) {
            axCancel(stillMenu)
        }
    }
    _ = sem.wait(timeout: .now() + kMenuCloseWaitSec)
    return (true, val, nil)
}

func handleAllowSheetIfPresent(_ axApp: AXUIElement, expectedBase: String) -> (ok: Bool, error: String?) {
    var sheetEl: AXUIElement? = nil
    _ = waitUntil(timeoutSec: 3.0, intervalMs: 60) {
        guard let w = getMainWindow(axApp) else { return false }
        if hasSelectedFolderChip(w, expectedName: expectedBase) { return true }
        if let sh = axFind(w, maxDepth: 4, pred: { axString($0, kAXRoleAttribute) == "AXSheet" }) {
            sheetEl = sh
            return true
        }
        return false
    }

    if let sheet = sheetEl {
        var texts: [AXUIElement] = []
        axFindAll(sheet, maxDepth: 5, pred: { axString($0, kAXRoleAttribute) == "AXStaticText" }, out: &texts)
        let msg = texts.map { axString($0, kAXValueAttribute) }.filter { !$0.isEmpty }.joined(separator: " ")

        if let allowBtn = axFind(sheet, maxDepth: 6, pred: { el in
            let id = axString(el, "AXIdentifier")
            let d = axString(el, kAXDescriptionAttribute)
            return (id == "action-button-1" && (d == "允许" || d == "Allow")) || d == "允许" || d == "Allow"
        }) {
            axPress(allowBtn)
            _ = waitUntil(timeoutSec: 3.0, intervalMs: 60) {
                guard let w = getMainWindow(axApp) else { return false }
                return hasSelectedFolderChip(w, expectedName: expectedBase)
            }
        } else {
            if let okAlertBtn = axFind(sheet, maxDepth: 6, pred: { axString($0, kAXRoleAttribute) == "AXButton" }) {
                axPress(okAlertBtn)
            }
            return (false, "Gemini 拒绝挂载该文件夹：\(msg.isEmpty ? "未知弹窗提示" : msg)")
        }
    }

    guard let finalW = getMainWindow(axApp), hasSelectedFolderChip(finalW, expectedName: expectedBase) else {
        return (false, "选择文件夹「\(expectedBase)」后界面未确认挂载")
    }
    return (true, nil)
}

struct FolderConnectOutcome {
    var ok: Bool
    var mode: String
    var mountDir: String
    var foregroundSec: Double
    var prevAppName: String
    var error: String?
}

struct DesktopSnapshot {
    var geminiPrevState: String // minimized | hidden | behind | front
    var prevNonGeminiApp: NSRunningApplication?
    var prevFocusedElement: AXUIElement?
    var prevAppName: String
}

/// 捕获文件夹菜单建槽前的桌面状态：原前台非 Gemini 应用、其键盘焦点元素、Gemini 主窗口原态。
func captureDesktopSnapshot(app: NSRunningApplication, axApp: AXUIElement, mw: AXUIElement) -> DesktopSnapshot {
    let frontmost = NSWorkspace.shared.frontmostApplication
    let geminiState: String
    if axBool(mw, kAXMinimizedAttribute) == true {
        geminiState = "minimized"
    } else if app.isHidden {
        geminiState = "hidden"
    } else if frontmost?.bundleIdentifier == kGeminiBundleID || frontmost?.processIdentifier == app.processIdentifier {
        geminiState = "front"
    } else {
        geminiState = "behind"
    }

    var prevApp: NSRunningApplication? = nil
    var prevFocused: AXUIElement? = nil
    let prevName = frontmost?.localizedName ?? ""
    if let fm = frontmost,
       fm.bundleIdentifier != kGeminiBundleID,
       fm.processIdentifier != app.processIdentifier,
       !fm.isTerminated {
        prevApp = fm
        let prevAXApp = AXUIElementCreateApplication(fm.processIdentifier)
        if let focusedObj = axAttr(prevAXApp, kAXFocusedUIElementAttribute) {
            prevFocused = (focusedObj as! AXUIElement)
        }
    }
    return DesktopSnapshot(
        geminiPrevState: geminiState,
        prevNonGeminiApp: prevApp,
        prevFocusedElement: prevFocused,
        prevAppName: prevName
    )
}

func shouldAlwaysBackgroundGemini() -> Bool {
    return ProcessInfo.processInfo.environment["GEMINI_APP_KEEP_FOREGROUND"] != "1"
}

/// 纯函数：根据原桌面快照计算需要执行的恢复步骤（便于单元测试覆盖全部窗口状态与 alwaysBackground 策略）。
func computeDesktopRestoreSteps(
    geminiPrevState: String,
    hasPrevNonGeminiApp: Bool,
    hasPrevFocus: Bool,
    alwaysBackground: Bool = true
) -> [String] {
    var steps: [String] = []
    if alwaysBackground && hasPrevNonGeminiApp {
        steps.append("hide_gemini")
    } else if geminiPrevState == "minimized" {
        steps.append("minimize_gemini")
    } else if geminiPrevState == "hidden" {
        steps.append("hide_gemini")
    }
    if hasPrevNonGeminiApp {
        steps.append("reactivate_prev_app")
        if hasPrevFocus {
            steps.append("restore_prev_focus")
        }
    }
    return steps
}

/// 唯一允许调用 activate 的隔离函数：严格校验目标绝非 Gemini.app 后，才把焦点还给原先的前台非 Gemini 应用。
func restorePreviousNonGeminiApp(_ prevApp: NSRunningApplication, geminiPID: pid_t) -> Bool {
    guard prevApp.bundleIdentifier != kGeminiBundleID,
          prevApp.processIdentifier != geminiPID,
          !prevApp.isTerminated else {
        return false
    }
    if #available(macOS 14.0, *) {
        return prevApp.activate()
    }
    // macOS 13 fallback (NSApplication.ActivationOptions.activateIgnoringOtherApps.rawValue == 2), avoids deprecation warning on macOS 14+
    return prevApp.activate(options: NSApplication.ActivationOptions(rawValue: 2))
}

/// 操作结束后立刻退居后台并恢复桌面原状（目标打断 < 1s）：退后/恢复 Gemini + 切回原非 Gemini 应用并恢复键盘焦点。
func restoreDesktopAfterFolderMenu(
    snapshot: DesktopSnapshot,
    app: NSRunningApplication,
    axApp: AXUIElement,
    alwaysBackground: Bool = shouldAlwaysBackgroundGemini()
) -> (restored: Bool, steps: [String], elapsedSec: Double) {
    let t0 = Date()
    let planned = computeDesktopRestoreSteps(
        geminiPrevState: snapshot.geminiPrevState,
        hasPrevNonGeminiApp: snapshot.prevNonGeminiApp != nil,
        hasPrevFocus: snapshot.prevFocusedElement != nil,
        alwaysBackground: alwaysBackground
    )
    var executed: [String] = []
    for step in planned {
        switch step {
        case "minimize_gemini":
            if let mw = getMainWindow(axApp) {
                if AXUIElementSetAttributeValue(mw, kAXMinimizedAttribute as CFString, kCFBooleanTrue) == .success {
                    executed.append(step)
                }
            }
        case "hide_gemini":
            let axHidden = AXUIElementSetAttributeValue(axApp, kAXHiddenAttribute as CFString, kCFBooleanTrue) == .success
            let appHidden = app.hide()
            if axHidden || appHidden {
                executed.append(step)
            }
        case "reactivate_prev_app":
            if let prevApp = snapshot.prevNonGeminiApp,
               restorePreviousNonGeminiApp(prevApp, geminiPID: app.processIdentifier) {
                executed.append(step)
            }
        case "restore_prev_focus":
            if let focusedEl = snapshot.prevFocusedElement {
                if AXUIElementSetAttributeValue(focusedEl, kAXFocusedAttribute as CFString, kCFBooleanTrue) == .success {
                    executed.append(step)
                }
            }
        default:
            break
        }
    }
    let elapsed = (Date().timeIntervalSince(t0) * 1000.0).rounded() / 1000.0
    return (!executed.isEmpty || planned.isEmpty, executed, elapsed)
}

/// 仅用于显式一次性 prepare-pool 建槽或显式传 --allow-folder-menu。
func formatFolderMenuMissingOutcome(
    targetCanonical: String,
    authorizedFolders: [String],
    menuPaths: [String],
    prevAppName: String
) -> FolderConnectOutcome {
    let authList = authorizedFolders.sorted().joined(separator: ", ")
    let menuList = menuPaths.joined(separator: ", ")
    let targetAuthorized = findBestConnectedRoot(targetCanonical: targetCanonical, roots: authorizedFolders) != nil
    if targetAuthorized && menuPaths.isEmpty {
        return FolderConnectOutcome(
            ok: false,
            mode: "menu_empty",
            mountDir: "",
            foregroundSec: 0,
            prevAppName: prevAppName,
            error: "目标目录 \(targetCanonical) 已在 Gemini 授权列表中（已授权：\(authList)），但文件夹菜单为空（菜单未就绪，常见于 Gemini.app 冷启动或主窗口尚未唤醒）。请切到 Gemini.app 主窗口激活一次界面（或手动点一次输入框/文件夹按钮）后重试。"
        )
    }
    if targetAuthorized {
        return FolderConnectOutcome(
            ok: false,
            mode: "menu_mismatch",
            mountDir: "",
            foregroundSec: 0,
            prevAppName: prevAppName,
            error: "目标目录 \(targetCanonical) 已在 Gemini 授权列表中（已授权：\(authList)），但当前文件夹菜单未出现匹配项（菜单项：\(menuList)）。请切到 Gemini.app 确认当前登录账号及「设置 -> 任务 -> 关联的文件夹」状态，必要时重启 Gemini.app 后重试。"
        )
    }
    return FolderConnectOutcome(
        ok: false,
        mode: "unconnected",
        mountDir: "",
        foregroundSec: 0,
        prevAppName: prevAppName,
        error: "目标目录 \(targetCanonical) 不在任何已连接父目录内（当前已授权：\(authList.isEmpty ? "无" : authList)；菜单项：\(menuList.isEmpty ? "空" : menuList)）。请先在 Gemini「设置 -> 任务 -> 关联的文件夹」添加父目录后重试。"
    )
}

func connectFolderViaMenu(_ axApp: AXUIElement, targetDir: String, preferredMountDir: String?) -> FolderConnectOutcome {
    let targetCanonical = canonicalPath(targetDir)
    let prevName = NSWorkspace.shared.frontmostApplication?.localizedName ?? ""
    let authorizedSet = Set(readAuthorizedConnectedFolders())

    struct MenuPick {
        var matchedPath: String?
        var pressErr: AXError = .failure
        var availablePaths: [String] = []
    }

    let menuRes = withBackgroundFolderMenu(axApp) { menu, items -> (MenuPick, Bool) in
        var pathToItem: [(path: String, item: AXUIElement)] = []
        for it in items {
            let val = axString(it, kAXValueAttribute)
            if val.isEmpty { continue }
            let canon = canonicalPath(val)
            pathToItem.append((canon, it))
        }

        var chosen: (path: String, item: AXUIElement)? = nil
        if let pref = preferredMountDir, !pref.isEmpty {
            let prefCanon = canonicalPath(pref)
            chosen = pathToItem.first(where: { $0.path == prefCanon })
        }
        if chosen == nil {
            let candidates: [(path: String, item: AXUIElement)] = pathToItem.filter { pair in
                guard isPath(targetCanonical, under: pair.path) else { return false }
                if !authorizedSet.isEmpty {
                    return authorizedSet.contains(pair.path)
                }
                return pair.path == targetCanonical
            }
            chosen = candidates.max(by: { $0.path.count < $1.path.count })
        }

        if let pick = chosen {
            let err = axPress(pick.item)
            return (MenuPick(matchedPath: pick.path, pressErr: err, availablePaths: pathToItem.map { $0.path }), true)
        } else {
            axCancel(menu)
            return (MenuPick(matchedPath: nil, pressErr: .failure, availablePaths: pathToItem.map { $0.path }), false)
        }
    }

    guard menuRes.ok, let pick = menuRes.value else {
        return FolderConnectOutcome(ok: false, mode: "", mountDir: "", foregroundSec: 0, prevAppName: prevName, error: menuRes.error)
    }

    guard let matchedPath = pick.matchedPath else {
        return formatFolderMenuMissingOutcome(
            targetCanonical: targetCanonical,
            authorizedFolders: Array(authorizedSet),
            menuPaths: pick.availablePaths,
            prevAppName: prevName
        )
    }

    if pick.pressErr != .success {
        return FolderConnectOutcome(ok: false, mode: "", mountDir: matchedPath, foregroundSec: 0, prevAppName: prevName, error: "点选文件夹菜单项失败（AXError \(pick.pressErr.rawValue)）")
    }

    let mountBase = URL(fileURLWithPath: matchedPath).lastPathComponent
    let confirm = handleAllowSheetIfPresent(axApp, expectedBase: mountBase)
    if !confirm.ok {
        return FolderConnectOutcome(ok: false, mode: "", mountDir: matchedPath, foregroundSec: 0, prevAppName: prevName, error: confirm.error)
    }

    let mode = (matchedPath == targetCanonical) ? "exact" : "parent"
    return FolderConnectOutcome(ok: true, mode: mode, mountDir: matchedPath, foregroundSec: 0.0, prevAppName: prevName, error: nil)
}

// MARK: - Background Backup Limit Prompt Dismissal

func isContinueActionButtonAttrs(id: String, title: String, desc: String) -> Bool {
    return id == "tab_stop_继续" || id == "tab_stop_Continue" ||
           desc == "继续" || desc == "Continue" ||
           desc.hasPrefix("继续，") || desc.hasPrefix("继续,") ||
           desc.hasPrefix("Continue,") || desc.hasPrefix("Continue，") ||
           title == "继续" || title == "Continue"
}

func isContinueActionButton(_ el: AXUIElement) -> Bool {
    guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
    return isContinueActionButtonAttrs(
        id: axString(el, "AXIdentifier"),
        title: axString(el, kAXTitleAttribute),
        desc: axString(el, kAXDescriptionAttribute)
    )
}

func textIndicatesBackupLimit(_ text: String) -> Bool {
    if text.isEmpty { return false }
    let lower = text.lowercased()
    if lower.contains("backup can’t be completed") ||
       lower.contains("backup can't be completed") ||
       lower.contains("backup limit") ||
       lower.contains("failed backups") ||
       lower.contains("continue without a backup") {
        return true
    }
    if text.contains("无法完成备份") ||
       text.contains("备份上限") ||
       text.contains("备份失败") ||
       text.contains("不备份继续") {
        return true
    }
    return false
}

func isBackupLimitCardGroup(_ el: AXUIElement) -> Bool {
    guard axString(el, kAXRoleAttribute) == "AXGroup" else { return false }
    if textIndicatesBackupLimit(axString(el, kAXDescriptionAttribute)) {
        return true
    }
    let hasSettingsLink = axFind(el, maxDepth: 3, pred: { child in
        axString(child, kAXRoleAttribute) == "AXLink" &&
        axString(child, "AXIdentifier") == "gemini://settings/tasks"
    }) != nil
    if hasSettingsLink { return true }
    let hasBackupHeading = axFind(el, maxDepth: 2, pred: { child in
        let role = axString(child, kAXRoleAttribute)
        guard role == "AXHeading" || role == "AXStaticText" else { return false }
        return textIndicatesBackupLimit(axString(child, kAXDescriptionAttribute)) ||
               textIndicatesBackupLimit(axString(child, kAXValueAttribute))
    }) != nil
    return hasBackupHeading
}

func findBackupLimitContinueButton(_ mw: AXUIElement) -> AXUIElement? {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? kDefaultMaxAXDepth : 18
    var cards: [AXUIElement] = []
    func collectCards(_ el: AXUIElement, depth: Int) {
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" { return }
        if role == "AXGroup" && isBackupLimitCardGroup(el) {
            cards.append(el)
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            collectCards(c, depth: depth + 1)
        }
    }
    collectCards(root, depth: 0)
    for card in cards {
        if let btn = axFind(card, maxDepth: 3, pred: { isContinueActionButton($0) }) {
            return btn
        }
    }
    return nil
}

func dismissBackupLimitCardIfPresent(_ axApp: AXUIElement, waitTimeoutSec: Double = 0.0) -> Bool {
    var targetBtn: AXUIElement? = nil
    if waitTimeoutSec > 0 {
        _ = waitUntil(timeoutSec: waitTimeoutSec, intervalMs: kDefaultPollIntervalMs) {
            guard let w = getMainWindow(axApp) else { return false }
            if let btn = findBackupLimitContinueButton(w) {
                targetBtn = btn
                return true
            }
            return false
        }
    } else if let w = getMainWindow(axApp) {
        targetBtn = findBackupLimitContinueButton(w)
    }

    guard let btn = targetBtn else { return false }
    let err = axPress(btn)
    guard err == .success else { return false }

    _ = waitUntil(timeoutSec: kBackupPromptDismissWaitSec, intervalMs: kDefaultPollIntervalMs) {
        guard let w = getMainWindow(axApp) else { return true }
        return findBackupLimitContinueButton(w) == nil
    }
    return true
}

// MARK: - Background Prompt Input & Send

func inputAndSendPromptBackground(_ axApp: AXUIElement, prompt: String, skipPostWait: Bool = false) -> (ok: Bool, backupSkipped: Bool, error: String?, taskLimitReached: Bool, limitHint: String?) {
    guard let mw = getMainWindow(axApp), let ta = findComposerTextArea(mw) else {
        return (false, false, "未找到任务输入框(AXTextArea)", false, nil)
    }

    var writeOk = false
    for _ in 0..<2 {
        let err = AXUIElementSetAttributeValue(ta, kAXValueAttribute as CFString, prompt as CFTypeRef)
        usleep(180_000) // 依据: 等待 SwiftUI 绑定同步到输入框; 实测: 150-200ms 同步完成
        let readback = axString(ta, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
        if err == .success && !readback.isEmpty {
            writeOk = true
            break
        }
        usleep(150_000)
    }
    if !writeOk {
        return (false, false, "后台通过 AXValue 向 Gemini 任务输入框写入提示词失败", false, nil)
    }

    let hasSend = waitUntil(timeoutSec: kSendEnableTimeoutSec, intervalMs: 60) {
        guard let w = getMainWindow(axApp),
              let sb = findSendButton(w) else {
            return false
        }
        return axBool(sb, kAXEnabledAttribute) ?? false
    }

    guard hasSend,
          let w = getMainWindow(axApp),
          let sendBtn = findSendButton(w) else {
        if let wCheck = getMainWindow(axApp), let limitHint = detectTaskLimitInContent(wCheck) {
            return (false, false, "Gemini.app 当前正在运行的任务过多（上限：15 个）：\(limitHint)", true, limitHint)
        }
        return (false, false, "未找到可用的发送按钮(send_button)", false, nil)
    }

    func verifySubmitted(timeout: Double) -> Bool {
        return waitUntil(timeoutSec: timeout, intervalMs: 100) {
            guard let w2 = getMainWindow(axApp) else { return false }
            if findStopButton(w2) != nil {
                return true
            }
            if let ta2 = findComposerTextArea(w2) {
                let v = axString(ta2, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
                if v.isEmpty { return true }
            } else {
                return true
            }
            return false
        }
    }

    axPress(sendBtn)

    var backupSkipped = false
    if skipPostWait {
        usleep(kSkipPostWaitSettleUs)
        if dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: 0.0) {
            backupSkipped = true
        }
        let submittedQuick = verifySubmitted(timeout: kSkipPostWaitQuickVerifySec)
        if let wCheck = getMainWindow(axApp), let limitHint = detectTaskLimitInContent(wCheck) {
            return (false, backupSkipped, "Gemini.app 当前正在运行的任务过多（上限：15 个）：\(limitHint)", true, limitHint)
        }
        _ = submittedQuick
        return (true, backupSkipped, nil, false, nil)
    }

    usleep(400_000) // 依据: 等待可能出现的备份提示卡片或一次性引导页渲染; 实测: 无弹窗时直接跳过
    if let wCheck = getMainWindow(axApp), let limitHint = detectTaskLimitInContent(wCheck) {
        return (false, backupSkipped, "Gemini.app 当前正在运行的任务过多（上限：15 个）：\(limitHint)", true, limitHint)
    }
    if dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: 0.0) {
        backupSkipped = true
    } else if let wOnb = getMainWindow(axApp),
              let contBtn = axFind(wOnb, maxDepth: 15, pred: { el in
                  guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
                  let id = axString(el, "AXIdentifier")
                  let d = axString(el, kAXDescriptionAttribute)
                  return id == "tab_stop_继续" || id == "tab_stop_Continue" || d == "继续" || d == "Continue"
              }) {
        axPress(contBtn)
        usleep(450_000)
    }

    // 不再二次点击发送：首次点击可能已经发出、只是输入框还没刷新，
    // 再点一次会把同一任务发两遍（实测出现过同一任务进两个对话、输入框残留任务文字）。
    // 这里只把确认等待延长到原来两次的总和；仍未确认时带 MAYBE_SENT 标记报失败，交给上层决定。
    let submitted = verifySubmitted(timeout: kSubmitVerifyHalfTimeoutSec * 2)

    if let wCheck = getMainWindow(axApp), let limitHint = detectTaskLimitInContent(wCheck) {
        return (false, backupSkipped, "Gemini.app 当前正在运行的任务过多（上限：15 个）：\(limitHint)", true, limitHint)
    }
    if !submitted {
        return (false, backupSkipped, "后台点击发送按钮后输入框未清空，任务可能已发出（MAYBE_SENT），为避免重复发送不再重试", false, nil)
    }

    if !backupSkipped && dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: kBackupPromptPostDispatchWaitSec) {
        backupSkipped = true
    }
    return (true, backupSkipped, nil, false, nil)
}


func handleCmdDispatchGroup(cmd: String, args: [String]) {
    if cmd == "composer-ready" {
        let includeDraft = args.contains("--include-draft")
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: "Gemini.app 未运行",
                gemini_running: false,
                composer_ready: false,
                composer_has_draft: false,
                composer_draft_len: 0
            ))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw: AXUIElement
        switch getMainWindowWithSafeWakeDetailed(axApp) {
        case .window(let win):
            mw = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未找到 Gemini 主窗口", context: failure),
                gemini_running: true,
                composer_ready: false,
                composer_has_draft: false,
                composer_draft_len: 0,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        let contentRoot = findContentContainer(mw) ?? mw
        let composer = findComposerTextArea(contentRoot) ?? (contentRoot !== mw ? findComposerTextArea(mw) : nil)
        let hasComposer = (composer != nil)
        let draftRaw = composer.map { axString($0, kAXValueAttribute) } ?? ""
        let draftTrimmed = draftRaw.trimmingCharacters(in: .whitespacesAndNewlines)
        let hasDraft = !draftTrimmed.isEmpty
        emitAndExit(JSONResult(
            ok: hasComposer,
            code: hasComposer ? 0 : 11,
            message: hasComposer ? "主窗口输入框已就绪" : "主窗口输入框(AXTextArea)尚未就绪",
            error: hasComposer ? nil : "主窗口输入框(AXTextArea)尚未就绪",
            gemini_running: true,
            composer_ready: hasComposer,
            composer_has_draft: hasDraft,
            composer_draft_len: draftTrimmed.count,
            composer_draft_text: (includeDraft && hasDraft) ? draftRaw : nil
        ))
    }

    if cmd == "dump" {
        guard let app = ensureGeminiRunning() else {
            fputs("未找到或无法启动 /Applications/Gemini.app\n", stderr)
            exit(11)
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw: AXUIElement
        switch ensureMainWindowDetailed(axApp, app: app) {
        case .window(let win):
            mw = win
        case .failed(let failure):
            let errMsg = mainWindowUnavailableError("未找到 Gemini 主窗口", context: failure)
            let kbState = failure.snapshot.keybagLockState.map { Int($0) } ?? -1
            fputs("\(errMsg) [window_unavailable_reason=\(failure.reason.rawValue), screen_locked=\(failure.snapshot.screenLocked), display_asleep=\(failure.snapshot.displayAsleep), password_required=\(failure.snapshot.isPasswordRequiredFailSafe), keybag_lock_state=\(kbState)]\n", stderr)
            releaseDisplaySleepAssertion()
            exit(11)
        }
        dumpAXTree(mw, depth: 0, maxDepth: 18)
        releaseDisplaySleepAssertion()
        exit(0)
    }

    if cmd == "connect-folder" {
        var targetDir = ""
        var i = 1
        while i < args.count {
            if args[i] == "--dir", i + 1 < args.count {
                targetDir = args[i + 1]
                i += 2
            } else {
                i += 1
            }
        }
        if targetDir.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "connect-folder 需要 --dir 参数"))
        }
        var isDir: ObjCBool = false
        let absDir = canonicalPath(targetDir)
        guard FileManager.default.fileExists(atPath: absDir, isDirectory: &isDir), isDir.boolValue else {
            emitAndExit(JSONResult(ok: false, code: 2, error: "目标目录不存在：\(absDir)"))
        }

        let activeUserAlias = resolveActiveUserAlias()
        let connected = readAuthorizedConnectedFolders(activeUserAlias: activeUserAlias)
        if connected.contains(absDir) {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "目录已在 Gemini Connected folders 中，无需重复连接",
                folder_mode: "already_connected",
                mount_dir: absDir,
                target_dir: absDir,
                foreground_sec: 0.0,
                connected_folders: connected,
                active_user_alias: activeUserAlias
            ))
        }

        // 为彻底避免前景抢占与窗口抬升，不再在代码内拉起 NSOpenPanel 强制切前台
        emitAndExit(JSONResult(
            ok: false,
            code: 13,
            error: "目录 \(absDir) 尚未加入 Gemini「已连接的文件夹」。为防止切前台与窗口浮起，已禁用自动弹 NSOpenPanel；请手动在 Gemini「设置 -> 已连接的文件夹」添加 \(absDir) 一次，随后执行 `gemini-app-run prepare-pool --dir \(absDir)` 即可全程纯后台零弹窗派活。",
            folder_mode: "unconnected",
            target_dir: absDir,
            foreground_sec: 0.0,
            connected_folders: connected,
            active_user_alias: activeUserAlias
        ))
    }

    if cmd == "prepare-pool-slot" {
        var targetDir = ""
        var i = 1
        while i < args.count {
            if args[i] == "--dir", i + 1 < args.count {
                targetDir = args[i + 1]
                i += 2
            } else {
                i += 1
            }
        }
        if targetDir.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "prepare-pool-slot 需要 --dir 参数"))
        }
        let absDir = canonicalPath(targetDir)
        let connected = readAuthorizedConnectedFolders()
        guard let bestRoot = findBestConnectedRoot(targetCanonical: absDir, roots: connected) else {
            emitAndExit(JSONResult(
                ok: false,
                code: 13,
                error: "目录 \(absDir) 未在 Gemini 已连接目录中，请先在 Gemini 设置里添加后再建槽。",
                folder_mode: "unconnected",
                target_dir: absDir
            ))
        }
        guard let app = ensureGeminiRunning() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "无法启动或连接 /Applications/Gemini.app"))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw: AXUIElement
        switch ensureMainWindowDetailed(axApp, app: app) {
        case .window(let win):
            mw = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("Gemini.app 已运行但未能获取主窗口", context: failure),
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
        let beforeIds = listSidebarConversationIds(mw)
        let snapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw)
        registerAutoDesktopRestore(snapshot: snapshot, app: app, axApp: axApp)
        defer { _ = runPendingDesktopRestoreIfNeeded() }
        var restoreOutcome: (restored: Bool, steps: [String], elapsedSec: Double)? = nil
        func ensureRestored() -> (restored: Bool, steps: [String], elapsedSec: Double) {
            if let existing = restoreOutcome { return existing }
            let r = runPendingDesktopRestoreIfNeeded() ?? restoreDesktopAfterFolderMenu(snapshot: snapshot, app: app, axApp: axApp)
            restoreOutcome = r
            return r
        }

        guard startNewTask(axApp, mw) else {
            let r = ensureRestored()
            emitAndExit(JSONResult(ok: false, code: 12, error: "未能新建对话或切换到任务模式", prev_app: snapshot.prevAppName, desktop_restored: r.restored, gemini_prev_state: snapshot.geminiPrevState, restore_steps: r.steps, restore_sec: r.elapsedSec))
        }
        let conn = connectFolderViaMenu(axApp, targetDir: bestRoot, preferredMountDir: bestRoot)
        let r = ensureRestored()
        if !conn.ok {
            emitAndExit(JSONResult(ok: false, code: 13, error: conn.error ?? "挂载父目录失败", target_dir: absDir, prev_app: snapshot.prevAppName, desktop_restored: r.restored, gemini_prev_state: snapshot.geminiPrevState, restore_steps: r.steps, restore_sec: r.elapsedSec))
        }
        let initPrompt = "[gapp-pool] 初始化后台复用会话槽位（mount=\(bestRoot)），请只回复 OK，不要修改任何文件。"
        let sent = inputAndSendPromptBackground(axApp, prompt: initPrompt)
        if !sent.ok {
            emitAndExit(JSONResult(ok: false, code: 14, error: sent.error ?? "初始化槽位发送失败", mount_dir: bestRoot, prev_app: snapshot.prevAppName, desktop_restored: r.restored, gemini_prev_state: snapshot.geminiPrevState, restore_steps: r.steps, restore_sec: r.elapsedSec, task_limit_reached: sent.taskLimitReached ? true : nil, limit_hint: sent.limitHint))
        }
        var newConvId = ""
        _ = waitUntil(timeoutSec: 5.0, intervalMs: 120) {
            guard let w2 = getMainWindow(axApp) else { return false }
            if let addedId = findFirstNewSidebarConversationId(w2, beforeIds: beforeIds) {
                newConvId = addedId
                return true
            }
            return false
        }
        var slotIdleReady = false
        if !newConvId.isEmpty {
            let idleWaitSec: Double = {
                if let raw = ProcessInfo.processInfo.environment["GEMINI_APP_RUN_PREPARE_IDLE_WAIT_SEC"],
                   let val = Double(raw.trimmingCharacters(in: .whitespacesAndNewlines)),
                   val >= 0.0 {
                    return val
                }
                return 25.0
            }()
            // 等待 UI 将刚发出的初始化消息状态刷新到侧边栏 / stop_button，再轮询直至 "OK" 回复结束变为真正空闲
            if idleWaitSec > 0.0 {
                usleep(350_000)
                slotIdleReady = waitUntil(timeoutSec: idleWaitSec, intervalMs: 250) {
                    guard let w3 = getMainWindow(axApp) else { return false }
                    guard let item = findSidebarConversationById(w3, convId: newConvId) else { return false }
                    if isSidebarItemBusyOrNeedsAttention(item.desc) { return false }
                    let sel = isElementOrRowSelected(item.element)
                    let isSelected = sel.btnSelected || sel.btnValueSelected || sel.parentRowSelected
                    if isSelected {
                        let stopRoot = findContentContainer(w3) ?? w3
                        let stopDepth = (stopRoot === w3) ? 18 : 14
                        if axFind(stopRoot, maxDepth: stopDepth, pred: { axString($0, "AXIdentifier") == "stop_button" }) != nil {
                            return false
                        }
                    }
                    return true
                }
            }
        }
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: slotIdleReady ? "已预建挂载 \(bestRoot) 的空闲复用会话槽位" : "已预建挂载 \(bestRoot) 的复用会话槽位（仍在等待初始化回复结束）",
            folder_mode: conn.mode,
            mount_dir: bestRoot,
            target_dir: absDir,
            foreground_sec: 0.0,
            prev_app: snapshot.prevAppName,
            conv_id: newConvId,
            dispatch_mode: "prepare_pool",
            desktop_restored: r.restored,
            gemini_prev_state: snapshot.geminiPrevState,
            restore_steps: r.steps,
            restore_sec: r.elapsedSec,
            slot_idle_ready: slotIdleReady
        ))
    }

    if cmd == "dismiss-backup-prompt" {
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "Gemini.app 未运行，无需处理备份上限提示",
                gemini_running: false,
                backup_skipped: false
            ))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        guard getMainWindow(axApp) != nil else {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "Gemini 主窗口未打开，无需处理备份上限提示",
                gemini_running: true,
                backup_skipped: false
            ))
        }
        let skipped = dismissBackupLimitCardIfPresent(axApp, waitTimeoutSec: 0.0)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: skipped ? "已后台点击备份上限提示卡片的「继续」按钮" : "未发现备份上限提示卡片",
            gemini_running: true,
            backup_skipped: skipped
        ))
    }

    if cmd == "dispatch" {
        var targetDir = ""
        var mountDir: String? = nil
        var prompt = ""
        var targetModel = ""
        var allowFolderMenu = false
        var forceNewConv = false
        var skipPostWait = false
        var fastNewCid = false
        var requestedTool = ""
        var requestedMode = ""
        var requestedNotebook = ""
        var requestedGem = ""
        var attachments: [String] = []
        var preferredConvIds: [String] = []
        var excludedConvIds: Set<String> = []
        var i = 1
        while i < args.count {
            if args[i] == "--dir", i + 1 < args.count {
                targetDir = args[i + 1]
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
            } else if args[i] == "--notebook", i + 1 < args.count {
                requestedNotebook = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
                i += 2
            } else if args[i] == "--gem", i + 1 < args.count {
                requestedGem = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
                i += 2
            } else if args[i] == "--preferred-conv", i + 1 < args.count {
                preferredConvIds.append(args[i + 1])
                i += 2
            } else if args[i] == "--exclude-conv", i + 1 < args.count {
                excludedConvIds.insert(args[i + 1])
                i += 2
            } else if args[i] == "--allow-folder-menu" {
                allowFolderMenu = true
                i += 1
            } else if args[i] == "--new-conv" {
                forceNewConv = true
                allowFolderMenu = true
                i += 1
            } else if args[i] == "--skip-post-wait" {
                skipPostWait = true
                i += 1
            } else if args[i] == "--fast-new-cid" {
                fastNewCid = true
                i += 1
            } else if args[i] == "--allow-open-panel" {
                // 兼容旧 CLI 参数：不再走前台 open-panel
                i += 1
            } else {
                i += 1
            }
        }
        let dispatchValidation = validateDispatchFlags(
            requestedMode: requestedMode,
            targetDir: targetDir,
            prompt: prompt,
            notebook: requestedNotebook,
            gem: requestedGem,
            attachments: attachments
        )
        if !dispatchValidation.ok {
            emitAndExit(JSONResult(ok: false, code: 2, error: dispatchValidation.error ?? "dispatch 参数无效"))
        }
        let isLightweightChat = dispatchValidation.isLightweightChat

        if isLightweightChat {
            let prevName = NSWorkspace.shared.frontmostApplication?.localizedName ?? ""
            guard let app = ensureGeminiRunning() else {
                emitAndExit(JSONResult(ok: false, code: 11, error: "无法启动或连接 /Applications/Gemini.app"))
            }
            let axApp = AXUIElementCreateApplication(app.processIdentifier)
            let mw: AXUIElement
            switch ensureMainWindowDetailed(axApp, app: app) {
            case .window(let win):
                mw = win
            case .failed(let failure):
                emitAndExit(JSONResult(
                    ok: false,
                    code: 11,
                    error: mainWindowUnavailableError("Gemini.app 已运行但未能获取主窗口", context: failure),
                    screen_locked: failure.snapshot.screenLocked,
                    display_asleep: failure.snapshot.displayAsleep,
                    password_required: failure.snapshot.isPasswordRequiredFailSafe,
                    keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                    grace_remaining_sec: failure.snapshot.graceRemainingSec,
                    screen_saver_running: failure.snapshot.screenSaverRunning,
                    window_unavailable_reason: failure.reason.rawValue
                ))
            }
            let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw)
            registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
            defer { _ = runPendingDesktopRestoreIfNeeded() }
            dismissStaleDialogs(axApp)
            let beforeIds = listSidebarConversationIds(mw)

            var chatDispatchMode = "chat_new"
            var matchedNotebookId: String? = nil
            var matchedGemName: String? = nil

            if !requestedNotebook.isEmpty {
                let nbRes = openSidebarNotebook(axApp, query: requestedNotebook)
                if !nbRes.ok {
                    emitAndExit(JSONResult(ok: false, code: 12, error: nbRes.error ?? "进入笔记本失败", prev_app: prevName, dispatch_mode: "chat_notebook"))
                }
                chatDispatchMode = "chat_notebook"
                matchedNotebookId = nbRes.notebookId
            } else if !requestedGem.isEmpty {
                let gemRes = openSidebarGem(axApp, query: requestedGem)
                if !gemRes.ok {
                    emitAndExit(JSONResult(ok: false, code: 12, error: gemRes.error ?? "进入智能体失败", prev_app: prevName, dispatch_mode: "chat_gem"))
                }
                chatDispatchMode = "chat_gem"
                matchedGemName = gemRes.gemName
            } else {
                guard startNewChat(axApp, mw) else {
                    emitAndExit(JSONResult(ok: false, code: 12, error: "未能发起新对话进入轻量 Chat 视图", prev_app: prevName, dispatch_mode: "chat_new"))
                }
            }

            var finalModelChat = readCurrentModelName(axApp) ?? ""
            var modelChangedChat = false
            if !targetModel.isEmpty {
                let mRes = selectModelIfNeeded(axApp, targetModel: targetModel)
                finalModelChat = mRes.currentModel
                modelChangedChat = mRes.changed
                if !mRes.ok {
                    emitAndExit(JSONResult(
                        ok: false,
                        code: 14,
                        error: mRes.error ?? "切换模型失败",
                        foreground_sec: 0.0,
                        prev_app: prevName,
                        dispatch_mode: chatDispatchMode,
                        model_tier: finalModelChat,
                        model_readable: !finalModelChat.isEmpty,
                        model_changed: false,
                        available_models: mRes.availableModels.isEmpty ? nil : mRes.availableModels,
                        notebook_id: matchedNotebookId,
                        gem_name: matchedGemName
                    ))
                }
            }

            let effectiveToolChat = !requestedTool.isEmpty ? requestedTool : (kLightweightToolModes.contains(requestedMode) ? requestedMode : "")
            let toolAppliedChat: Bool? = effectiveToolChat.isEmpty ? nil : selectAttachToolIfAvailable(axApp, toolName: effectiveToolChat)
            let modeAppliedChat: Bool? = requestedMode.isEmpty ? nil : (requestedMode == "chat" || (toolAppliedChat == true))
            let attachViaUiChat: Bool? = attachments.isEmpty ? nil : false

            let sent = inputAndSendPromptBackground(axApp, prompt: prompt, skipPostWait: skipPostWait)
            if !sent.ok {
                emitAndExit(JSONResult(
                    ok: false,
                    code: 14,
                    error: sent.error ?? "轻量对话发送失败",
                    foreground_sec: 0.0,
                    prev_app: prevName,
                    backup_skipped: sent.backupSkipped,
                    dispatch_mode: chatDispatchMode,
                    model_tier: finalModelChat.isEmpty ? nil : finalModelChat,
                    model_readable: !finalModelChat.isEmpty,
                    model_changed: modelChangedChat,
                    attach_via_ui: attachViaUiChat,
                    attachments: attachments.isEmpty ? nil : attachments,
                    requested_tool: requestedTool.isEmpty ? nil : requestedTool,
                    requested_mode: requestedMode.isEmpty ? nil : requestedMode,
                    tool_applied: toolAppliedChat,
                    mode_applied: modeAppliedChat,
                    task_limit_reached: sent.taskLimitReached ? true : nil,
                    limit_hint: sent.limitHint,
                    notebook_id: matchedNotebookId,
                    gem_name: matchedGemName
                ))
            }

            var newCid = ""
            let newCidTimeout = fastNewCid ? kFastNewMenuConvIdWaitTimeoutSec : kNewMenuConvIdWaitTimeoutSec
            let newCidInterval = fastNewCid ? kFastNewMenuConvIdPollIntervalMs : kNewMenuConvIdPollIntervalMs
            _ = waitUntil(timeoutSec: newCidTimeout, intervalMs: newCidInterval) {
                guard let w2 = getMainWindow(axApp) else { return false }
                if let addedId = findFirstNewSidebarConversationId(w2, beforeIds: beforeIds) {
                    newCid = addedId
                    return true
                }
                return false
            }
            let title = getMainWindow(axApp).map { axString($0, kAXTitleAttribute) } ?? ""
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "已通过轻量 Chat 模式派发到 Gemini.app",
                foreground_sec: 0.0,
                prev_app: prevName,
                window_title: title,
                backup_skipped: sent.backupSkipped,
                conv_id: newCid.isEmpty ? nil : newCid,
                dispatch_mode: chatDispatchMode,
                model_tier: finalModelChat.isEmpty ? nil : finalModelChat,
                model_readable: !finalModelChat.isEmpty,
                model_changed: modelChangedChat,
                attach_via_ui: attachViaUiChat,
                attachments: attachments.isEmpty ? nil : attachments,
                requested_tool: requestedTool.isEmpty ? nil : requestedTool,
                requested_mode: requestedMode.isEmpty ? nil : requestedMode,
                tool_applied: toolAppliedChat,
                mode_applied: modeAppliedChat,
                notebook_id: matchedNotebookId,
                gem_name: matchedGemName
            ))
        }

        if targetDir.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "dispatch 需要 --dir 与 --prompt 参数"))
        }
        var isDir: ObjCBool = false
        let absDir = canonicalPath(targetDir)
        guard FileManager.default.fileExists(atPath: absDir, isDirectory: &isDir), isDir.boolValue else {
            emitAndExit(JSONResult(ok: false, code: 2, error: "目标项目文件夹不存在：\(absDir)"))
        }

        let connected = readAuthorizedConnectedFolders()
        let resolvedMount: String
        if let md = mountDir, !md.isEmpty {
            resolvedMount = canonicalPath(md)
        } else if let best = findBestConnectedRoot(targetCanonical: absDir, roots: connected) {
            resolvedMount = best
        } else {
            emitAndExit(JSONResult(
                ok: false,
                code: 13,
                error: "目标目录 \(absDir) 不在任何已连接父目录内。请先在 Gemini「设置 -> 已连接的文件夹」添加父目录，再执行 `gemini-app-run prepare-pool --dir <父目录>`。",
                folder_mode: "unconnected",
                target_dir: absDir,
                foreground_sec: 0.0
            ))
        }

        let prevName = NSWorkspace.shared.frontmostApplication?.localizedName ?? ""
        guard let app = ensureGeminiRunning() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "无法启动或连接 /Applications/Gemini.app"))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw: AXUIElement
        switch ensureMainWindowDetailed(axApp, app: app) {
        case .window(let win):
            mw = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("Gemini.app 已运行但未能获取主窗口", context: failure),
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }

        let snapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw)
        registerAutoDesktopRestore(snapshot: snapshot, app: app, axApp: axApp)
        defer { _ = runPendingDesktopRestoreIfNeeded() }
        dismissStaleDialogs(axApp)

        var selectedConvId: String? = nil
        var dispatchMode = "reuse"
        var folderMode = (resolvedMount == absDir) ? "exact" : "parent"

        // 默认走纯零弹窗复用已挂载目录的空闲会话，不触发 ConnectedFolderNSMenu；
        // 传入 --new-conv 时直接跳过复用扫描，新建全新独立对话。
        let reuse: ReuseSelectionOutcome = forceNewConv
            ? ReuseSelectionOutcome(
                ok: false,
                convId: nil,
                skippedBusyCount: 0,
                preferredBusyCount: 0,
                invalidRegisteredConvIds: [],
                error: "已请求 --new-conv 新建独立对话"
            )
            : selectReusableMountedConversation(
                axApp,
                mountCanonical: resolvedMount,
                preferredConvIds: preferredConvIds,
                excludedConvIds: excludedConvIds
            )
        if reuse.ok, let cid = reuse.convId {
            selectedConvId = cid
            dispatchMode = "reuse"
        } else if allowFolderMenu {
            // 仅在显式允许 --allow-folder-menu 时才走新建对话 + 文件夹菜单建槽；建槽前已拍桌面快照，菜单收尾后立刻恢复桌面（目标打断 < 1s）
            let beforeIds = listSidebarConversationIds(mw)
            var restoreOutcome: (restored: Bool, steps: [String], elapsedSec: Double)? = nil
            func ensureRestored() -> (restored: Bool, steps: [String], elapsedSec: Double) {
                if let existing = restoreOutcome { return existing }
                let r = runPendingDesktopRestoreIfNeeded() ?? restoreDesktopAfterFolderMenu(snapshot: snapshot, app: app, axApp: axApp)
                restoreOutcome = r
                return r
            }
            guard startNewTask(axApp, mw) else {
                let r = ensureRestored()
                emitAndExit(JSONResult(
                    ok: false,
                    code: 12,
                    error: "未能新建对话或切换到 Gemini 任务模式",
                    prev_app: snapshot.prevAppName,
                    desktop_restored: r.restored,
                    gemini_prev_state: snapshot.geminiPrevState,
                    restore_steps: r.steps,
                    restore_sec: r.elapsedSec
                ))
            }
            let conn = connectFolderViaMenu(axApp, targetDir: absDir, preferredMountDir: resolvedMount)
            // 文件夹菜单选完即刻恢复桌面，再在后台写入提示词并发送，把窗口/焦点打断压到最低
            let r = ensureRestored()
            if !conn.ok {
                emitAndExit(JSONResult(
                    ok: false,
                    code: 13,
                    error: conn.error ?? "连接项目文件夹失败",
                    folder_mode: conn.mode,
                    mount_dir: conn.mountDir,
                    target_dir: absDir,
                    foreground_sec: 0.0,
                    prev_app: snapshot.prevAppName,
                    desktop_restored: r.restored,
                    gemini_prev_state: snapshot.geminiPrevState,
                    restore_steps: r.steps,
                    restore_sec: r.elapsedSec
                ))
            }
            folderMode = conn.mode
            dispatchMode = "new_menu"
            var finalModelNew = readCurrentModelName(axApp) ?? ""
            var modelChangedNew = false
            if !targetModel.isEmpty {
                let mRes = selectModelIfNeeded(axApp, targetModel: targetModel)
                finalModelNew = mRes.currentModel
                modelChangedNew = mRes.changed
                if !mRes.ok {
                    emitAndExit(JSONResult(
                        ok: false,
                        code: 14,
                        error: mRes.error ?? "切换模型失败",
                        folder_mode: folderMode,
                        mount_dir: conn.mountDir,
                        target_dir: absDir,
                        foreground_sec: 0.0,
                        prev_app: snapshot.prevAppName,
                        dispatch_mode: dispatchMode,
                        desktop_restored: r.restored,
                        gemini_prev_state: snapshot.geminiPrevState,
                        restore_steps: r.steps,
                        restore_sec: r.elapsedSec,
                        model_tier: finalModelNew,
                        model_readable: !finalModelNew.isEmpty,
                        model_changed: false,
                        available_models: mRes.availableModels.isEmpty ? nil : mRes.availableModels
                    ))
                }
            }
            let effectiveToolNew = !requestedTool.isEmpty ? requestedTool : (kLightweightToolModes.contains(requestedMode) ? requestedMode : "")
            let toolAppliedNew: Bool? = effectiveToolNew.isEmpty ? nil : selectAttachToolIfAvailable(axApp, toolName: effectiveToolNew)
            let modeAppliedNew: Bool? = requestedMode.isEmpty ? nil : (requestedMode == "task" || (toolAppliedNew == true))
            let attachViaUiNew: Bool? = attachments.isEmpty ? nil : false
            let sent = inputAndSendPromptBackground(axApp, prompt: prompt, skipPostWait: skipPostWait)
            if !sent.ok {
                emitAndExit(JSONResult(
                    ok: false,
                    code: 14,
                    error: sent.error ?? "发送任务失败",
                    folder_mode: folderMode,
                    mount_dir: conn.mountDir,
                    target_dir: absDir,
                    foreground_sec: 0.0,
                    prev_app: snapshot.prevAppName,
                    backup_skipped: sent.backupSkipped,
                    dispatch_mode: dispatchMode,
                    desktop_restored: r.restored,
                    gemini_prev_state: snapshot.geminiPrevState,
                    restore_steps: r.steps,
                    restore_sec: r.elapsedSec,
                    model_tier: finalModelNew.isEmpty ? nil : finalModelNew,
                    model_readable: !finalModelNew.isEmpty,
                    model_changed: modelChangedNew,
                    attach_via_ui: attachViaUiNew,
                    attachments: attachments.isEmpty ? nil : attachments,
                    requested_tool: requestedTool.isEmpty ? nil : requestedTool,
                    requested_mode: requestedMode.isEmpty ? nil : requestedMode,
                    tool_applied: toolAppliedNew,
                    mode_applied: modeAppliedNew,
                    task_limit_reached: sent.taskLimitReached ? true : nil,
                    limit_hint: sent.limitHint
                ))
            }
            var newCid = ""
            let newCidTimeout = fastNewCid ? kFastNewMenuConvIdWaitTimeoutSec : kNewMenuConvIdWaitTimeoutSec
            let newCidInterval = fastNewCid ? kFastNewMenuConvIdPollIntervalMs : kNewMenuConvIdPollIntervalMs
            _ = waitUntil(timeoutSec: newCidTimeout, intervalMs: newCidInterval) {
                guard let w2 = getMainWindow(axApp) else { return false }
                if let addedId = findFirstNewSidebarConversationId(w2, beforeIds: beforeIds) {
                    newCid = addedId
                    return true
                }
                return false
            }
            let title = getMainWindow(axApp).map { axString($0, kAXTitleAttribute) } ?? ""
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "任务已通过显式菜单建槽派发到 Gemini.app",
                folder_mode: folderMode,
                mount_dir: conn.mountDir,
                target_dir: absDir,
                foreground_sec: 0.0,
                prev_app: snapshot.prevAppName,
                window_title: title,
                backup_skipped: sent.backupSkipped,
                conv_id: newCid.isEmpty ? nil : newCid,
                dispatch_mode: dispatchMode,
                desktop_restored: r.restored,
                gemini_prev_state: snapshot.geminiPrevState,
                restore_steps: r.steps,
                restore_sec: r.elapsedSec,
                model_tier: finalModelNew.isEmpty ? nil : finalModelNew,
                model_readable: !finalModelNew.isEmpty,
                model_changed: modelChangedNew,
                attach_via_ui: attachViaUiNew,
                attachments: attachments.isEmpty ? nil : attachments,
                requested_tool: requestedTool.isEmpty ? nil : requestedTool,
                requested_mode: requestedMode.isEmpty ? nil : requestedMode,
                tool_applied: toolAppliedNew,
                mode_applied: modeAppliedNew
            ))
        } else {
            // 仅当目标目录的已登记槽位真实忙碌时才标 pool_all_busy=true，避免因无关会话或坏槽位触发上层循环重扫
            let allBusy = !preferredConvIds.isEmpty && reuse.preferredBusyCount > 0
            emitAndExit(JSONResult(
                ok: false,
                code: 13,
                error: reuse.error ?? "未找到可复用的空闲已挂载会话",
                folder_mode: folderMode,
                mount_dir: resolvedMount,
                target_dir: absDir,
                foreground_sec: 0.0,
                prev_app: prevName,
                dispatch_mode: "reuse_failed",
                pool_all_busy: allBusy,
                invalid_convs: reuse.invalidRegisteredConvIds.isEmpty ? nil : reuse.invalidRegisteredConvIds
            ))
        }

        var finalModel = readCurrentModelName(axApp) ?? ""
        var modelChanged = false
        if !targetModel.isEmpty {
            let mRes = selectModelIfNeeded(axApp, targetModel: targetModel)
            finalModel = mRes.currentModel
            modelChanged = mRes.changed
            if !mRes.ok {
                emitAndExit(JSONResult(
                    ok: false,
                    code: 14,
                    error: mRes.error ?? "切换模型失败",
                    folder_mode: folderMode,
                    mount_dir: resolvedMount,
                    target_dir: absDir,
                    foreground_sec: 0.0,
                    prev_app: prevName,
                    conv_id: selectedConvId,
                    dispatch_mode: dispatchMode,
                    model_tier: finalModel,
                    model_readable: !finalModel.isEmpty,
                    model_changed: false,
                    available_models: mRes.availableModels.isEmpty ? nil : mRes.availableModels
                ))
            }
        }

        let effectiveToolReuse = !requestedTool.isEmpty ? requestedTool : (kLightweightToolModes.contains(requestedMode) ? requestedMode : "")
        let toolAppliedReuse: Bool? = effectiveToolReuse.isEmpty ? nil : selectAttachToolIfAvailable(axApp, toolName: effectiveToolReuse)
        let modeAppliedReuse: Bool? = requestedMode.isEmpty ? nil : (requestedMode == "task" || (toolAppliedReuse == true))
        let attachViaUiReuse: Bool? = attachments.isEmpty ? nil : false

        let sent = inputAndSendPromptBackground(axApp, prompt: prompt, skipPostWait: skipPostWait)
        if !sent.ok {
            emitAndExit(JSONResult(
                ok: false,
                code: 14,
                error: sent.error ?? "发送任务失败",
                folder_mode: folderMode,
                mount_dir: resolvedMount,
                target_dir: absDir,
                foreground_sec: 0.0,
                prev_app: prevName,
                backup_skipped: sent.backupSkipped,
                conv_id: selectedConvId,
                dispatch_mode: dispatchMode,
                model_tier: finalModel,
                model_readable: !finalModel.isEmpty,
                model_changed: modelChanged,
                attach_via_ui: attachViaUiReuse,
                attachments: attachments.isEmpty ? nil : attachments,
                requested_tool: requestedTool.isEmpty ? nil : requestedTool,
                requested_mode: requestedMode.isEmpty ? nil : requestedMode,
                tool_applied: toolAppliedReuse,
                mode_applied: modeAppliedReuse,
                task_limit_reached: sent.taskLimitReached ? true : nil,
                limit_hint: sent.limitHint
            ))
        }

        let title = getMainWindow(axApp).map { axString($0, kAXTitleAttribute) } ?? ""
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: sent.backupSkipped ? "任务已零弹窗复用会话后台派发（已自动跳过备份上限提示）" : "任务已零弹窗复用会话后台派发",
            folder_mode: folderMode,
            mount_dir: resolvedMount,
            target_dir: absDir,
            foreground_sec: 0.0,
            prev_app: prevName,
            window_title: title,
            backup_skipped: sent.backupSkipped,
            conv_id: selectedConvId,
            dispatch_mode: dispatchMode,
            model_tier: finalModel,
            model_readable: !finalModel.isEmpty,
            model_changed: modelChanged,
            attach_via_ui: attachViaUiReuse,
            attachments: attachments.isEmpty ? nil : attachments,
            requested_tool: requestedTool.isEmpty ? nil : requestedTool,
            requested_mode: requestedMode.isEmpty ? nil : requestedMode,
            tool_applied: toolAppliedReuse,
            mode_applied: modeAppliedReuse
        ))
    }

}
