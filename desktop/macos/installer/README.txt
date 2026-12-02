PortTunnel for macOS
====================

Contents
--------
  PortTunnel.app       Menu bar shell (supervises the tunnel sidecar)
  install.command      Per-user installer (no admin rights required)
  uninstall.command    Uninstaller (use --keep-config to keep certificate/config)
  SHA256SUMS.txt       Integrity checksums

Install
-------
1. Extract the zip.
2. Double-click install.command. If macOS blocks it, right-click -> Open.
3. The app is installed to ~/Applications/PortTunnel.app and launched.
4. The menu bar shows a "PT" icon. The console opens in your default browser.

The app is self-signed (no Apple notarization). On first launch macOS may show
"cannot be opened because the developer cannot be verified". Open System
Settings > Privacy & Security and click "Open Anyway", or right-click the app
and choose Open. install.command also removes the quarantine attribute.

Start at login
--------------
Toggle "开机自动启动" in the menu bar menu. This writes
~/Library/LaunchAgents/com.porttunnel.shell.plist.

Upgrade
-------
The sidecar is copied to ~/Library/Application Support/PortTunnel/bin and
updates itself over HTTPS from the server; the signed .app is never modified.

Paths
-----
  App:        ~/Applications/PortTunnel.app
  Sidecar:    ~/Library/Application Support/PortTunnel/bin/ptunnel-user
  Config:     ~/Library/Application Support/ptunnel-user
  Logs:       ~/Library/Logs/PortTunnel/shell.log
  Console:    http://127.0.0.1:17890 (token is in the config directory)

Uninstall
---------
Double-click uninstall.command, or run it with --keep-config to keep the
certificate and configuration.