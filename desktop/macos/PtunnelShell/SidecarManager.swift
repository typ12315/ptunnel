// SidecarManager supervises the ptunnel-user Go process on macOS.
//
// The bundled copy inside PortTunnel.app is never executed directly. It is
// copied to ~/Library/Application Support/PortTunnel/bin/ptunnel-user and the
// external copy is always what gets started. The Go self-update mechanism can
// then replace/exec that external copy without touching the signed app bundle.

import Foundation
import Cocoa
import Darwin

final class SidecarManager {

    /// Local console address. Must stay in sync with the Go default.
    static let consolePort: UInt16 = 17890

    private static let maxBackoff: TimeInterval = 30.0
    private static let logLock = NSLock()

    private let lock = NSRecursiveLock()
    /// Serial queue for restart/start work so file copies and Process.run()
    /// never block the main thread. All state remains guarded by `lock`.
    private let workQueue = DispatchQueue(label: "com.porttunnel.shell.sidecar")
    private var process: Process?
    private var processToken: UUID?
    private var restartWorkItem: DispatchWorkItem?
    private var stableWorkItem: DispatchWorkItem?
    private var backoff: TimeInterval = 2.0
    private var stopping = false
    private var restarting = false

    // MARK: - Paths

    static func appSupportBase() -> URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Application Support/PortTunnel",
                                    isDirectory: true)
    }

    /// Go's os.UserConfigDir() on macOS is ~/Library/Application Support.
    static func configDir() -> URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Application Support/ptunnel-user",
                                    isDirectory: true)
    }

    static func externalSidecarURL() -> URL {
        appSupportBase()
            .appendingPathComponent("bin", isDirectory: true)
            .appendingPathComponent("ptunnel-user", isDirectory: false)
    }

    static func bundledSidecarURL() -> URL? {
        if let resources = Bundle.main.resourceURL {
            return resources.appendingPathComponent("ptunnel-user", isDirectory: false)
        }
        // Fallback for unusual launch environments.
        let executable = URL(fileURLWithPath: CommandLine.arguments[0])
            .resolvingSymlinksInPath()
        return executable.deletingLastPathComponent()
            .deletingLastPathComponent()
            .appendingPathComponent("Resources", isDirectory: true)
            .appendingPathComponent("ptunnel-user", isDirectory: false)
    }

    static func tokenFileURL() -> URL {
        configDir().appendingPathComponent("console.token", isDirectory: false)
    }

    static func shellLogURL() -> URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/Logs/PortTunnel", isDirectory: true)
            .appendingPathComponent("shell.log", isDirectory: false)
    }

    // MARK: - Lifecycle

    func start() {
        lock.lock()
        stopping = false
        restarting = false
        startLocked()
        lock.unlock()
    }

    /// Starts the sidecar if it is not already running.
    /// Never interferes with an in-flight restart().
    func ensureStarted() {
        lock.lock()
        if !restarting && !(process?.isRunning ?? false) {
            stopping = false
            startLocked()
        }
        lock.unlock()
    }

    /// Stops the current sidecar and starts a fresh one without opening the
    /// console. Runs off the main thread because it waits for process exit.
    func restart() {
        DispatchQueue.global(qos: .userInitiated).async { [weak self] in
            guard let self = self else { return }

            self.lock.lock()
            self.stopping = true
            self.restarting = true
            self.cancelRestartLocked()
            self.stableWorkItem?.cancel()
            self.stableWorkItem = nil
            self.processToken = nil
            let previous = self.process
            self.process = nil
            self.lock.unlock()

            self.terminateSync(previous)

            self.lock.lock()
            self.stopping = false
            self.restarting = false
            self.backoff = 2.0
            self.startLocked()
            self.lock.unlock()
        }
    }

    /// Stops the sidecar permanently (until start() is called again).
    /// Cancels any pending restart and escalates to SIGKILL after ~3 seconds.
    func stop() {
        lock.lock()
        stopping = true
        cancelRestartLocked()
        stableWorkItem?.cancel()
        stableWorkItem = nil
        processToken = nil
        let previous = process
        process = nil
        lock.unlock()

        terminateSync(previous)
        Self.log("sidecar 已停止")
    }

    // MARK: - Process control

    private func startLocked() {
        if let current = process, current.isRunning {
            return
        }
        cancelRestartLocked()

        guard prepareExternalSidecarIfNeeded() else {
            Self.log("无法准备外部 sidecar：\(Self.externalSidecarURL().path)")
            scheduleRestartLocked(after: nil)
            return
        }

        let executable = Self.externalSidecarURL()
        let task = Process()
        task.executableURL = executable
        task.arguments = [
            "-console-addr", "127.0.0.1:\(Self.consolePort)",
            "-no-browser",
            "-parent-pid", "\(ProcessInfo.processInfo.processIdentifier)",
        ]

        task.currentDirectoryURL = executable.deletingLastPathComponent()

        let token = UUID()
        task.terminationHandler = { [weak self] finished in
            let status = finished.terminationStatus
            // Process.terminationHandler is invoked off the main thread.
            DispatchQueue.main.async {
                self?.handleTermination(status: status, token: token)
            }
        }

        do {
            try task.run()
        } catch {
            Self.log("启动 sidecar 失败：\(error.localizedDescription)")
            scheduleRestartLocked(after: nil)
            return
        }

        process = task
        processToken = token
        Self.log("已启动 sidecar，pid=\(task.processIdentifier)")
        scheduleStableResetLocked(token: token)
    }

    private func handleTermination(status: Int32, token: UUID) {
        lock.lock()
        defer { lock.unlock() }

        // Ignore stale callbacks from a process we already replaced/stopped.
        guard processToken == token else { return }

        process = nil
        processToken = nil
        stableWorkItem?.cancel()
        stableWorkItem = nil

        if stopping {
            return
        }

        Self.log("sidecar 退出，exitCode=\(status)")
        // On macOS self-update uses exec (same PID), so any exit is a crash or
        // a manual stop; use the normal exponential backoff.
        scheduleRestartLocked(after: nil)
    }

    private func scheduleRestartLocked(after delay: TimeInterval?) {
        if stopping {
            return
        }

        let wait: TimeInterval
        if let delay = delay {
            wait = delay
        } else {
            wait = backoff
            backoff = min(backoff * 2.0, Self.maxBackoff)
        }

        restartWorkItem?.cancel()
        let work = DispatchWorkItem { [weak self] in
            guard let self = self else { return }
            self.lock.lock()
            self.restartWorkItem = nil
            if self.stopping || (self.process?.isRunning ?? false) {
                self.lock.unlock()
                return
            }
            self.startLocked()
            self.lock.unlock()
        }
        restartWorkItem = work
        workQueue.asyncAfter(deadline: .now() + wait, execute: work)
    }

    private func cancelRestartLocked() {
        restartWorkItem?.cancel()
        restartWorkItem = nil
    }

    /// After ~30 s of stable uptime, reset the exponential backoff.
    private func scheduleStableResetLocked(token: UUID) {
        stableWorkItem?.cancel()
        let work = DispatchWorkItem { [weak self] in
            guard let self = self else { return }
            self.lock.lock()
            if self.processToken == token, !self.stopping,
               let current = self.process, current.isRunning {
                self.backoff = 2.0
            }
            self.lock.unlock()
        }
        stableWorkItem = work
        workQueue.asyncAfter(deadline: .now() + 30.0, execute: work)
    }

    private func terminateSync(_ target: Process?) {
        guard let target = target else { return }

        if target.isRunning {
            target.terminate()
        }

        // The Go sidecar allows 3 s for graceful shutdown; leave margin so we
        // do not SIGKILL it at exactly the same instant.
        let graceDeadline = Date().addingTimeInterval(4.0)
        while target.isRunning && Date() < graceDeadline {
            usleep(50_000)
        }

        if target.isRunning {
            _ = Darwin.kill(target.processIdentifier, SIGKILL)
            let killDeadline = Date().addingTimeInterval(1.0)
            while target.isRunning && Date() < killDeadline {
                usleep(50_000)
            }
        }
    }

    // MARK: - External sidecar copy

    /// Copies the bundled sidecar to Application Support when needed.
    /// Returns true when an executable external copy is available.
    private func prepareExternalSidecarIfNeeded() -> Bool {
        let fileManager = FileManager.default
        let destination = Self.externalSidecarURL()
        let binDirectory = destination.deletingLastPathComponent()

        do {
            try fileManager.createDirectory(at: binDirectory,
                                            withIntermediateDirectories: true,
                                            attributes: nil)
            try? fileManager.setAttributes([.posixPermissions: 0o755],
                                           ofItemAtPath: binDirectory.path)
        } catch {
            Self.log("创建 sidecar 目录失败：\(error.localizedDescription)")
            return false
        }

        guard let source = Self.bundledSidecarURL(),
              fileManager.fileExists(atPath: source.path) else {
            // Running from an unbundled build: accept a pre-existing copy.
            return Self.useExistingSidecar(destination)
        }

        guard Self.sidecarNeedsCopy(source: source, destination: destination) else {
            return Self.useExistingSidecar(destination)
        }

        return Self.copySidecar(source: source, destination: destination)
    }

    /// Accepts an existing external copy only if it is executable, and strips
    /// quarantine inherited from an earlier copy (Gatekeeper blocks exec).
    private static func useExistingSidecar(_ destination: URL) -> Bool {
        guard FileManager.default.isExecutableFile(atPath: destination.path) else {
            return false
        }
        stripQuarantine(destination)
        return true
    }

    private static func stripQuarantine(_ url: URL) {
        _ = Darwin.removexattr(url.path, "com.apple.quarantine", 0)
    }

    /// The bundled copy wins when it is missing/different AND newer than the
    /// external copy. If the external copy is newer it was almost certainly
    /// produced by the Go self-update, so it is preserved across launches.
    private static func sidecarNeedsCopy(source: URL, destination: URL) -> Bool {
        let fileManager = FileManager.default
        guard fileManager.fileExists(atPath: destination.path) else {
            return true
        }
        guard let sourceAttributes = try? fileManager.attributesOfItem(atPath: source.path),
              let destinationAttributes = try? fileManager.attributesOfItem(atPath: destination.path) else {
            return true
        }

        let sourceSize = (sourceAttributes[.size] as? NSNumber)?.int64Value ?? -1
        let destinationSize = (destinationAttributes[.size] as? NSNumber)?.int64Value ?? -2
        let sourceDate = sourceAttributes[.modificationDate] as? Date
        let destinationDate = destinationAttributes[.modificationDate] as? Date

        let sizeDiffers = sourceSize != destinationSize
        let dateDiffers: Bool
        if let sourceDate = sourceDate, let destinationDate = destinationDate {
            dateDiffers = abs(sourceDate.timeIntervalSince(destinationDate)) > 0.5
        } else {
            dateDiffers = true
        }

        guard sizeDiffers || dateDiffers else {
            return false
        }

        if let sourceDate = sourceDate, let destinationDate = destinationDate,
           destinationDate > sourceDate.addingTimeInterval(0.5) {
            return false
        }
        return true
    }

    private static func copySidecar(source: URL, destination: URL) -> Bool {
        let fileManager = FileManager.default
        let directory = destination.deletingLastPathComponent()
        let temporary = directory.appendingPathComponent(
            ".ptunnel-user.tmp-\(UUID().uuidString)",
            isDirectory: false
        )
        defer { try? fileManager.removeItem(at: temporary) }

        do {
            try fileManager.copyItem(at: source, to: temporary)
            try fileManager.setAttributes([.posixPermissions: 0o755],
                                          ofItemAtPath: temporary.path)

            if Darwin.rename(temporary.path, destination.path) != 0 {
                let savedErrno = errno
                Self.log("原子替换 sidecar 失败（errno=\(savedErrno)），改用回退方式")
                try? fileManager.removeItem(at: destination)
                try fileManager.moveItem(at: temporary, to: destination)
            }

            try? fileManager.setAttributes([.posixPermissions: 0o755],
                                           ofItemAtPath: destination.path)
            Self.stripQuarantine(destination)
            Self.log("已更新外部 sidecar：\(destination.path)")
            return true
        } catch {
            Self.log("复制 sidecar 失败：\(error.localizedDescription)")
            return false
        }
    }

    // MARK: - Console readiness

    /// Probes 127.0.0.1:17890 until it accepts a connection or the timeout
    /// expires. Call from a background queue, never from the main thread.
    static func waitForPort(timeout: TimeInterval) -> Bool {
        let deadline = Date().addingTimeInterval(timeout)
        repeat {
            if probePort(timeout: 0.3) {
                return true
            }
            usleep(150_000)
        } while Date() < deadline
        return false
    }

    /// Non-blocking connect + poll() probe. Returns true only when the socket
    /// connected successfully.
    static func probePort(timeout: TimeInterval) -> Bool {
        let descriptor = Darwin.socket(AF_INET, SOCK_STREAM, 0)
        guard descriptor >= 0 else { return false }
        defer { Darwin.close(descriptor) }

        var address = sockaddr_in()
        address.sin_len = UInt8(MemoryLayout<sockaddr_in>.size)
        address.sin_family = sa_family_t(AF_INET)
        address.sin_port = consolePort.bigEndian
        address.sin_addr = in_addr(s_addr: inet_addr("127.0.0.1"))

        let flags = Darwin.fcntl(descriptor, F_GETFL, 0)
        if flags >= 0 {
            _ = Darwin.fcntl(descriptor, F_SETFL, flags | O_NONBLOCK)
        }

        let result = withUnsafePointer(to: &address) { pointer in
            pointer.withMemoryRebound(to: sockaddr.self, capacity: 1) { socketAddress in
                Darwin.connect(descriptor, socketAddress,
                               socklen_t(MemoryLayout<sockaddr_in>.size))
            }
        }

        if result == 0 {
            return true
        }
        if errno != EINPROGRESS {
            return false
        }

        var pollDescriptor = pollfd(fd: descriptor,
                                    events: Int16(POLLOUT),
                                    revents: 0)
        let milliseconds = Int32(max(1.0, timeout * 1000.0))
        let ready = Darwin.poll(&pollDescriptor, 1, milliseconds)
        guard ready > 0 else { return false }
        guard (pollDescriptor.revents & Int16(POLLOUT)) != 0 else { return false }

        var socketError: Int32 = 0
        var length = socklen_t(MemoryLayout<Int32>.size)
        guard Darwin.getsockopt(descriptor, SOL_SOCKET, SO_ERROR,
                                &socketError, &length) == 0 else {
            return false
        }
        return socketError == 0
    }

    /// Reads console.token, retrying until the timeout expires.
    static func readToken(timeout: TimeInterval = 2.0) -> String? {
        let url = tokenFileURL()
        let deadline = Date().addingTimeInterval(timeout)
        while true {
            if let data = try? Data(contentsOf: url),
               let raw = String(data: data, encoding: .utf8) {
                let token = raw.trimmingCharacters(in: .whitespacesAndNewlines)
                if !token.isEmpty {
                    return token
                }
            }
            if Date() >= deadline {
                break
            }
            usleep(100_000)
        }
        return nil
    }

    static func consoleURL(token: String?) -> URL {
        var components = URLComponents()
        components.scheme = "http"
        components.host = "127.0.0.1"
        components.port = Int(consolePort)
        components.path = "/"
        if let token = token, !token.isEmpty {
            components.queryItems = [URLQueryItem(name: "token", value: token)]
        }
        if let url = components.url {
            return url
        }
        return URL(fileURLWithPath: "/")
    }

    /// Opens the URL with the system default browser on the main thread.
    static func openInBrowser(_ url: URL) {
        if Thread.isMainThread {
            _ = NSWorkspace.shared.open(url)
        } else {
            DispatchQueue.main.async {
                _ = NSWorkspace.shared.open(url)
            }
        }
    }

    /// Blocks the caller until the console accepts connections, then opens it.
    /// The port alone is not enough: another process (or another user's
    /// sidecar) may own it, so a token-authenticated /api/status check is done
    /// before a browser tab is opened. Call from a background queue.
    static func openConsole(timeout: TimeInterval = 10.0) -> Bool {
        guard waitForPort(timeout: timeout) else {
            return false
        }
        let token = readToken(timeout: 2.0)
        guard consoleResponds(token: token, timeout: 2.0) else {
            log("控制台端口已监听，但令牌校验失败（可能被其他进程占用）")
            return false
        }
        openInBrowser(consoleURL(token: token))
        return true
    }

    /// GET /api/status with the console token. Used to verify that the process
    /// listening on 17890 is really our sidecar.
    private static func consoleResponds(token: String?, timeout: TimeInterval) -> Bool {
        guard let token = token, !token.isEmpty,
              let url = URL(string: "http://127.0.0.1:\(consolePort)/api/status") else {
            return false
        }

        var request = URLRequest(url: url)
        request.timeoutInterval = timeout
        request.setValue(token, forHTTPHeaderField: "X-Console-Token")

        let semaphore = DispatchSemaphore(value: 0)
        var statusCode: Int?
        let task = URLSession.shared.dataTask(with: request) { _, response, _ in
            statusCode = (response as? HTTPURLResponse)?.statusCode
            semaphore.signal()
        }
        task.resume()
        _ = semaphore.wait(timeout: .now() + timeout + 0.5)
        task.cancel()
        return statusCode == 200
    }

    // MARK: - Logging

    /// Appends a line to ~/Library/Logs/PortTunnel/shell.log. Best effort.
    static func log(_ message: String) {
        logLock.lock()
        defer { logLock.unlock() }

        let fileManager = FileManager.default
        let url = shellLogURL()
        do {
            try fileManager.createDirectory(at: url.deletingLastPathComponent(),
                                            withIntermediateDirectories: true,
                                            attributes: nil)

            let formatter = DateFormatter()
            formatter.locale = Locale(identifier: "en_US_POSIX")
            formatter.dateFormat = "yyyy-MM-dd HH:mm:ss"
            let line = "\(formatter.string(from: Date())) \(message)\n"
            guard let data = line.data(using: .utf8) else { return }

            if !fileManager.fileExists(atPath: url.path) {
                fileManager.createFile(atPath: url.path, contents: nil, attributes: nil)
            }
            let handle = try FileHandle(forWritingTo: url)
            defer { try? handle.close() }
            _ = try handle.seekToEnd()
            try handle.write(contentsOf: data)
        } catch {
            // Logging must never disturb the application.
        }
    }
}