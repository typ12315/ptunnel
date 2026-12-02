// Menu-bar UI for the PortTunnel macOS shell.

import Cocoa
import Foundation

final class AppDelegate: NSObject, NSApplicationDelegate {

    private let sidecar = SidecarManager()
    private var statusItem: NSStatusItem?
    private var statusMenu: NSMenu?
    private var pendingMenuWorkItem: DispatchWorkItem?
    private var autoStartItem: NSMenuItem?

    // MARK: - NSApplicationDelegate

    func applicationDidFinishLaunching(_ notification: Notification) {
        configureStatusItem()
        sidecar.start()

        // A LaunchAgent passes --background so that login does not steal focus.
        if !CommandLine.arguments.contains("--background") {
            DispatchQueue.global(qos: .userInitiated).async {
                if !SidecarManager.openConsole(timeout: 10.0) {
                    SidecarManager.log("首次启动未能打开控制台：端口在 10 秒内未就绪")
                }
            }
        }
    }

    func applicationWillTerminate(_ notification: Notification) {
        sidecar.stop()
    }

    // MARK: - Status item

    private func configureStatusItem() {
        let item = NSStatusBar.system.statusItem(withLength: NSStatusItem.variableLength)
        if let button = item.button {
            button.title = "PT"
            button.toolTip = "PortTunnel 用户端"
            button.target = self
            button.action = #selector(statusItemClicked(_:))
            _ = button.sendAction(on: [.leftMouseUp, .rightMouseUp])
        }
        statusItem = item

        let menu = NSMenu()
        menu.autoenablesItems = false

        let openItem = NSMenuItem(title: "打开控制台",
                                  action: #selector(openConsoleAction(_:)),
                                  keyEquivalent: "")
        openItem.target = self
        menu.addItem(openItem)

        let restartItem = NSMenuItem(title: "重启隧道",
                                     action: #selector(restartTunnelAction(_:)),
                                     keyEquivalent: "")
        restartItem.target = self
        menu.addItem(restartItem)

        let configItem = NSMenuItem(title: "打开配置目录",
                                    action: #selector(openConfigFolderAction(_:)),
                                    keyEquivalent: "")
        configItem.target = self
        menu.addItem(configItem)

        menu.addItem(.separator())

        let loginItem = NSMenuItem(title: "开机自动启动",
                                   action: #selector(toggleAutoStartAction(_:)),
                                   keyEquivalent: "")
        loginItem.target = self
        loginItem.state = AutoStart.isEnabled ? .on : .off
        autoStartItem = loginItem
        menu.addItem(loginItem)

        menu.addItem(.separator())

        let quitItem = NSMenuItem(title: "退出",
                                  action: #selector(quitAction(_:)),
                                  keyEquivalent: "q")
        quitItem.target = self
        menu.addItem(quitItem)

        statusMenu = menu
    }

    /// Single click shows the menu (after a short delay to detect a
    /// double-click); double click opens the console.
    @objc private func statusItemClicked(_ sender: Any?) {
        guard let event = NSApp.currentEvent else {
            showStatusMenu()
            return
        }

        if event.type == .rightMouseUp {
            pendingMenuWorkItem?.cancel()
            pendingMenuWorkItem = nil
            showStatusMenu()
            return
        }

        if event.clickCount >= 2 {
            pendingMenuWorkItem?.cancel()
            pendingMenuWorkItem = nil
            openConsoleAction(nil)
            return
        }

        pendingMenuWorkItem?.cancel()
        let work = DispatchWorkItem { [weak self] in
            self?.pendingMenuWorkItem = nil
            self?.showStatusMenu()
        }
        pendingMenuWorkItem = work
        let delay = min(NSEvent.doubleClickInterval, 0.30)
        DispatchQueue.main.asyncAfter(deadline: .now() + delay, execute: work)
    }

    private func showStatusMenu() {
        guard let menu = statusMenu, let button = statusItem?.button else { return }
        let point = NSPoint(x: 0.0, y: button.bounds.height + 4.0)
        _ = menu.popUp(positioning: nil, at: point, in: button)
    }

    // MARK: - Actions

    @objc private func openConsoleAction(_ sender: Any?) {
        sidecar.ensureStarted()
        DispatchQueue.global(qos: .userInitiated).async {
            if !SidecarManager.openConsole(timeout: 10.0) {
                SidecarManager.log("控制台在 10 秒内未就绪")
            }
        }
    }

    @objc private func restartTunnelAction(_ sender: Any?) {
        SidecarManager.log("用户请求重启隧道")
        sidecar.restart()
    }

    @objc private func openConfigFolderAction(_ sender: Any?) {
        let directory = SidecarManager.configDir()
        do {
            try FileManager.default.createDirectory(at: directory,
                                                    withIntermediateDirectories: true,
                                                    attributes: nil)
        } catch {
            SidecarManager.log("创建配置目录失败：\(error.localizedDescription)")
        }
        _ = NSWorkspace.shared.open(directory)
    }

    @objc private func toggleAutoStartAction(_ sender: NSMenuItem) {
        let enable = sender.state != .on
        let actual: Bool
        do {
            actual = try AutoStart.setEnabled(enable)
        } catch {
            SidecarManager.log("设置开机启动失败：\(error.localizedDescription)")
            actual = false
        }
        sender.state = actual ? .on : .off
        if let item = autoStartItem, item === sender {
            item.state = actual ? .on : .off
        }
    }

    @objc private func quitAction(_ sender: Any?) {
        NSApp.terminate(nil)
    }
}