import Cocoa
import ApplicationServices
import Darwin
import Foundation
import IOKit.pwr_mgt

// MARK: - Full-Harvest Pure Helpers & Lightweight Chat / Gem / Library / Scheduled / Media AX Support

let kValidDispatchModes: Set<String> = Set(["", "task", "chat", "research", "image", "video", "music"])
let kLightweightToolModes: Set<String> = Set(["research", "image", "video", "music"])
let kSupportedModesList: [String] = ["task", "chat", "research", "image", "video", "music"]
let kSupportedMediaExtensions: Set<String> = Set([
    "png", "jpg", "jpeg", "webp", "gif",
    "mp4", "mov", "webm",
    "mp3", "wav", "m4a",
])

func isLightweightChatDispatch(requestedMode: String, targetDir: String, notebook: String, gem: String) -> Bool {
    let mode = requestedMode.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if mode == "task" { return false }
    if mode == "chat" { return true }
    let hasNotebook = !notebook.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    let hasGem = !gem.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    if hasNotebook || hasGem { return true }
    let dirEmpty = targetDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    if dirEmpty && kLightweightToolModes.contains(mode) { return true }
    return false
}

func validateDispatchFlags(
    requestedMode: String,
    targetDir: String,
    prompt: String,
    notebook: String,
    gem: String,
    attachments: [String]
) -> (ok: Bool, error: String?, isLightweightChat: Bool) {
    if prompt.isEmpty {
        return (false, "dispatch 需要 --prompt 参数", false)
    }
    let mode = requestedMode.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if !kValidDispatchModes.contains(mode) {
        return (false, "dispatch 不支持的 --mode 参数：\(mode)（支持 task|chat|research|image|video|music）", false)
    }
    let hasNotebook = !notebook.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    let hasGem = !gem.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
    if hasNotebook && hasGem {
        return (false, "dispatch 不支持同时传入 --notebook 与 --gem", false)
    }
    if mode == "task" && (hasNotebook || hasGem) {
        return (false, "dispatch 不支持将 --mode task 与 --notebook/--gem 同时使用", false)
    }
    for att in attachments {
        if !FileManager.default.fileExists(atPath: att) {
            return (false, "dispatch 附件文件不存在：\(att)", false)
        }
    }
    let lightweight = isLightweightChatDispatch(
        requestedMode: mode,
        targetDir: targetDir,
        notebook: notebook,
        gem: gem
    )
    if !lightweight && targetDir.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty {
        return (false, "dispatch 需要 --dir 与 --prompt 参数", false)
    }
    return (true, nil, lightweight)
}

func isSupportedMediaFilename(_ filename: String) -> Bool {
    let trimmed = filename.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty, !trimmed.hasPrefix(".") else { return false }
    let lower = trimmed.lowercased()
    if lower.hasSuffix(".crdownload") || lower.hasSuffix(".download") || lower.hasSuffix(".part") {
        return false
    }
    let ext = URL(fileURLWithPath: trimmed).pathExtension.lowercased()
    return !ext.isEmpty && kSupportedMediaExtensions.contains(ext)
}

func parseLibraryKind(_ raw: String) -> String? {
    let norm = raw.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    if norm.isEmpty { return "all" }
    switch norm {
    case "all", "doc", "image", "video":
        return norm
    default:
        return nil
    }
}

func classifyLibraryItemKind(role: String, id: String, desc: String, title: String, help: String) -> String? {
    let idL = id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let descT = desc.trimmingCharacters(in: .whitespacesAndNewlines)
    let descL = descT.lowercased()
    let titleL = title.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let helpT = help.trimmingCharacters(in: .whitespacesAndNewlines)
    let helpL = helpT.lowercased()

    if descT == "图片" || descL == "image" || descL == "images" || helpT.contains("图片") || helpL.contains("image") {
        return "image"
    }
    if descT == "视频" || descL == "video" || descL == "videos" || helpT.contains("视频") || helpL.contains("video") {
        return "video"
    }
    if descL.contains("canvas") || idL.contains("canvas") || helpL.contains("canvas") ||
       titleL.contains("canvas") || descT.contains("文档") || helpT.contains("文档") ||
       descL.contains("document") || helpL.contains("document") {
        return "doc"
    }
    if role == "AXImage" {
        return "image"
    }
    return nil
}

func filterLibraryItems(_ items: [LibraryItemInfo], kind: String) -> [LibraryItemInfo] {
    let norm = parseLibraryKind(kind) ?? "all"
    let matched = (norm == "all") ? items : items.filter { $0.kind == norm }
    return matched.enumerated().map { idx, item in
        LibraryItemInfo(kind: item.kind, title: item.title, help: item.help, index: idx)
    }
}

func parseUrlAndTitle(_ raw: String) -> (url: String?, title: String) {
    let trimmed = raw.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty else { return (nil, "") }
    let pattern = #"https?://[^\s\)\]>\"']+"#
    var foundUrl: String? = nil
    var titlePart = trimmed
    if let re = try? NSRegularExpression(pattern: pattern, options: [.caseInsensitive]),
       let match = re.firstMatch(in: trimmed, range: NSRange(trimmed.startIndex..., in: trimmed)),
       let range = Range(match.range, in: trimmed) {
        foundUrl = String(trimmed[range])
        let before = String(trimmed[..<range.lowerBound]).trimmingCharacters(in: CharacterSet(charactersIn: " \t\n-–—:|[]()"))
        let after = String(trimmed[range.upperBound...]).trimmingCharacters(in: CharacterSet(charactersIn: " \t\n-–—:|[]()"))
        titlePart = !before.isEmpty ? before : after
    }
    if titlePart.hasPrefix("notebooks/") {
        let stripped = String(titlePart.dropFirst("notebooks/".count)).trimmingCharacters(in: .whitespacesAndNewlines)
        if !stripped.isEmpty { titlePart = stripped }
    }
    return (foundUrl, titlePart)
}

func extractLatestReplyText(from blocks: [String]) -> String {
    let chromeExact = Set([
        "问问 gemini", "分配任务", "接下来做什么", "选择模型", "附加", "发送", "停止",
        "复制", "好", "不好", "分享", "更多", "朗读", "导出", "重新生成",
        "ask gemini", "assign a task", "what's next", "select model", "attach", "send", "stop",
        "copy", "good response", "bad response", "share", "more", "listen", "export", "regenerate",
    ])
    let chromeSubstrings = [
        "gemini 可能会犯错",
        "gemini can make mistakes",
        "选择模型",
        "select model",
    ]
    var cleaned: [String] = []
    var seen = Set<String>()
    for raw in blocks {
        let t = raw.trimmingCharacters(in: .whitespacesAndNewlines)
        if t.isEmpty { continue }
        let tl = t.lowercased()
        if chromeExact.contains(tl) { continue }
        if t.count <= 80 && chromeSubstrings.contains(where: { tl.contains($0) }) { continue }
        if !seen.contains(t) {
            seen.insert(t)
            cleaned.append(t)
        }
    }
    return cleaned.joined(separator: "\n")
}

func startNewChat(_ axApp: AXUIElement, _ mw: AXUIElement) -> Bool {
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

    let composerReady = waitUntil(timeoutSec: kWindowAppearTimeoutSec, intervalMs: 80) {
        guard let curWin = getMainWindow(axApp) else { return false }
        return findComposerTextArea(curWin) != nil
    }
    if !composerReady { return false }

    // 若前一个会话停留在粘性 Task 模式，主动退出 Task 模式回到干净 Chat 视图（绝不主动切入 Task 模式）
    if let curWin = getMainWindow(axApp), isInTaskMode(curWin) {
        if let mb = axAttr(axApp, kAXMenuBarAttribute),
           let swChat = axFind(mb as! AXUIElement, maxDepth: 4, pred: {
               let t = axString($0, kAXTitleAttribute)
               return t == "切换到对话" || t.lowercased().contains("switch to chat")
           }) {
            _ = axPress(swChat)
        } else if let modeBtn = axFind(curWin, maxDepth: 15, pred: { el in
            guard axString(el, "AXIdentifier") == "chat-input-mode-assign" else { return false }
            let h = axString(el, kAXHelpAttribute)
            let d = axString(el, kAXDescriptionAttribute)
            return h.contains("切换到对话") || h.lowercased().contains("switch to chat") ||
                   d.contains("切换到对话") || d.lowercased().contains("switch to chat")
        }) {
            _ = axPress(modeBtn)
        }
        _ = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
            guard let w = getMainWindow(axApp) else { return false }
            return !isInTaskMode(w) && findComposerTextArea(w) != nil
        }
    }

    guard let finalWin = getMainWindow(axApp) else { return false }
    return findComposerTextArea(finalWin) != nil
}

func findSidebarButtonByLabels(_ mw: AXUIElement, labels: [String]) -> AXUIElement? {
    let root = findSidebarContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 16 : 12
    let lowerSet = Set(labels.map { $0.lowercased() })
    return axFind(root, maxDepth: depthLimit, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
        let id = axString(el, "AXIdentifier")
        if id.hasPrefix("sidebar.conversation.") || id.hasPrefix("notebooks/") { return false }
        let desc = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let title = axString(el, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        return lowerSet.contains(desc) || lowerSet.contains(title)
    })
}

func openSidebarNotebook(_ axApp: AXUIElement, query: String) -> (ok: Bool, notebookId: String?, error: String?) {
    let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !q.isEmpty else { return (false, nil, "笔记本名称或 ID 不能为空") }
    let ql = q.lowercased()
    _ = ensureSidebarVisible(axApp)
    guard let mw0 = getMainWindow(axApp) else { return (false, nil, "未找到 Gemini 主窗口") }

    func findNotebookBtn(_ w: AXUIElement) -> (id: String, el: AXUIElement)? {
        let root = findSidebarContainer(w) ?? w
        let depthLimit = (root === w) ? 16 : 12
        var exact: (id: String, el: AXUIElement)? = nil
        var partial: (id: String, el: AXUIElement)? = nil
        func walk(_ el: AXUIElement, depth: Int) {
            if exact != nil { return }
            let attrs = axSidebarNodeAttrs(el)
            if attrs.role == "AXMenu" || attrs.role == "AXScrollBar" { return }
            if attrs.role == "AXButton" {
                if attrs.id.hasPrefix("notebooks/") {
                    let idL = attrs.id.lowercased()
                    let suffixL = String(attrs.id.dropFirst("notebooks/".count)).lowercased()
                    let titleL = attrs.desc.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
                    if idL == ql || suffixL == ql || titleL == ql {
                        exact = (attrs.id, el)
                        return
                    }
                    if partial == nil && (idL.contains(ql) || titleL.contains(ql)) {
                        partial = (attrs.id, el)
                    }
                }
                return
            }
            if depth >= depthLimit { return }
            for c in axChildren(el) {
                walk(c, depth: depth + 1)
                if exact != nil { return }
            }
        }
        walk(root, depth: 0)
        return exact ?? partial
    }

    var hit = findNotebookBtn(mw0)
    if hit == nil {
        let nbMeta = listSidebarNotebooks(mw0)
        if nbMeta.expanded == false,
           let toggleBtn = findSidebarButtonByLabels(mw0, labels: ["笔记本", "notebooks"]) {
            _ = axPress(toggleBtn)
            usleep(250_000)
            if let mw1 = getMainWindow(axApp) {
                hit = findNotebookBtn(mw1)
            }
        }
    }

    guard let found = hit else {
        return (false, nil, "未在侧边栏找到匹配的笔记本：\(q)")
    }
    _ = axPress(found.el)
    usleep(300_000)

    let ready = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
        guard let w = getMainWindow(axApp) else { return false }
        return findComposerTextArea(w) != nil
    }
    if !ready, let w = getMainWindow(axApp) {
        let content = findContentContainer(w) ?? w
        if let newBtn = axFind(content, maxDepth: 14, pred: { el in
            guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
            let d = axString(el, kAXDescriptionAttribute).lowercased()
            let t = axString(el, kAXTitleAttribute).lowercased()
            return d.contains("新对话") || t.contains("新对话") || d.contains("new chat") || t.contains("new chat")
        }) {
            _ = axPress(newBtn)
            _ = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
                guard let w2 = getMainWindow(axApp) else { return false }
                return findComposerTextArea(w2) != nil
            }
        }
    }
    guard let wFinal = getMainWindow(axApp), findComposerTextArea(wFinal) != nil else {
        return (false, found.id, "进入笔记本「\(q)」后未找到对话输入框")
    }
    return (true, found.id, nil)
}

func scanGemsInContent(_ mw: AXUIElement) -> [(info: GemInfo, element: AXUIElement)] {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    let ignoreLabels = Set([
        "新建 gem", "新 gem", "新建智能体", "创建 gem", "new gem", "create gem",
        "返回", "back", "搜索", "search", "关闭", "close", "取消", "cancel",
        "编辑", "edit", "删除", "delete", "更多", "more", "附加", "attach",
        "发送", "send", "停止", "stop", "侧边栏", "sidebar",
    ])
    var results: [(info: GemInfo, element: AXUIElement)] = []
    var seenKeys = Set<String>()

    func walk(_ el: AXUIElement, depth: Int) {
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" || role == "AXMenu" || role == "AXScrollBar" || role == "AXTextArea" { return }
        if role == "AXButton" {
            let id = axString(el, "AXIdentifier").trimmingCharacters(in: .whitespacesAndNewlines)
            let titleRaw = axString(el, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            let descRaw = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            let helpRaw = axString(el, kAXHelpAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            if id == "sidebar_toggle" || id == "send_button" || id == "stop_button" || id == "tab_stop_model_selector" || id == "chat-input-mode-assign" {
                return
            }
            let primary = !titleRaw.isEmpty ? titleRaw : descRaw
            let primaryL = primary.lowercased()
            if primary.isEmpty || ignoreLabels.contains(primaryL) || primaryL.contains("选择模型") || primaryL.contains("select model") {
                return
            }
            let descriptionText = (!descRaw.isEmpty && descRaw != primary) ? descRaw : helpRaw
            let gemId = !id.isEmpty ? id : primary
            let dedupKey = (gemId + "|" + primary).lowercased()
            if !seenKeys.contains(dedupKey) {
                seenKeys.insert(dedupKey)
                results.append((
                    info: GemInfo(id: gemId, title: primary, description: descriptionText),
                    element: el
                ))
            }
            return
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            walk(c, depth: depth + 1)
        }
    }
    walk(root, depth: 0)
    // Enrich description from child static texts if empty
    if !results.isEmpty {
        for idx in 0..<results.count where results[idx].info.description.isEmpty {
            var statics: [AXUIElement] = []
            axFindAll(results[idx].element, maxDepth: 4, pred: { axString($0, kAXRoleAttribute) == "AXStaticText" }, out: &statics)
            let parts = statics.map { axString($0, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines) }
                .filter { !$0.isEmpty && $0 != results[idx].info.title }
            if !parts.isEmpty {
                results[idx].info.description = parts.joined(separator: " ")
            }
        }
    }
    return results
}

func openSidebarGem(_ axApp: AXUIElement, query: String) -> (ok: Bool, gemName: String?, error: String?) {
    let q = query.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !q.isEmpty else { return (false, nil, "智能体名称不能为空") }
    let ql = q.lowercased()
    _ = ensureSidebarVisible(axApp)
    guard let mw0 = getMainWindow(axApp) else { return (false, nil, "未找到 Gemini 主窗口") }
    guard let gemsBtn = findSidebarButtonByLabels(mw0, labels: ["智能体", "gems", "gem"]) else {
        return (false, nil, "未在侧边栏找到「智能体 / Gems」入口按钮")
    }
    _ = axPress(gemsBtn)
    usleep(350_000)

    var candidates: [(info: GemInfo, element: AXUIElement)] = []
    _ = waitUntil(timeoutSec: 2.0, intervalMs: 100) {
        guard let w = getMainWindow(axApp) else { return false }
        let scanned = scanGemsInContent(w)
        if !scanned.isEmpty {
            candidates = scanned
            return true
        }
        return false
    }

    let exact = candidates.first {
        $0.info.title.lowercased() == ql || $0.info.id.lowercased() == ql
    }
    let partial = candidates.first {
        $0.info.title.lowercased().contains(ql) ||
        $0.info.description.lowercased().contains(ql) ||
        $0.info.id.lowercased().contains(ql)
    }
    guard let pick = exact ?? partial else {
        return (false, nil, "在智能体(Gems)视图中未找到匹配「\(q)」的智能体")
    }
    _ = axPress(pick.element)
    let ready = waitUntil(timeoutSec: kModeSwitchTimeoutSec, intervalMs: 80) {
        guard let w = getMainWindow(axApp) else { return false }
        return findComposerTextArea(w) != nil
    }
    if !ready {
        return (false, pick.info.title, "点击智能体「\(pick.info.title)」后未找到对话输入框")
    }
    return (true, pick.info.title, nil)
}

func extractConversationReplyText(_ mw: AXUIElement) -> String {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 20 : 16
    let composer = findComposerTextArea(mw)

    // 优先在主对话滚动区按子块分组提取最后一条有意义的消息块；若结构扁平则回退到全正文非侧栏文本过滤
    if let scrollArea = axFind(root, maxDepth: 10, pred: { axString($0, kAXRoleAttribute) == "AXScrollArea" }) {
        let topChildren = axChildren(scrollArea).filter {
            let r = axString($0, kAXRoleAttribute)
            return r != "AXScrollBar" && r != "AXOutline"
        }
        var turnTexts: [String] = []
        for child in topChildren {
            var blocks: [String] = []
            func walkTurn(_ el: AXUIElement, depth: Int) {
                if let comp = composer, CFEqual(el, comp) { return }
                let role = axString(el, kAXRoleAttribute)
                if role == "AXOutline" || role == "AXMenu" || role == "AXScrollBar" || role == "AXButton" { return }
                if role == "AXStaticText" || role == "AXHeading" {
                    let v = axString(el, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
                    let d = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
                    let t = axString(el, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
                    let pick = !v.isEmpty ? v : (!d.isEmpty ? d : t)
                    if !pick.isEmpty { blocks.append(pick) }
                }
                if depth >= depthLimit { return }
                for c in axChildren(el) {
                    walkTurn(c, depth: depth + 1)
                }
            }
            walkTurn(child, depth: 0)
            let joined = extractLatestReplyText(from: blocks)
            if !joined.isEmpty {
                turnTexts.append(joined)
            }
        }
        if let lastTurn = turnTexts.last, !lastTurn.isEmpty {
            return lastTurn
        }
    }

    var fallbackBlocks: [String] = []
    collectNonSidebarTexts(root, maxDepth: depthLimit, out: &fallbackBlocks)
    return extractLatestReplyText(from: fallbackBlocks)
}

func scanLibraryItemsInContent(_ mw: AXUIElement, kind: String) -> [LibraryItemInfo] {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    var rawItems: [LibraryItemInfo] = []
    var seen = Set<String>()

    func walk(_ el: AXUIElement, depth: Int) {
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" || role == "AXMenu" || role == "AXScrollBar" { return }
        if role == "AXButton" || role == "AXGroup" || role == "AXImage" {
            let id = axString(el, "AXIdentifier")
            let desc = axString(el, kAXDescriptionAttribute)
            let title = axString(el, kAXTitleAttribute)
            let help = axString(el, kAXHelpAttribute)
            if let itemKind = classifyLibraryItemKind(role: role, id: id, desc: desc, title: title, help: help) {
                let displayTitle = !title.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                    ? title.trimmingCharacters(in: .whitespacesAndNewlines)
                    : (!desc.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                        ? desc.trimmingCharacters(in: .whitespacesAndNewlines)
                        : (!help.trimmingCharacters(in: .whitespacesAndNewlines).isEmpty
                            ? help.trimmingCharacters(in: .whitespacesAndNewlines)
                            : itemKind))
                let cleanHelp = help.trimmingCharacters(in: .whitespacesAndNewlines)
                let key = "\(itemKind)|\(displayTitle)|\(cleanHelp)"
                if !seen.contains(key) {
                    seen.insert(key)
                    rawItems.append(LibraryItemInfo(kind: itemKind, title: displayTitle, help: cleanHelp, index: rawItems.count))
                }
                if role == "AXButton" || role == "AXImage" {
                    return
                }
            }
        }
        if depth >= depthLimit { return }
        for c in axChildren(el) {
            walk(c, depth: depth + 1)
        }
    }
    walk(root, depth: 0)
    return filterLibraryItems(rawItems, kind: kind)
}

func scanScheduledItemsInContent(_ mw: AXUIElement) -> [ScheduledItemInfo] {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    let statusWords = ["已启用", "已暂停", "启用", "暂停", "进行中", "已完成", "active", "enabled", "paused", "scheduled", "completed"]
    var items: [ScheduledItemInfo] = []
    var seen = Set<String>()

    func extractStatus(from texts: [String]) -> String {
        for t in texts {
            let tl = t.lowercased()
            if statusWords.contains(where: { tl == $0 || tl.contains($0) }) {
                return t
            }
        }
        return ""
    }

    // 优先扫描内容区内的行/卡片容器
    var rowNodes: [AXUIElement] = []
    axFindAll(root, maxDepth: depthLimit, pred: { el in
        let r = axString(el, kAXRoleAttribute)
        return r == "AXRow" || r == "AXCell" || r == "AXButton"
    }, out: &rowNodes)

    for node in rowNodes {
        var texts: [String] = []
        let nd = axString(node, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
        let nt = axString(node, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
        if !nt.isEmpty { texts.append(nt) }
        if !nd.isEmpty && nd != nt { texts.append(nd) }
        var statics: [AXUIElement] = []
        axFindAll(node, maxDepth: 5, pred: { axString($0, kAXRoleAttribute) == "AXStaticText" }, out: &statics)
        for st in statics {
            let v = axString(st, kAXValueAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            if !v.isEmpty && !texts.contains(v) { texts.append(v) }
        }
        guard let title = texts.first, !title.isEmpty else { continue }
        let titleL = title.lowercased()
        if ["已排定", "scheduled", "返回", "back", "新建", "new", "添加", "add", "关闭", "close"].contains(titleL) {
            continue
        }
        let status = extractStatus(from: Array(texts.dropFirst()))
        let detailParts = texts.dropFirst().filter { $0 != status }
        let detail = detailParts.joined(separator: " | ")
        let key = "\(title)|\(detail)".lowercased()
        if !seen.contains(key) {
            seen.insert(key)
            items.append(ScheduledItemInfo(title: title, detail: detail, status: status))
        }
    }

    if items.isEmpty {
        var fallbackTexts: [String] = []
        collectNonSidebarTexts(root, maxDepth: depthLimit, out: &fallbackTexts)
        let filtered = fallbackTexts.map { $0.trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty && $0 != "已排定" && $0.lowercased() != "scheduled" }
        for t in filtered {
            let key = t.lowercased()
            if !seen.contains(key) {
                seen.insert(key)
                items.append(ScheduledItemInfo(title: t, detail: "", status: ""))
            }
        }
    }
    return items
}

func snapshotMediaFilesInDirectory(_ dirPath: String) -> [String: TimeInterval] {
    let fm = FileManager.default
    guard let entries = try? fm.contentsOfDirectory(atPath: dirPath) else { return [:] }
    var snap: [String: TimeInterval] = [:]
    for name in entries where isSupportedMediaFilename(name) {
        let full = (dirPath as NSString).appendingPathComponent(name)
        if let attrs = try? fm.attributesOfItem(atPath: full),
           let mdate = attrs[.modificationDate] as? Date {
            snap[name] = mdate.timeIntervalSince1970
        } else {
            snap[name] = 0
        }
    }
    return snap
}

func copyDownloadedMediaFiles(newFileNames: [String], downloadsDir: String, outDir: String) -> [String] {
    let fm = FileManager.default
    let downloadsCanon = canonicalPath(downloadsDir)
    let outDirCanon = canonicalPath(outDir)
    var copiedPaths: [String] = []
    for name in newFileNames {
        let src = canonicalPath((downloadsCanon as NSString).appendingPathComponent(name))
        var dst = canonicalPath((outDirCanon as NSString).appendingPathComponent(name))
        if src == dst {
            copiedPaths.append(src)
            continue
        }
        if fm.fileExists(atPath: dst) {
            try? fm.removeItem(atPath: dst)
        }
        if (try? fm.copyItem(atPath: src, toPath: dst)) != nil {
            copiedPaths.append(dst)
        } else {
            let altName = "\(Int(Date().timeIntervalSince1970))_\(name)"
            dst = canonicalPath((outDirCanon as NSString).appendingPathComponent(altName))
            if src == dst {
                copiedPaths.append(src)
                continue
            }
            if (try? fm.copyItem(atPath: src, toPath: dst)) != nil {
                copiedPaths.append(dst)
            }
        }
    }
    return copiedPaths
}

func isDownloadTriggerButton(id: String, title: String, desc: String, help: String, inContextMenu: Bool = false) -> Bool {
    let idL = id.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let titleL = title.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let descL = desc.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let helpL = help.trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
    let values = [idL, titleL, descL, helpL]

    let blocked = [
        "google", "docs", "drive", "keep", "gmail", "云端硬盘", "文档",
        "草稿", "draft", "设置", "settings", "更改", "changes",
        "复制", "copy", "分享", "share", "代码", "code", "提示", "prompt",
    ]
    for v in values where !v.isEmpty {
        if blocked.contains(where: { v.contains($0) }) { return false }
    }

    let exactLabels: Set<String> = Set([
        "下载", "download",
        "下载图片", "下载视频", "下载音频", "下载原图", "下载完整尺寸", "下载媒体",
        "download image", "download video", "download audio", "download full size", "download media",
        "保存图片", "保存视频", "保存音频", "存储图像", "将图像存储到“下载”",
        "save image", "save video", "save audio", "save image as...", "save video as...", "save to downloads",
    ])
    if exactLabels.contains(titleL) || exactLabels.contains(descL) || exactLabels.contains(helpL) {
        return true
    }
    if inContextMenu && (titleL == "保存" || descL == "保存" || titleL == "save" || descL == "save") {
        return true
    }
    if idL.contains("download") {
        return true
    }
    let mediaPrefixes = [
        "下载图片", "下载视频", "下载音频", "下载原图", "下载完整尺寸",
        "download image", "download video", "download audio", "download full",
        "保存图片", "保存视频", "保存音频", "save image", "save video", "save audio",
    ]
    for v in [titleL, descL, helpL] where !v.isEmpty {
        if mediaPrefixes.contains(where: { v.hasPrefix($0) }) {
            return true
        }
    }
    return false
}

func triggerMediaDownloadsInContent(_ axApp: AXUIElement, _ mw: AXUIElement) -> Int {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    var triggered = 0

    // 1. 直接查找内容区中的媒体下载按钮（严格排除「保存到 Google 文档」等非媒体按钮）
    var dlButtons: [AXUIElement] = []
    axFindAll(root, maxDepth: depthLimit, pred: { el in
        guard axString(el, kAXRoleAttribute) == "AXButton",
              axBool(el, kAXEnabledAttribute) != false else { return false }
        return isDownloadTriggerButton(
            id: axString(el, "AXIdentifier"),
            title: axString(el, kAXTitleAttribute),
            desc: axString(el, kAXDescriptionAttribute),
            help: axString(el, kAXHelpAttribute),
            inContextMenu: false
        )
    }, out: &dlButtons)

    for btn in dlButtons {
        if axPress(btn) == .success {
            triggered += 1
            usleep(200_000)
        }
    }
    if triggered > 0 { return triggered }

    // 2. 若无直接下载按钮，尝试对媒体卡片/图片元素触发 AXShowMenu 查找下载菜单项
    var mediaNodes: [AXUIElement] = []
    axFindAll(root, maxDepth: depthLimit, pred: { el in
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" || role == "AXMenu" || role == "AXScrollBar" { return false }
        let desc = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let help = axString(el, kAXHelpAttribute).trimmingCharacters(in: .whitespacesAndNewlines).lowercased()
        let isMediaDesc = desc == "图片" || desc == "视频" || desc == "音频" ||
            desc == "image" || desc == "video" || desc == "audio" ||
            help.contains("图片") || help.contains("视频") || help.contains("image") || help.contains("video")
        if role == "AXImage" || (role == "AXButton" && isMediaDesc) || (role == "AXGroup" && isMediaDesc) {
            return axActions(el).contains("AXShowMenu")
        }
        return false
    }, out: &mediaNodes)

    for node in mediaNodes.prefix(8) {
        if AXUIElementPerformAction(node, "AXShowMenu" as CFString) != .success { continue }
        usleep(180_000)
        var menus: [AXUIElement] = []
        if let w = getMainWindow(axApp) {
            axFindAll(w, maxDepth: 16, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
        }
        var clickedItem = false
        for menu in menus {
            var mItems: [AXUIElement] = []
            axFindAll(menu, maxDepth: 6, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &mItems)
            if let hit = mItems.first(where: {
                isDownloadTriggerButton(
                    id: axString($0, "AXIdentifier"),
                    title: axString($0, kAXTitleAttribute),
                    desc: axString($0, kAXDescriptionAttribute),
                    help: axString($0, kAXHelpAttribute),
                    inContextMenu: true
                )
            }) {
                if axPress(hit) == .success {
                    triggered += 1
                    clickedItem = true
                    usleep(200_000)
                }
                break
            } else {
                axCancel(menu)
            }
        }
        if !clickedItem {
            dismissStaleDialogs(axApp)
        }
    }
    return triggered
}

func restoreViewAfterReadOnlyScan(_ axApp: AXUIElement, origConvId: String?, scrollBefore: Double?, didScroll: Bool) {
    // 若用户正在前台活跃操作 Gemini.app，不强行切走其当前视图
    if isUserActivelyUsingGeminiForeground(idleThresholdSec: 3.0) {
        return
    }
    var scrolledDuringRestore = didScroll
    if let origId = origConvId, !origId.isEmpty, let wNow = getMainWindow(axApp) {
        var origBtn: AXUIElement? = findSidebarConversationById(wNow, convId: origId)?.element
        if origBtn == nil {
            let found = findSidebarConversationWithScroll(axApp, convId: origId)
            origBtn = found.item?.element
            if found.scrolled { scrolledDuringRestore = true }
        }
        if let btn = origBtn {
            _ = axPress(btn)
            _ = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
                guard let w = getMainWindow(axApp),
                      let cur = findSidebarConversationById(w, convId: origId) else { return false }
                let st = isElementOrRowSelected(cur.element)
                return st.btnSelected || st.btnValueSelected || st.parentRowSelected
            }
        }
    }
    _ = restoreSidebarScrollPosition(axApp, scrollBefore: scrollBefore, didScroll: scrolledDuringRestore)
}

func findAttachButton(_ mw: AXUIElement) -> AXUIElement? {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    let pred: (AXUIElement) -> Bool = { el in
        guard axString(el, kAXRoleAttribute) == "AXButton" else { return false }
        let d = axString(el, kAXDescriptionAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
        let h = axString(el, kAXHelpAttribute).lowercased()
        return d == "附加" || d.lowercased() == "attach" || h.contains("⌘u") || h.contains("添加文件和工具") || h.contains("add files and tools")
    }
    if let hit = axFind(root, maxDepth: depthLimit, pred: pred) {
        return hit
    }
    if root !== mw {
        return axFind(mw, maxDepth: 18, pred: pred)
    }
    return nil
}

func withBackgroundAttachMenu<T>(
    _ axApp: AXUIElement,
    _ handler: (AXUIElement, [AXUIElement]) -> (result: T, keepOpen: Bool)
) -> (ok: Bool, value: T?, error: String?) {
    guard let mw = getMainWindow(axApp) else {
        return (false, nil, "未找到 Gemini 主窗口")
    }
    guard let attachBtn = findAttachButton(mw) else {
        return (false, nil, "未在输入区找到「附加 (⌘U)」按钮")
    }

    let sem = DispatchSemaphore(value: 0)
    DispatchQueue.global(qos: .userInteractive).async {
        AXUIElementSetMessagingTimeout(attachBtn, 2.5)
        _ = AXUIElementPerformAction(attachBtn, kAXPressAction as CFString)
        sem.signal()
    }

    var foundMenu: AXUIElement? = nil
    var items: [AXUIElement] = []
    let appeared = waitUntil(timeoutSec: kAttachMenuAppearTimeoutSec, intervalMs: kMenuPollIntervalMs) {
        var menus: [AXUIElement] = []
        if let w = getMainWindow(axApp) {
            axFindAll(w, maxDepth: 16, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }, out: &menus)
        }
        for ch in axChildren(axApp) {
            if axString(ch, kAXRoleAttribute) == "AXMenu" {
                menus.append(ch)
            }
        }
        for m in menus {
            var curItems: [AXUIElement] = []
            axFindAll(m, maxDepth: 6, pred: { axString($0, kAXRoleAttribute) == "AXMenuItem" }, out: &curItems)
            let nonEmpty = curItems.filter { !axString($0, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines).isEmpty }
            if !nonEmpty.isEmpty {
                foundMenu = m
                items = nonEmpty
                return true
            }
        }
        return false
    }

    guard appeared, let menu = foundMenu else {
        if let w = getMainWindow(axApp),
           let staleMenu = axFind(w, maxDepth: 16, pred: { axString($0, kAXRoleAttribute) == "AXMenu" }) {
            axCancel(staleMenu)
        }
        _ = sem.wait(timeout: .now() + kMenuCloseWaitSec)
        return (false, nil, "点击「附加」按钮后未出现工具菜单(AXMenu)")
    }

    let (val, keepOpen) = handler(menu, items)
    if !keepOpen {
        axCancel(menu)
    }
    _ = sem.wait(timeout: .now() + kMenuCloseWaitSec)
    return (true, val, nil)
}

func isSystemPickerAttachItem(_ title: String) -> Bool {
    let t = title.trimmingCharacters(in: .whitespacesAndNewlines)
    let tl = t.lowercased()
    let blocked = Set(["文件", "相册", "相机", "file", "files", "upload files", "photos", "photo library", "camera"])
    return blocked.contains(t) || blocked.contains(tl)
}

func attachToolCandidateLabels(_ rawTool: String) -> [String] {
    let t = rawTool.trimmingCharacters(in: .whitespacesAndNewlines)
    let tl = t.lowercased()
    switch tl {
    case "remote_browser", "remote-browser", "browser", "远程浏览器":
        return ["远程浏览器", "remote browser"]
    case "maps", "map", "google_maps", "地图":
        return ["地图", "maps", "google maps"]
    case "drive", "gdrive", "google_drive", "云端硬盘":
        return ["云端硬盘", "google drive", "drive"]
    case "notebooks", "notebook", "笔记本":
        return ["笔记本", "notebooks", "notebook"]
    case "deep_research", "deep-research", "research", "深度研究":
        return ["深度研究", "deep research"]
    case "canvas", "画布":
        return ["画布", "canvas"]
    case "image", "imagen", "nano_banana", "图片", "生成图片":
        return ["生成图片", "图片", "create image", "image", "imagen"]
    case "video", "veo", "视频", "生成视频":
        return ["生成视频", "视频", "create video", "video", "veo"]
    case "music", "lyria", "创作音乐", "音乐":
        return ["创作音乐", "create music", "music"]
    case "guided_learning", "guided-learning", "learning", "学习辅导":
        return ["学习辅导", "guided learning"]
    default:
        return t.isEmpty ? [] : [t, tl]
    }
}

func selectAttachToolIfAvailable(_ axApp: AXUIElement, toolName: String) -> Bool {
    let trimmed = toolName.trimmingCharacters(in: .whitespacesAndNewlines)
    if trimmed.isEmpty { return false }
    let candidates = attachToolCandidateLabels(trimmed).map { $0.lowercased() }
    if candidates.isEmpty { return false }
    let res = withBackgroundAttachMenu(axApp) { menu, items -> (Bool, Bool) in
        for it in items {
            let title = axString(it, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines)
            if title.isEmpty || isSystemPickerAttachItem(title) { continue }
            let tl = title.lowercased()
            if candidates.contains(where: { tl == $0 || tl.contains($0) }) {
                let err = axPress(it)
                return (err == .success, err == .success)
            }
        }
        axCancel(menu)
        return (false, false)
    }
    return res.ok && (res.value ?? false)
}

/// 识别 Gemini.app 配额/速率限制提示（带长度上限与精确短语过滤，避免把代码/长对话正文误判为限流）。
func detectRateLimitNotice(_ rawText: String) -> String? {
    let trimmed = rawText.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty, trimmed.count <= kRateLimitMaxNoticeLength else { return nil }
    let lower = trimmed.lowercased()

    let zhPhrases = [
        "已达到使用上限",
        "已达使用上限",
        "已达到此模型的使用上限",
        "达到使用上限",
        "已达到上限",
        "配额已用完",
        "超出配额",
        "达到配额上限",
        "请求过于频繁",
        "次数已达上限",
        "模型暂时不可用",
        "上限将于",
        "配额将于",
        "触发速率限制",
    ]
    for p in zhPhrases {
        if trimmed.contains(p) {
            return String(trimmed.prefix(160))
        }
    }

    let enPhrases = [
        "reached your limit",
        "reached the limit",
        "usage limit reached",
        "rate limit exceeded",
        "too many requests",
        "quota exceeded",
        "limit resets",
        "model is currently unavailable",
        "temporarily unavailable",
        "out of capacity",
    ]
    for p in enPhrases {
        if lower.contains(p) {
            return String(trimmed.prefix(160))
        }
    }
    if (lower.contains("you've reached your") || lower.contains("you’ve reached your")) &&
       (lower.contains("limit") || lower.contains("quota")) {
        return String(trimmed.prefix(160))
    }
    if lower.contains("high demand") && lower.contains("try again") {
        return String(trimmed.prefix(160))
    }
    return nil
}

/// 扫描当前内容区短提示控件（跳过 AXOutline 与长对话 AXTextArea），检测 Gemini 配额/限流横幅。
func detectRateLimitInContent(_ mw: AXUIElement) -> String? {
    let root = findContentContainer(mw) ?? mw
    let depthLimit = (root === mw) ? 18 : 14
    func walk(_ el: AXUIElement, depth: Int) -> String? {
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" || role == "AXTextArea" || role == "AXMenu" || role == "AXScrollBar" {
            return nil
        }
        if role == "AXStaticText" || role == "AXHeading" {
            for attr in [kAXValueAttribute, kAXDescriptionAttribute, kAXTitleAttribute] {
                if let hit = detectRateLimitNotice(axString(el, attr)) {
                    return hit
                }
            }
        } else if role == "AXGroup" {
            if let hit = detectRateLimitNotice(axString(el, kAXDescriptionAttribute)) {
                return hit
            }
        }
        if depth >= depthLimit { return nil }
        for c in axChildren(el) {
            if let hit = walk(c, depth: depth + 1) {
                return hit
            }
        }
        return nil
    }
    return walk(root, depth: 0)
}

/// 检测 Gemini.app 15 个同时运行任务硬上限提示文案（中英文）。
func detectTaskLimitNotice(_ rawText: String) -> String? {
    let trimmed = rawText.trimmingCharacters(in: .whitespacesAndNewlines)
    guard !trimmed.isEmpty, trimmed.count <= kRateLimitMaxNoticeLength else { return nil }
    let zhPhrases = [
        "当前正在运行的任务过多",
        "上限：15",
        "上限:15",
        "上限: 15",
        "请等待部分任务完成后再启动新任务",
    ]
    for p in zhPhrases {
        if trimmed.contains(p) {
            return String(trimmed.prefix(160))
        }
    }
    let lower = trimmed.lowercased()
    let enPhrases = [
        "too many running tasks",
        "limit: 15",
        "limit:15",
        "maximum number of running tasks",
    ]
    for p in enPhrases {
        if lower.contains(p) {
            return String(trimmed.prefix(160))
        }
    }
    return nil
}

/// 扫描主窗口短提示/横幅/弹窗控件（跳过 AXOutline 与长对话 AXTextArea），检测 15 任务并发上限提示。
func detectTaskLimitInContent(_ mw: AXUIElement) -> String? {
    func walk(_ el: AXUIElement, depth: Int) -> String? {
        let role = axString(el, kAXRoleAttribute)
        if role == "AXOutline" || role == "AXTextArea" || role == "AXMenu" || role == "AXScrollBar" {
            return nil
        }
        if role == "AXStaticText" || role == "AXHeading" {
            for attr in [kAXValueAttribute, kAXDescriptionAttribute, kAXTitleAttribute] {
                if let hit = detectTaskLimitNotice(axString(el, attr)) {
                    return hit
                }
            }
        } else if role == "AXGroup" || role == "AXSheet" || role == "AXDialog" {
            for attr in [kAXDescriptionAttribute, kAXTitleAttribute] {
                if let hit = detectTaskLimitNotice(axString(el, attr)) {
                    return hit
                }
            }
        }
        if depth >= 18 { return nil }
        for c in axChildren(el) {
            if let hit = walk(c, depth: depth + 1) {
                return hit
            }
        }
        return nil
    }
    return walk(mw, depth: 0)
}

// 未验证: maxDepth 20 沿用本文件其他 AX 遍历的深度,12-11 起看复用对话认错/漏认再调

func handleCmdMediaAndFeatures(cmd: String, args: [String]) {
    if cmd == "read-model" {
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法读取模型档位", model_readable: false))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        if case .failed(let failure) = getMainWindowWithSafeWakeDetailed(axApp) {
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法读取模型档位", context: failure),
                model_readable: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        if let name = readCurrentModelName(axApp) {
            emitAndExit(JSONResult(ok: true, code: 0, message: "读取到模型档位控件", model_tier: name, model_readable: true))
        }
        emitAndExit(JSONResult(ok: true, code: 0, message: "AX 树未暴露模型/思考档位控件，读不到", model_readable: false))
    }

    if cmd == "list-models" {
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行，无法列举模型", model_readable: false))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        if case .failed(let failure) = getMainWindowWithSafeWakeDetailed(axApp) {
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法列举模型", context: failure),
                model_readable: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        let startModel = readCurrentModelName(axApp) ?? ""
        guard !startModel.isEmpty else {
            emitAndExit(JSONResult(ok: true, code: 0, message: "AX 树未暴露模型/思考档位控件，读不到", model_readable: false, available_models: []))
        }
        guard let nextItem = findNextModelMenuItem(axApp) else {
            emitAndExit(JSONResult(ok: true, code: 0, message: "未找到下一个模型菜单项，仅返回当前模型", model_tier: startModel, model_readable: true, available_models: [startModel]))
        }
        var seen: [String] = [startModel]
        var cur = startModel
        for _ in 0..<10 {
            let nxt = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
            cur = nxt
            if !nxt.isEmpty && !seen.contains(nxt) {
                seen.append(nxt)
            }
            if nxt.isEmpty || nxt == startModel {
                break
            }
        }
        for _ in 0..<10 where !startModel.isEmpty && cur != startModel {
            cur = pressNextModelAndWait(axApp, nextItem: nextItem, prevModel: cur)
        }
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "已列举当前可切换模型并恢复原模型",
            model_tier: cur.isEmpty ? startModel : cur,
            model_readable: true,
            available_models: seen
        ))
    }

    if cmd == "list-notebooks" {
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "Gemini.app 未运行",
                gemini_running: false,
                notebooks: []
            ))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let entrySnap = readScreenLockSleepSnapshot()
        if entrySnap.isPasswordRequiredFailSafe {
            let failure = snapshotFailureContext(entrySnap)
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法列举笔记本", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                notebooks: []
            ))
        }
        let t0 = CFAbsoluteTimeGetCurrent()
        guard let mw = getMainWindow(axApp) else {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法列举笔记本", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                notebooks: []
            ))
        }
        let res = listSidebarNotebooks(mw)
        let scanMs = round((CFAbsoluteTimeGetCurrent() - t0) * 10000.0) / 10.0
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "已只读扫描侧边栏笔记本（共 \(res.notebooks.count) 个）",
            gemini_running: true,
            step_timings_ms: ["sidebar_scan_ms": scanMs],
            notebooks: res.notebooks,
            notebooks_expanded: res.expanded
        ))
    }

    if cmd == "list-tools" {
        let skipMenuProbe = args.contains("--no-menu-probe")
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "Gemini.app 未运行",
                gemini_running: false,
                attach_menu_items: [],
                sidebar_features: [],
                supported_modes: kSupportedModesList,
                attach_via_ui_supported: false
            ))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let entrySnap = readScreenLockSleepSnapshot()
        if entrySnap.isPasswordRequiredFailSafe {
            let failure = snapshotFailureContext(entrySnap)
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法探测工具列表", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        guard let mw = getMainWindow(axApp) else {
            let failure = snapshotFailureContext()
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法探测工具列表", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue
            ))
        }
        let features = listSidebarFeatures(mw)
        let curModel = readCurrentModelName(axApp) ?? ""
        var attachItems: [String] = []
        let canProbeMenu = !skipMenuProbe && !app.isHidden && axBool(mw, kAXMinimizedAttribute) != true
        if canProbeMenu {
            let snap = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw)
            let probe = withBackgroundAttachMenu(axApp) { menu, items -> ([String], Bool) in
                let titles = items.map { axString($0, kAXTitleAttribute).trimmingCharacters(in: .whitespacesAndNewlines) }.filter { !$0.isEmpty }
                axCancel(menu)
                return (titles, false)
            }
            if probe.ok, let vals = probe.value {
                attachItems = vals
            }
            if let prev = snap.prevNonGeminiApp,
               NSWorkspace.shared.frontmostApplication?.bundleIdentifier == kGeminiBundleID {
                _ = restorePreviousNonGeminiApp(prev, geminiPID: app.processIdentifier)
            }
        }
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "已探测 Gemini.app 可用工具与模式",
            gemini_running: true,
            model_tier: curModel.isEmpty ? nil : curModel,
            model_readable: !curModel.isEmpty,
            attach_menu_items: attachItems,
            sidebar_features: features,
            supported_modes: kSupportedModesList,
            attach_via_ui_supported: false
        ))
    }

    if cmd == "read-conv-reply" {
        var convId = ""
        var i = 1
        while i < args.count {
            if args[i] == "--conv-id", i + 1 < args.count {
                convId = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
                i += 2
            } else {
                i += 1
            }
        }
        if convId.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "read-conv-reply 需要 --conv-id 参数"))
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行", gemini_running: false, conv_id: convId, conv_found: false))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw0: AXUIElement
        switch getMainWindowWithSafeWakeDetailed(axApp) {
        case .window(let win):
            mw0 = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法提取会话回复", context: failure),
                gemini_running: true,
                conv_id: convId,
                conv_found: false,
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
        guard ensureSidebarVisible(axApp), let mw1 = getMainWindow(axApp) else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "未能展开 Gemini 侧边栏", gemini_running: true, conv_id: convId, conv_found: false))
        }
        let origSelectedId = findCurrentlySelectedConversationId(mw1)
        let search = findSidebarConversationWithScroll(axApp, convId: convId)
        guard let foundItem = search.item else {
            restoreViewAfterReadOnlyScan(axApp, origConvId: nil, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
            emitAndExit(JSONResult(ok: false, code: 13, error: "侧边栏未找到会话 \(convId)", gemini_running: true, conv_id: convId, conv_found: false))
        }
        let sel0 = isElementOrRowSelected(foundItem.element)
        let alreadySel = sel0.btnSelected || sel0.btnValueSelected || sel0.parentRowSelected
        if !alreadySel {
            _ = axPress(foundItem.element)
            _ = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
                guard let w = getMainWindow(axApp),
                      let cur = findSidebarConversationById(w, convId: convId) else { return false }
                let st = isElementOrRowSelected(cur.element)
                return st.btnSelected || st.btnValueSelected || st.parentRowSelected
            }
            usleep(180_000)
        }
        let replyText = getMainWindow(axApp).map { extractConversationReplyText($0) } ?? ""
        if !alreadySel {
            restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        } else {
            _ = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        }
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: replyText.isEmpty ? "已读取会话（未提取到回复正文）" : "已提取会话最新助手回复",
            gemini_running: true,
            conv_id: convId,
            conv_found: true,
            reply_text: replyText
        ))
    }

    if cmd == "list-gems" {
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: true, code: 0, message: "Gemini.app 未运行", gemini_running: false, gems: []))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw0: AXUIElement
        switch getMainWindowWithSafeWakeDetailed(axApp) {
        case .window(let win):
            mw0 = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法列举智能体", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                gems: []
            ))
        }
        let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
        registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
        defer { _ = runPendingDesktopRestoreIfNeeded() }
        _ = ensureSidebarVisible(axApp)
        guard let mw1 = getMainWindow(axApp) else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "未能读取 Gemini 主窗口", gemini_running: true, gems: []))
        }
        let origSelectedId = findCurrentlySelectedConversationId(mw1)
        let scrollBefore = readSidebarScrollPos(mw1)
        guard let gemsBtn = findSidebarButtonByLabels(mw1, labels: ["智能体", "gems", "gem"]) else {
            emitAndExit(JSONResult(ok: false, code: 12, error: "未在侧边栏找到「智能体 / Gems」按钮", gemini_running: true, gems: []))
        }
        _ = axPress(gemsBtn)
        usleep(350_000)
        var scanned: [(info: GemInfo, element: AXUIElement)] = []
        _ = waitUntil(timeoutSec: 1.5, intervalMs: 100) {
            guard let w = getMainWindow(axApp) else { return false }
            scanned = scanGemsInContent(w)
            return !scanned.isEmpty
        }
        let gemList = scanned.map { $0.info }
        restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: scrollBefore, didScroll: scrollBefore != nil)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "已扫描可用智能体（共 \(gemList.count) 个）",
            gemini_running: true,
            gems: gemList
        ))
    }

    if cmd == "list-library" {
        var kindArg = "all"
        var i = 1
        while i < args.count {
            if args[i] == "--kind", i + 1 < args.count {
                kindArg = args[i + 1]
                i += 2
            } else {
                i += 1
            }
        }
        guard let validKind = parseLibraryKind(kindArg) else {
            emitAndExit(JSONResult(ok: false, code: 2, error: "list-library 不支持的 --kind 参数：\(kindArg)（支持 all|doc|image|video）"))
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: true, code: 0, message: "Gemini.app 未运行", gemini_running: false, library_items: []))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw0: AXUIElement
        switch getMainWindowWithSafeWakeDetailed(axApp) {
        case .window(let win):
            mw0 = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法扫描库内容", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                library_items: []
            ))
        }
        let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
        registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
        defer { _ = runPendingDesktopRestoreIfNeeded() }
        _ = ensureSidebarVisible(axApp)
        guard let mw1 = getMainWindow(axApp) else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "未能读取 Gemini 主窗口", gemini_running: true, library_items: []))
        }
        let origSelectedId = findCurrentlySelectedConversationId(mw1)
        let scrollBefore = readSidebarScrollPos(mw1)
        guard let libBtn = findSidebarButtonByLabels(mw1, labels: ["库", "library"]) else {
            emitAndExit(JSONResult(ok: false, code: 12, error: "未在侧边栏找到「库 / Library」按钮", gemini_running: true, library_items: []))
        }
        _ = axPress(libBtn)
        usleep(350_000)
        var items: [LibraryItemInfo] = []
        _ = waitUntil(timeoutSec: 1.5, intervalMs: 100) {
            guard let w = getMainWindow(axApp) else { return false }
            items = scanLibraryItemsInContent(w, kind: validKind)
            return !items.isEmpty
        }
        restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: scrollBefore, didScroll: scrollBefore != nil)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "已扫描库内容（kind=\(validKind)，共 \(items.count) 项）",
            gemini_running: true,
            library_items: items
        ))
    }

    if cmd == "list-scheduled" {
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: true, code: 0, message: "Gemini.app 未运行", gemini_running: false, scheduled_items: []))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw0: AXUIElement
        switch getMainWindowWithSafeWakeDetailed(axApp) {
        case .window(let win):
            mw0 = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法扫描已排定任务", context: failure),
                gemini_running: true,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                scheduled_items: []
            ))
        }
        let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
        registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
        defer { _ = runPendingDesktopRestoreIfNeeded() }
        _ = ensureSidebarVisible(axApp)
        guard let mw1 = getMainWindow(axApp) else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "未能读取 Gemini 主窗口", gemini_running: true, scheduled_items: []))
        }
        let origSelectedId = findCurrentlySelectedConversationId(mw1)
        let scrollBefore = readSidebarScrollPos(mw1)
        guard let schedBtn = findSidebarButtonByLabels(mw1, labels: ["已排定", "scheduled", "scheduled actions"]) else {
            emitAndExit(JSONResult(ok: false, code: 12, error: "未在侧边栏找到「已排定 / Scheduled」按钮", gemini_running: true, scheduled_items: []))
        }
        _ = axPress(schedBtn)
        usleep(350_000)
        var items: [ScheduledItemInfo] = []
        _ = waitUntil(timeoutSec: 1.5, intervalMs: 100) {
            guard let w = getMainWindow(axApp) else { return false }
            items = scanScheduledItemsInContent(w)
            return !items.isEmpty
        }
        restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: scrollBefore, didScroll: scrollBefore != nil)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "已扫描已排定任务（共 \(items.count) 项）",
            gemini_running: true,
            scheduled_items: items
        ))
    }

    if cmd == "download-conv-media" {
        var convId = ""
        var outDir = ""
        var i = 1
        while i < args.count {
            if args[i] == "--conv-id", i + 1 < args.count {
                convId = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
                i += 2
            } else if args[i] == "--out-dir", i + 1 < args.count {
                outDir = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines)
                i += 2
            } else {
                i += 1
            }
        }
        if convId.isEmpty || outDir.isEmpty {
            emitAndExit(JSONResult(ok: false, code: 2, error: "download-conv-media 需要 --conv-id 与 --out-dir 参数"))
        }
        let outDirCanon = canonicalPath(outDir)
        do {
            try FileManager.default.createDirectory(atPath: outDirCanon, withIntermediateDirectories: true)
        } catch {
            emitAndExit(JSONResult(ok: false, code: 2, error: "无法创建输出目录 \(outDirCanon)：\(error.localizedDescription)"))
        }
        guard let app = getGeminiApp() else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "Gemini.app 未运行", gemini_running: false, conv_id: convId, conv_found: false, downloaded_files: []))
        }
        let axApp = AXUIElementCreateApplication(app.processIdentifier)
        let mw0: AXUIElement
        switch getMainWindowWithSafeWakeDetailed(axApp) {
        case .window(let win):
            mw0 = win
        case .failed(let failure):
            emitAndExit(JSONResult(
                ok: false,
                code: 11,
                error: mainWindowUnavailableError("未能读取 Gemini 主窗口，无法回收会话媒体", context: failure),
                gemini_running: true,
                conv_id: convId,
                conv_found: false,
                screen_locked: failure.snapshot.screenLocked,
                display_asleep: failure.snapshot.displayAsleep,
                password_required: failure.snapshot.isPasswordRequiredFailSafe,
                keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
                grace_remaining_sec: failure.snapshot.graceRemainingSec,
                screen_saver_running: failure.snapshot.screenSaverRunning,
                window_unavailable_reason: failure.reason.rawValue,
                downloaded_files: []
            ))
        }
        let desktopSnapshot = captureDesktopSnapshot(app: app, axApp: axApp, mw: mw0)
        registerAutoDesktopRestore(snapshot: desktopSnapshot, app: app, axApp: axApp)
        defer { _ = runPendingDesktopRestoreIfNeeded() }
        guard ensureSidebarVisible(axApp), let mw1 = getMainWindow(axApp) else {
            emitAndExit(JSONResult(ok: false, code: 11, error: "未能展开 Gemini 侧边栏", gemini_running: true, conv_id: convId, conv_found: false, downloaded_files: []))
        }
        let origSelectedId = findCurrentlySelectedConversationId(mw1)
        let search = findSidebarConversationWithScroll(axApp, convId: convId)
        guard let foundItem = search.item else {
            restoreViewAfterReadOnlyScan(axApp, origConvId: nil, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
            emitAndExit(JSONResult(ok: false, code: 13, error: "侧边栏未找到会话 \(convId)", gemini_running: true, conv_id: convId, conv_found: false, downloaded_files: []))
        }
        let sel0 = isElementOrRowSelected(foundItem.element)
        let alreadySel = sel0.btnSelected || sel0.btnValueSelected || sel0.parentRowSelected
        if !alreadySel {
            _ = axPress(foundItem.element)
            _ = waitUntil(timeoutSec: kConvSwitchTimeoutSec, intervalMs: 60) {
                guard let w = getMainWindow(axApp),
                      let cur = findSidebarConversationById(w, convId: convId) else { return false }
                let st = isElementOrRowSelected(cur.element)
                return st.btnSelected || st.btnValueSelected || st.parentRowSelected
            }
            usleep(200_000)
        }

        let downloadsDir = NSHomeDirectory() + "/Downloads"
        let beforeSnap = snapshotMediaFilesInDirectory(downloadsDir)
        let triggeredCount = getMainWindow(axApp).map { triggerMediaDownloadsInContent(axApp, $0) } ?? 0

        let expectedCount = max(1, triggeredCount)
        var newFileNames: [String] = []
        if triggeredCount > 0 {
            _ = waitUntil(timeoutSec: 3.0, intervalMs: 250) {
                let afterSnap = snapshotMediaFilesInDirectory(downloadsDir)
                let added = afterSnap.compactMap { name, mtime -> String? in
                    if let oldMtime = beforeSnap[name] {
                        return mtime > oldMtime ? name : nil
                    }
                    return name
                }
                if !added.isEmpty {
                    newFileNames = added.sorted()
                    if added.count >= expectedCount {
                        return true
                    }
                }
                return false
            }
            if newFileNames.count < expectedCount {
                let afterSnap = snapshotMediaFilesInDirectory(downloadsDir)
                let finalAdded = afterSnap.compactMap { name, mtime -> String? in
                    if let oldMtime = beforeSnap[name] {
                        return mtime > oldMtime ? name : nil
                    }
                    return name
                }.sorted()
                if finalAdded.count >= newFileNames.count {
                    newFileNames = finalAdded
                }
            }
        }

        let copiedPaths = copyDownloadedMediaFiles(newFileNames: newFileNames, downloadsDir: downloadsDir, outDir: outDirCanon)

        if !alreadySel {
            restoreViewAfterReadOnlyScan(axApp, origConvId: origSelectedId, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        } else {
            _ = restoreSidebarScrollPosition(axApp, scrollBefore: search.scrollBefore, didScroll: search.scrolled)
        }
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: copiedPaths.isEmpty ? "已完成媒体回收检查（未发现新增媒体文件）" : "已回收 \(copiedPaths.count) 个媒体文件到 \(outDirCanon)",
            gemini_running: true,
            conv_id: convId,
            conv_found: true,
            downloaded_files: copiedPaths
        ))
    }

}
