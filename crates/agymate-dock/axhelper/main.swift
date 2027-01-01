import Cocoa
import ApplicationServices
import Darwin
import Foundation
import IOKit.pwr_mgt

// MARK: - Main

let args = Array(CommandLine.arguments.dropFirst())
guard let cmd = args.first else {
    emitAndExit(JSONResult(
        ok: false,
        code: 2,
        error: "用法: gemini-ax-helper <check|dump|resolve-mount|plan-desktop-restore|connect-folder|prepare-pool-slot|dispatch|dismiss-backup-prompt|conv-status|conv-status-batch|delete-conv|list-notebooks|list-tools|list-gems|list-library|list-scheduled|read-conv-reply|download-conv-media|continue-conv|stop-conv|rename-conv|read-model|list-models|self-test-full-harvest> [--dir <路径>] [--mount-dir <路径>] [--conv-id <会话ID>] [--title <标题>] [--prompt <内容>] [--wait-sec <秒>]"
    ))
}

if cmd == "self-test-full-harvest" {
    var probeMode: String? = nil
    var probeDir = ""
    var probeNotebook = ""
    var probeGem = ""
    var probeFilename: String? = nil
    var probeKind: String? = nil
    var probeUrlText: String? = nil
    var probeCopyDownloadsDir: String? = nil
    var probeCopyOutDir: String? = nil
    var probeCopyFilesCsv: String? = nil
    var i = 1
    while i < args.count {
        if args[i] == "--mode", i + 1 < args.count {
            probeMode = args[i + 1].trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); i += 2
        } else if args[i] == "--dir", i + 1 < args.count {
            probeDir = args[i + 1]; i += 2
        } else if args[i] == "--notebook", i + 1 < args.count {
            probeNotebook = args[i + 1]; i += 2
        } else if args[i] == "--gem", i + 1 < args.count {
            probeGem = args[i + 1]; i += 2
        } else if args[i] == "--filename", i + 1 < args.count {
            probeFilename = args[i + 1]; i += 2
        } else if args[i] == "--kind", i + 1 < args.count {
            probeKind = args[i + 1]; i += 2
        } else if args[i] == "--url-text", i + 1 < args.count {
            probeUrlText = args[i + 1]; i += 2
        } else if args[i] == "--copy-downloads-dir", i + 1 < args.count {
            probeCopyDownloadsDir = args[i + 1]; i += 2
        } else if args[i] == "--copy-out-dir", i + 1 < args.count {
            probeCopyOutDir = args[i + 1]; i += 2
        } else if args[i] == "--copy-files", i + 1 < args.count {
            probeCopyFilesCsv = args[i + 1]; i += 2
        } else {
            i += 1
        }
    }

    // 支持单点探针模式，便于单测精准校验边界输入
    if let m = probeMode {
        let valid = kValidDispatchModes.contains(m)
        let lightweight = isLightweightChatDispatch(requestedMode: m, targetDir: probeDir, notebook: probeNotebook, gem: probeGem)
        emitAndExit(JSONResult(
            ok: valid,
            code: valid ? 0 : 2,
            message: valid ? (lightweight ? "lightweight_chat" : "task_mode") : "invalid_mode",
            error: valid ? nil : "不支持的 mode：\(m)",
            dispatch_mode: lightweight ? "chat_new" : "task",
            supported_modes: kSupportedModesList,
            requested_mode: m
        ))
    }
    if let fn = probeFilename {
        let okMedia = isSupportedMediaFilename(fn)
        emitAndExit(JSONResult(
            ok: okMedia,
            code: okMedia ? 0 : 2,
            message: okMedia ? "media_supported" : "media_rejected",
            downloaded_files: okMedia ? [fn] : []
        ))
    }
    if let k = probeKind {
        let parsed = parseLibraryKind(k)
        let sampleItems = [
            LibraryItemInfo(kind: "doc", title: "Canvas Doc", help: "canvas", index: 0),
            LibraryItemInfo(kind: "image", title: "图片", help: "生成图片", index: 1),
            LibraryItemInfo(kind: "video", title: "视频", help: "生成视频", index: 2),
        ]
        if let validKind = parsed {
            let filtered = filterLibraryItems(sampleItems, kind: validKind)
            emitAndExit(JSONResult(
                ok: true,
                code: 0,
                message: "kind=\(validKind)",
                library_items: filtered
            ))
        }
        emitAndExit(JSONResult(
            ok: false,
            code: 2,
            error: "不支持的 library kind：\(k)"
        ))
    }
    if let ut = probeUrlText {
        let parsed = parseUrlAndTitle(ut)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: parsed.url ?? "",
            conv_title: parsed.title
        ))
    }
    if let dlDir = probeCopyDownloadsDir, let outDir = probeCopyOutDir {
        let names = (probeCopyFilesCsv ?? "")
            .split(separator: ",")
            .map { String($0).trimmingCharacters(in: .whitespacesAndNewlines) }
            .filter { !$0.isEmpty }
        let copied = copyDownloadedMediaFiles(newFileNames: names, downloadsDir: dlDir, outDir: outDir)
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "copy_probe_done",
            downloaded_files: copied
        ))
    }

    // 默认执行全量无 UI 离线自测套
    var failures: [String] = []
    for m in ["", "task", "chat", "research", "image", "video", "music"] {
        if !kValidDispatchModes.contains(m) { failures.append("missing_mode:\(m)") }
    }
    if kValidDispatchModes.contains("unknown_mode") { failures.append("accepted_unknown_mode") }
    if !isLightweightChatDispatch(requestedMode: "chat", targetDir: "", notebook: "", gem: "") {
        failures.append("chat_should_allow_empty_dir")
    }
    if !isLightweightChatDispatch(requestedMode: "music", targetDir: "", notebook: "", gem: "") {
        failures.append("music_empty_dir_should_be_lightweight")
    }
    if isLightweightChatDispatch(requestedMode: "task", targetDir: "", notebook: "", gem: "") {
        failures.append("task_should_require_dir")
    }
    if isLightweightChatDispatch(requestedMode: "image", targetDir: "/tmp/proj", notebook: "", gem: "") {
        failures.append("image_with_dir_should_stay_task")
    }
    if !isLightweightChatDispatch(requestedMode: "", targetDir: "/tmp/proj", notebook: "notebooks/nb1", gem: "") {
        failures.append("notebook_with_dir_should_route_lightweight")
    }
    if !isLightweightChatDispatch(requestedMode: "", targetDir: "/tmp/proj", notebook: "", gem: "Code Reviewer") {
        failures.append("gem_with_dir_should_route_lightweight")
    }
    if validateDispatchFlags(requestedMode: "", targetDir: "", prompt: "hi", notebook: "nb1", gem: "gem1", attachments: []).ok {
        failures.append("notebook_and_gem_should_conflict")
    }
    if validateDispatchFlags(requestedMode: "task", targetDir: "", prompt: "hi", notebook: "nb1", gem: "", attachments: []).ok {
        failures.append("task_with_notebook_should_conflict")
    }
    if !isDownloadTriggerButton(id: "", title: "下载", desc: "", help: "", inContextMenu: false) ||
       !isDownloadTriggerButton(id: "", title: "Download image", desc: "", help: "", inContextMenu: false) ||
       !isDownloadTriggerButton(id: "", title: "保存", desc: "", help: "", inContextMenu: true) {
        failures.append("download_btn_positive_failed")
    }
    if isDownloadTriggerButton(id: "", title: "保存到 Google 文档", desc: "", help: "", inContextMenu: false) ||
       isDownloadTriggerButton(id: "", title: "Save to Docs", desc: "", help: "", inContextMenu: false) ||
       isDownloadTriggerButton(id: "", title: "保存", desc: "", help: "", inContextMenu: false) ||
       isDownloadTriggerButton(id: "", title: "Save draft", desc: "", help: "", inContextMenu: false) {
        failures.append("download_btn_negative_failed")
    }

    let goodMedia = ["a.png", "b.JPG", "c.jpeg", "d.webp", "e.gif", "f.mp4", "g.MOV", "h.webm", "i.mp3", "j.wav", "k.m4a"]
    for f in goodMedia where !isSupportedMediaFilename(f) {
        failures.append("rejected_valid_media:\(f)")
    }
    let badMedia = ["", ".hidden.png", "notes.txt", "report.pdf", "pic.png.crdownload", "video.mp4.download"]
    for f in badMedia where isSupportedMediaFilename(f) {
        failures.append("accepted_invalid_media:\(f)")
    }

    if parseLibraryKind("all") != "all" || parseLibraryKind("DOC") != "doc" ||
       parseLibraryKind("image") != "image" || parseLibraryKind("video") != "video" ||
       parseLibraryKind("audio") != nil {
        failures.append("library_kind_parse_failed")
    }
    let libSample = [
        LibraryItemInfo(kind: "doc", title: "Canvas A", help: "canvas", index: 0),
        LibraryItemInfo(kind: "image", title: "图片", help: "图片 1", index: 1),
        LibraryItemInfo(kind: "video", title: "视频", help: "视频 1", index: 2),
    ]
    if filterLibraryItems(libSample, kind: "all").count != 3 ||
       filterLibraryItems(libSample, kind: "doc").count != 1 ||
       filterLibraryItems(libSample, kind: "image").count != 1 ||
       filterLibraryItems(libSample, kind: "video").count != 1 {
        failures.append("library_filter_failed")
    }
    if classifyLibraryItemKind(role: "AXButton", id: "", desc: "图片", title: "", help: "") != "image" ||
       classifyLibraryItemKind(role: "AXButton", id: "", desc: "视频", title: "", help: "") != "video" ||
       classifyLibraryItemKind(role: "AXGroup", id: "", desc: "canvas_doc", title: "", help: "") != "doc" {
        failures.append("library_classify_failed")
    }

    let parsed1 = parseUrlAndTitle("My Report - https://gemini.google.com/app/abc123")
    if parsed1.url != "https://gemini.google.com/app/abc123" || parsed1.title != "My Report" {
        failures.append("url_title_parse_failed")
    }
    let parsed2 = parseUrlAndTitle("notebooks/nb-42")
    if parsed2.url != nil || parsed2.title != "nb-42" {
        failures.append("notebook_title_parse_failed")
    }
    let replySample = extractLatestReplyText(from: ["问问 Gemini", "Hello world", "选择模型", "Second line"])
    if replySample != "Hello world\nSecond line" {
        failures.append("reply_extract_failed")
    }

    // 离线自测：outDir == downloadsDir 时严禁自删源文件，直接返回 canonicalPath(src)
    let fmTest = FileManager.default
    let sameDirTmp = (NSTemporaryDirectory() as NSString).appendingPathComponent("ax_helper_samedir_test_\(UUID().uuidString)")
    if (try? fmTest.createDirectory(atPath: sameDirTmp, withIntermediateDirectories: true)) != nil {
        let sameDirCanon = canonicalPath(sameDirTmp)
        defer { try? fmTest.removeItem(atPath: sameDirCanon) }
        let sampleName = "same_dir_guard.png"
        let samplePath = canonicalPath((sameDirCanon as NSString).appendingPathComponent(sampleName))
        let payload = Data("same-dir-intact".utf8)
        if fmTest.createFile(atPath: samplePath, contents: payload) {
            let expectedPath = canonicalPath(samplePath)
            let copiedSame = copyDownloadedMediaFiles(newFileNames: [sampleName], downloadsDir: sameDirTmp, outDir: sameDirCanon)
            let stillExists = fmTest.fileExists(atPath: expectedPath)
            let intact = (try? Data(contentsOf: URL(fileURLWithPath: expectedPath))) == payload
            if copiedSame != [expectedPath] || !stillExists || !intact {
                failures.append("same_dir_copy_self_delete_guard_failed")
            }
        } else {
            failures.append("same_dir_test_setup_failed")
        }
    } else {
        failures.append("same_dir_test_mkdir_failed")
    }

    let okAll = failures.isEmpty
    emitAndExit(JSONResult(
        ok: okAll,
        code: okAll ? 0 : 1,
        message: okAll ? "self_test_full_harvest_passed" : "self_test_full_harvest_failed",
        error: okAll ? nil : failures.joined(separator: ", "),
        supported_modes: kSupportedModesList,
        reply_text: replySample,
        library_items: filterLibraryItems(libSample, kind: "all")
    ))
}

if cmd == "self-test-rate-limit" {
    var sampleText = ""
    var i = 1
    while i < args.count {
        if args[i] == "--text", i + 1 < args.count {
            sampleText = args[i + 1]; i += 2
        } else {
            i += 1
        }
    }
    let hint = detectRateLimitNotice(sampleText)
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: hint != nil ? "rate_limited" : "not_rate_limited",
        rate_limited: hint != nil,
        limit_hint: hint
    ))
}

if cmd == "self-test-delete-id" {
    var cid = ""
    var i = 1
    while i < args.count {
        if args[i] == "--conv-id", i + 1 < args.count {
            cid = args[i + 1]; i += 2
        } else {
            i += 1
        }
    }
    let valid = isValidDeletableConversationId(cid)
    emitAndExit(JSONResult(
        ok: valid,
        code: valid ? 0 : 2,
        message: valid ? "valid" : "rejected",
        conv_id: cid
    ))
}

if cmd == "self-test-folder-menu-error" {
    var targetDir = ""
    var authRaw = ""
    var menuRaw = ""
    var i = 1
    while i < args.count {
        if args[i] == "--dir", i + 1 < args.count {
            targetDir = args[i + 1]; i += 2
        } else if args[i] == "--authorized", i + 1 < args.count {
            authRaw = args[i + 1]; i += 2
        } else if args[i] == "--menu", i + 1 < args.count {
            menuRaw = args[i + 1]; i += 2
        } else {
            i += 1
        }
    }
    let auths = authRaw.split(separator: ",").map { canonicalPath(String($0)) }.filter { !$0.isEmpty }
    let menus = menuRaw.split(separator: ",").map { canonicalPath(String($0)) }.filter { !$0.isEmpty }
    let out = formatFolderMenuMissingOutcome(
        targetCanonical: canonicalPath(targetDir),
        authorizedFolders: auths,
        menuPaths: menus,
        prevAppName: ""
    )
    emitAndExit(JSONResult(
        ok: out.ok,
        code: 13,
        error: out.error,
        folder_mode: out.mode,
        target_dir: canonicalPath(targetDir)
    ))
}

if cmd == "resolve-mount" {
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
        emitAndExit(JSONResult(ok: false, code: 2, error: "resolve-mount 需要 --dir 参数"))
    }
    let absDir = canonicalPath(targetDir)
    let activeUserAlias = resolveActiveUserAlias()
    let connected = readAuthorizedConnectedFolders(activeUserAlias: activeUserAlias)
    if let best = findBestConnectedRoot(targetCanonical: absDir, roots: connected) {
        let mode = (best == absDir) ? "exact" : "parent"
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: mode == "exact" ? "目标目录已直接连接" : "已命中预连父目录：\(best)",
            folder_mode: mode,
            mount_dir: best,
            target_dir: absDir,
            connected_folders: connected,
            active_user_alias: activeUserAlias,
            recommended_roots: recommendedRootsStatus(connected: connected)
        ))
    }
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "目标目录不在任何已连接父目录内",
        folder_mode: "unconnected",
        mount_dir: "",
        target_dir: absDir,
        connected_folders: connected,
        active_user_alias: activeUserAlias,
        recommended_roots: recommendedRootsStatus(connected: connected)
    ))
}

if cmd == "plan-desktop-restore" {
    var geminiState = "behind"
    var hasPrevApp = false
    var hasPrevFocus = false
    var alwaysBackground = false
    var i = 1
    while i < args.count {
        if args[i] == "--gemini-state", i + 1 < args.count {
            geminiState = args[i + 1]
            i += 2
        } else if args[i] == "--has-prev-app" {
            hasPrevApp = true
            i += 1
        } else if args[i] == "--has-prev-focus" {
            hasPrevFocus = true
            i += 1
        } else if args[i] == "--always-background" {
            alwaysBackground = true
            i += 1
        } else if args[i] == "--no-always-background" || args[i] == "--keep-foreground" {
            alwaysBackground = false
            i += 1
        } else {
            i += 1
        }
    }
    let validStates = Set(["minimized", "hidden", "behind", "front", "visible", "background"])
    if !validStates.contains(geminiState) {
        emitAndExit(JSONResult(ok: false, code: 2, error: "无效的 --gemini-state：\(geminiState)"))
    }
    let steps = computeDesktopRestoreSteps(
        geminiPrevState: geminiState,
        hasPrevNonGeminiApp: hasPrevApp,
        hasPrevFocus: hasPrevFocus,
        alwaysBackground: alwaysBackground
    )
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: "桌面恢复计划生成成功",
        desktop_restored: !steps.isEmpty,
        gemini_prev_state: geminiState,
        restore_steps: steps,
        restore_sec: 0.0
    ))
}

if cmd == "self-test-allow-button" {
    var btnId = ""
    var btnTitle = ""
    var btnDesc = ""
    var i = 1
    while i < args.count {
        if args[i] == "--id", i + 1 < args.count {
            btnId = args[i + 1]
            i += 2
        } else if args[i] == "--title", i + 1 < args.count {
            btnTitle = args[i + 1]
            i += 2
        } else if args[i] == "--desc", i + 1 < args.count {
            btnDesc = args[i + 1]
            i += 2
        } else {
            i += 1
        }
    }
    let matched = isAllowConfirmationButton(id: btnId, title: btnTitle, desc: btnDesc)
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: matched ? "matched" : "not_matched",
        tool_allowed: matched ? "matched" : nil
    ))
}


if cmd == "self-test-rename-fixture" {
    var mode = ""
    var convId = ""
    var menuId = ""
    var hasRename = false
    var frameW: Double = 0
    var inCell = false
    var btnId = ""
    var btnTitle = ""
    var btnDesc = ""
    var btnEnabled: Bool? = nil
    var i = 1
    while i < args.count {
        if args[i] == "--mode", i + 1 < args.count {
            mode = args[i + 1]; i += 2
        } else if args[i] == "--conv-id", i + 1 < args.count {
            convId = args[i + 1]; i += 2
        } else if args[i] == "--menu-id", i + 1 < args.count {
            menuId = args[i + 1]; i += 2
        } else if args[i] == "--has-rename", i + 1 < args.count {
            hasRename = (args[i + 1] == "1" || args[i + 1] == "true"); i += 2
        } else if args[i] == "--frame-w", i + 1 < args.count {
            frameW = Double(args[i + 1]) ?? 0; i += 2
        } else if args[i] == "--in-cell", i + 1 < args.count {
            inCell = (args[i + 1] == "1" || args[i + 1] == "true"); i += 2
        } else if args[i] == "--id", i + 1 < args.count {
            btnId = args[i + 1]; i += 2
        } else if args[i] == "--title", i + 1 < args.count {
            btnTitle = args[i + 1]; i += 2
        } else if args[i] == "--desc", i + 1 < args.count {
            btnDesc = args[i + 1]; i += 2
        } else if args[i] == "--enabled", i + 1 < args.count {
            btnEnabled = (args[i + 1] == "1" || args[i + 1] == "true"); i += 2
        } else {
            i += 1
        }
    }
    let matched: Bool
    if mode == "menu" {
        matched = isMatchingConversationContextMenu(
            menuId: menuId,
            hasRenameItem: hasRename,
            frameWidth: frameW,
            targetConvId: convId,
            inTargetCell: inCell
        )
    } else if mode == "confirm" {
        matched = isRenameConfirmButton(id: btnId, title: btnTitle, desc: btnDesc, enabled: btnEnabled)
    } else {
        emitAndExit(JSONResult(ok: false, code: 2, error: "未知 self-test-rename-fixture mode: \(mode)", renamed: false))
    }
    emitAndExit(JSONResult(
        ok: true,
        code: 0,
        message: matched ? "matched" : "not_matched",
        renamed: matched
    ))
}

if cmd == "self-test-wake-transition" {
    struct WakeTestFrame: Decodable {
        let screen_locked: Bool
        let display_asleep: Bool
        let lock_ui_showing: Bool?
        let keybag_lock_state: Int32?
        let screen_locked_time: Double?
        let screen_saver_running: Bool
        let has_window: Bool
        let timestamp: Double
    }
    var framesRaw = ""
    var timeoutSec = kWakePollTimeoutSec
    var debounceSec = kWakeTransientIndeterminateMaxSec
    var fallbackStopSec = kWakeFallbackStopSaverDelaySec
    var i = 1
    while i < args.count {
        if args[i] == "--frames-json", i + 1 < args.count {
            framesRaw = args[i + 1]; i += 2
        } else if args[i] == "--timeout-sec", i + 1 < args.count {
            timeoutSec = Double(args[i + 1]) ?? timeoutSec; i += 2
        } else if args[i] == "--debounce-sec", i + 1 < args.count {
            debounceSec = Double(args[i + 1]) ?? debounceSec; i += 2
        } else if args[i] == "--fallback-stop-sec", i + 1 < args.count {
            fallbackStopSec = Double(args[i + 1]) ?? fallbackStopSec; i += 2
        } else {
            i += 1
        }
    }
    guard let data = framesRaw.data(using: .utf8),
          let frames = try? JSONDecoder().decode([WakeTestFrame].self, from: data),
          !frames.isEmpty else {
        emitAndExit(JSONResult(ok: false, code: 2, error: "self-test-wake-transition 需要非空合法 --frames-json"))
    }
    var idx = 0
    var currentFrame = frames[0]
    var spawnCount = 0
    var stopSaverCount = 0
    var pollSteps = 0
    var abortReleaseCount = 0
    let pollIntervalSec = Double(kWakePollIntervalMs) / 1000.0
    let maxPollSteps = max(frames.count * 4, 256)
    var virtualTs = frames[0].timestamp.isFinite ? frames[0].timestamp : 0.0
    let outcome: WakeLoopOutcome<Bool> = runSafeWakeLoop(
        timeoutSec: timeoutSec,
        fallbackStopSaverDelaySec: fallbackStopSec,
        indeterminateDebounceSec: debounceSec,
        pollIntervalSec: pollIntervalSec,
        maxPollIterations: maxPollSteps,
        readSnapshot: {
            let f: WakeTestFrame
            let ts: Double
            if idx < frames.count {
                f = frames[idx]
                idx += 1
                ts = f.timestamp.isFinite ? f.timestamp : (virtualTs + pollIntervalSec)
                virtualTs = ts
            } else {
                // 帧耗尽后按 pollIntervalSec 单调推进虚拟时钟，确保畸形/未达截止时间输入也能有限步收束而非死循环。
                f = frames[frames.count - 1]
                virtualTs += pollIntervalSec
                ts = virtualTs
            }
            currentFrame = f
            return ScreenLockSleepSnapshot(
                screenLocked: f.screen_locked,
                displayAsleep: f.display_asleep,
                lockUIShowing: f.lock_ui_showing,
                keybagLockState: f.keybag_lock_state,
                screenLockedTime: f.screen_locked_time,
                screenSaverRunning: f.screen_saver_running,
                timestamp: ts
            )
        },
        getWindow: { currentFrame.has_window ? true : nil },
        spawnWake: { spawnCount += 1 },
        stopSaver: { stopSaverCount += 1 },
        sleepStep: { _ in pollSteps += 1 },
        onAbort: { abortReleaseCount += 1 }
    )
    let counters: [String: Double] = [
        "spawn_wake_count": Double(spawnCount),
        "stop_saver_count": Double(stopSaverCount),
        "poll_steps": Double(pollSteps),
        "abort_release_count": Double(abortReleaseCount),
    ]
    switch outcome {
    case .window:
        emitAndExit(JSONResult(
            ok: true,
            code: 0,
            message: "wake_ok",
            step_timings_ms: counters,
            screen_locked: currentFrame.screen_locked,
            display_asleep: currentFrame.display_asleep,
            password_required: false,
            keybag_lock_state: currentFrame.keybag_lock_state.map { Int($0) } ?? -1,
            screen_saver_running: currentFrame.screen_saver_running
        ))
    case .failed(let failure):
        emitAndExit(JSONResult(
            ok: false,
            code: 11,
            error: mainWindowUnavailableError("Gemini.app 已运行但未能获取主窗口", context: failure),
            step_timings_ms: counters,
            screen_locked: failure.snapshot.screenLocked,
            display_asleep: failure.snapshot.displayAsleep,
            password_required: failure.snapshot.isPasswordRequiredFailSafe,
            keybag_lock_state: failure.snapshot.keybagLockState.map { Int($0) } ?? -1,
            grace_remaining_sec: failure.snapshot.graceRemainingSec,
            screen_saver_running: failure.snapshot.screenSaverRunning,
            window_unavailable_reason: failure.reason.rawValue
        ))
    }
}


let trusted = checkAccessibilityTrustedForGemini()

if cmd == "check" {
    let installed = FileManager.default.fileExists(atPath: kGeminiAppPath)
    let running = getGeminiApp() != nil
    let snap = readScreenLockSleepSnapshot()
    let locked = snap.screenLocked
    let asleep = snap.displayAsleep
    let passwordRequired = snap.isPasswordRequiredFailSafe
    let keybagLockState = snap.keybagLockState.map { Int($0) } ?? -1
    let graceRemainingSec = snap.graceRemainingSec
    let screenSaverRunning = snap.screenSaverRunning
    let activeUserAlias = resolveActiveUserAlias()
    let connected = readAuthorizedConnectedFolders(activeUserAlias: activeUserAlias)
    let recStatus = recommendedRootsStatus(connected: connected)
    if !trusted {
        emitAndExit(JSONResult(
            ok: false,
            code: 10,
            error: "缺少 macOS 辅助功能权限：请打开「系统设置 -> 隐私与安全性 -> 辅助功能」，启用当前终端/宿主应用以及 gemini-ax-helper 的权限后重试（macOS 27.3+ 请在「辅助功能」或「系统与 App 保护覆盖」中授权，支持仅限定给 Gemini.app）。",
            trusted: false,
            gemini_running: running,
            gemini_installed: installed,
            connected_folders: connected,
            active_user_alias: activeUserAlias,
            recommended_roots: recStatus,
            screen_locked: locked,
            display_asleep: asleep,
            password_required: passwordRequired,
            keybag_lock_state: keybagLockState,
            grace_remaining_sec: graceRemainingSec,
            screen_saver_running: screenSaverRunning
        ))
    }
    let checkMsg: String = {
        if !installed { return "未找到 /Applications/Gemini.app" }
        if passwordRequired { return "辅助功能权限正常，但当前 macOS 处于真密码锁屏状态（keybag_lock_state=\(keybagLockState)，已跳过自动唤醒，派发将返回退出码 11）" }
        if locked { return "辅助功能权限正常，但当前 macOS 处于免密屏保/熄屏宽限期护盾态（派发前将尝试安全唤醒解除护盾）" }
        if asleep { return "辅助功能权限正常，但显示器当前处于息屏状态（派发前将尝试唤醒）" }
        return "辅助功能权限与 Gemini.app 状态正常（纯后台零弹窗复用派发就绪）"
    }()
    emitAndExit(JSONResult(
        ok: installed,
        code: installed ? 0 : 11,
        message: checkMsg,
        error: installed ? nil : "未安装 /Applications/Gemini.app",
        trusted: true,
        gemini_running: running,
        gemini_installed: installed,
        connected_folders: connected,
        active_user_alias: activeUserAlias,
        recommended_roots: recStatus,
        screen_locked: locked,
        display_asleep: asleep,
        password_required: passwordRequired,
        keybag_lock_state: keybagLockState,
        grace_remaining_sec: graceRemainingSec,
        screen_saver_running: screenSaverRunning
    ))
}

// 对新增与扩展的 CLI 参数在 TCC 检查前做快速语法校验，确保非法参数始终返回退出码 2 而非被 TCC 遮蔽
if cmd == "dispatch" {
    var vDir = ""
    var vPrompt = ""
    var vMode = ""
    var vNotebook = ""
    var vGem = ""
    var vAttachments: [String] = []
    var vi = 1
    while vi < args.count {
        if args[vi] == "--dir", vi + 1 < args.count { vDir = args[vi + 1]; vi += 2 }
        else if args[vi] == "--prompt", vi + 1 < args.count { vPrompt = args[vi + 1]; vi += 2 }
        else if args[vi] == "--mode", vi + 1 < args.count { vMode = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines).lowercased(); vi += 2 }
        else if args[vi] == "--notebook", vi + 1 < args.count { vNotebook = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else if args[vi] == "--gem", vi + 1 < args.count { vGem = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else if args[vi] == "--attach", vi + 1 < args.count { vAttachments.append(canonicalPath(args[vi + 1])); vi += 2 }
        else { vi += 1 }
    }
    let vRes = validateDispatchFlags(
        requestedMode: vMode,
        targetDir: vDir,
        prompt: vPrompt,
        notebook: vNotebook,
        gem: vGem,
        attachments: vAttachments
    )
    if !vRes.ok {
        emitAndExit(JSONResult(ok: false, code: 2, error: vRes.error ?? "dispatch 参数无效"))
    }
} else if cmd == "read-conv-reply" {
    var vCid = ""
    var vi = 1
    while vi < args.count {
        if args[vi] == "--conv-id", vi + 1 < args.count { vCid = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else { vi += 1 }
    }
    if vCid.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "read-conv-reply 需要 --conv-id 参数"))
    }
} else if cmd == "list-library" {
    var vKind = "all"
    var vi = 1
    while vi < args.count {
        if args[vi] == "--kind", vi + 1 < args.count { vKind = args[vi + 1]; vi += 2 }
        else { vi += 1 }
    }
    if parseLibraryKind(vKind) == nil {
        emitAndExit(JSONResult(ok: false, code: 2, error: "list-library 不支持的 --kind 参数：\(vKind)（支持 all|doc|image|video）"))
    }
} else if cmd == "download-conv-media" {
    var vCid = ""
    var vOut = ""
    var vi = 1
    while vi < args.count {
        if args[vi] == "--conv-id", vi + 1 < args.count { vCid = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else if args[vi] == "--out-dir", vi + 1 < args.count { vOut = args[vi + 1].trimmingCharacters(in: .whitespacesAndNewlines); vi += 2 }
        else { vi += 1 }
    }
    if vCid.isEmpty || vOut.isEmpty {
        emitAndExit(JSONResult(ok: false, code: 2, error: "download-conv-media 需要 --conv-id 与 --out-dir 参数"))
    }
}

if !trusted && cmd != "guardian" && cmd != "self-test-approval-eval" {
    emitAndExit(JSONResult(
        ok: false,
        code: 10,
        error: "缺少 macOS 辅助功能权限：请打开「系统设置 -> 隐私与安全性 -> 辅助功能」，允许当前终端或调用程序控制电脑后重试（macOS 27.3+ 请在「辅助功能」或「系统与 App 保护覆盖」中授权，支持仅限定给 Gemini.app）。",
        trusted: false
    ))
}


handleCmdDispatchGroup(cmd: cmd, args: args)
handleCmdConvOps(cmd: cmd, args: args)
handleCmdMediaAndFeatures(cmd: cmd, args: args)
handleCmdApproval(cmd: cmd, args: args)
handleCmdGuardian(cmd: cmd, args: args)

emitAndExit(JSONResult(ok: false, code: 2, error: "未知子命令：\(cmd)"))
