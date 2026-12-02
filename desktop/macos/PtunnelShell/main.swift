// PortTunnel macOS menu-bar shell.
//
// Top-level entry point. Acquires a single-instance lock before starting the
// NSApplication run loop. If another instance already owns the lock, open its
// local console and exit successfully.

import Cocoa
import Foundation
import Darwin

/// Keeps process-wide objects alive for the lifetime of the application.
private enum AppGlobals {
    static var delegate: AppDelegate?
    static var lockFileDescriptor: Int32 = -1
}

/// Acquires an exclusive advisory lock on
/// `~/Library/Application Support/PortTunnel/shell.lock`.
/// The descriptor is intentionally never closed; the kernel releases the lock
/// when the process exits.
private func acquireSingleInstanceLock() -> Bool {
    let fileManager = FileManager.default
    let base = SidecarManager.appSupportBase()

    do {
        try fileManager.createDirectory(at: base,
                                        withIntermediateDirectories: true,
                                        attributes: nil)
    } catch {
        SidecarManager.log("创建应用支持目录失败：\(error.localizedDescription)")
        // Do not block startup because of a writability problem.
        return true
    }

    let lockURL = base.appendingPathComponent("shell.lock", isDirectory: false)
    let descriptor = open(lockURL.path, O_RDWR | O_CREAT, 0o600)
    guard descriptor >= 0 else {
        SidecarManager.log("创建单实例锁失败，errno=\(errno)")
        // A missing lock must not make the application unusable.
        return true
    }

    if flock(descriptor, LOCK_EX | LOCK_NB) != 0 {
        let code = errno
        close(descriptor)
        if code == EWOULDBLOCK {
            return false
        }
        // Do not block startup on unusual lock errors (EINTR, ENOLCK, ...).
        SidecarManager.log("获取单实例锁失败，errno=\(code)，按单实例继续运行")
        return true
    }

    _ = chmod(lockURL.path, 0o600)
    AppGlobals.lockFileDescriptor = descriptor
    return true
}

// Create the NSApplication before touching NSWorkspace: the second-instance
// branch opens a browser and must not depend on AppKit being lazily set up.
let application = NSApplication.shared
_ = application.setActivationPolicy(.accessory)

if !acquireSingleInstanceLock() {
    // Another instance is already running. A LaunchAgent duplicate must not
    // steal focus or pop a browser tab, so --background exits silently.
    if !CommandLine.arguments.contains("--background") {
        if !SidecarManager.openConsole(timeout: 5.0) {
            SidecarManager.log("另一个实例已在运行，但控制台未在 5 秒内就绪")
        }
    }
    exit(0)
}

let appDelegate = AppDelegate()
AppGlobals.delegate = appDelegate
application.delegate = appDelegate
application.run()