PortTunnel for Windows
======================

Contents
--------
  PtunnelShell.exe   Tray shell (starts and supervises the tunnel)
  ptunnel-user.exe   Tunnel engine (invoked by the shell, no UI of its own)
  Microsoft.Web.WebView2.Core.dll
  Microsoft.Web.WebView2.WinForms.dll
  WebView2Loader.dll Embedded console host (WebView2 SDK)
  install.vbs        Per-user installer (double-click, no console window)
  install.ps1        Same installer, PowerShell entry point (advanced)
  uninstall.vbs      Per-user uninstaller (double-click, no console window)
  uninstall.ps1      Same uninstaller, PowerShell entry point (advanced)
  SHA256SUMS.txt     SHA-256 checksums of the files above

Install
-------
  1. Extract the whole zip to a local folder. Do not run from the zip.
  2. Double-click install.vbs. It runs the installer silently and never opens
     a console window. If Windows shows a security warning because the build
     is not code signed yet, choose "More info" -> "Run anyway".
  3. The tray icon appears. Double-click it (or use the tray menu) to open
     the built-in console window.

The installer needs no administrator rights. Files are copied to
  %LOCALAPPDATA%\Programs\Ptunnel
and configuration lives in
  %APPDATA%\ptunnel-user

The console is shown inside the tray shell with Microsoft Edge WebView2.
Windows 10/11 normally already has the WebView2 Runtime through Edge. If it
is missing, the shell falls back to opening the console in your default
browser. You can install the runtime from:
  https://developer.microsoft.com/microsoft-edge/webview2/

Auto-start
----------
Installed with auto-start enabled for the current user (HKCU Run).
Toggle it from the tray menu, or run:
  wscript.exe install.vbs -NoAutoStart

Upgrade
-------
Do not reinstall for every update. The engine receives upgrade commands from
the PortTunnel server, downloads the new build over the existing mutual-TLS
channel, verifies the SHA-256 and restarts itself under the tray shell.

Uninstall
---------
Double-click uninstall.vbs, or use Windows Settings -> Apps -> PortTunnel.
To keep %APPDATA%\ptunnel-user (certificate and settings), run:
  wscript.exe uninstall.vbs -KeepConfig

Neither install.vbs nor uninstall.vbs opens a console window. The tunnel
engine is built as a Windows GUI-subsystem binary, so it never flashes a
black console window when started by the tray shell.

Ports
-----
The local console listens on 127.0.0.1:17890 only. Tunnel targets are
mapped to 127.0.0.1 as well; nothing is exposed to the LAN.