// AutoStart manages the per-user LaunchAgent used for "start at login".

import Foundation

enum AutoStart {

    private static let label = "com.porttunnel.shell"

    static var plistURL: URL {
        FileManager.default.homeDirectoryForCurrentUser
            .appendingPathComponent("Library/LaunchAgents", isDirectory: true)
            .appendingPathComponent("\(label).plist", isDirectory: false)
    }

    /// The checkmark reflects whether the LaunchAgent plist exists.
    static var isEnabled: Bool {
        FileManager.default.fileExists(atPath: plistURL.path)
    }

    static var shellExecutablePath: String {
        // Bundle.main.bundlePath is never empty (for a bare binary it is the
        // containing directory), so use the executable path directly.
        if let executable = Bundle.main.executablePath {
            return executable
        }
        return CommandLine.arguments.first ?? "PtunnelShell"
    }

    /// Enables or disables auto-start. Returns the resulting enabled state.
    /// Throws only when the plist cannot be written.
    @discardableResult
    static func setEnabled(_ enabled: Bool) throws -> Bool {
        if enabled {
            return try install()
        }
        remove()
        return false
    }

    private static func install() throws -> Bool {
        let fileManager = FileManager.default
        let url = plistURL

        try fileManager.createDirectory(at: url.deletingLastPathComponent(),
                                        withIntermediateDirectories: true,
                                        attributes: nil)

        let contents: [String: Any] = [
            "Label": label,
            "ProgramArguments": [shellExecutablePath, "--background"],
            "RunAtLoad": true,
        ]
        let data = try PropertyListSerialization.data(
            fromPropertyList: contents,
            format: .xml,
            options: 0
        )
        try data.write(to: url, options: .atomic)
        try? fileManager.setAttributes([.posixPermissions: 0o644],
                                       ofItemAtPath: url.path)

        let loaded = runLaunchctl(["load", "-w", url.path])
        if !loaded {
            // Do not report "on" when launchd rejected the job.
            try? fileManager.removeItem(at: url)
        }
        return loaded
    }

    private static func remove() {
        let url = plistURL
        // Ignore errors: unloading an already-unloaded job is harmless.
        _ = runLaunchctl(["unload", "-w", url.path])
        try? FileManager.default.removeItem(at: url)
    }

    private static func runLaunchctl(_ arguments: [String]) -> Bool {
        let task = Process()
        task.executableURL = URL(fileURLWithPath: "/bin/launchctl")
        task.arguments = arguments
        task.standardOutput = FileHandle.nullDevice
        task.standardError = FileHandle.nullDevice
        do {
            try task.run()
            task.waitUntilExit()
            return task.terminationReason == .exit && task.terminationStatus == 0
        } catch {
            SidecarManager.log("launchctl 执行失败：\(error.localizedDescription)")
            return false
        }
    }
}