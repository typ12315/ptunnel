' PortTunnel for Windows - silent per-user installer launcher.
' Double-click this file to install without opening a console window.
' Optional arguments are forwarded to install.ps1, for example:
'   wscript.exe install.vbs -NoAutoStart -NoLaunch
Option Explicit

Dim shell, fso, here, scriptPath, ps, cmd, rc, i

Set shell = CreateObject("WScript.Shell")
Set fso = CreateObject("Scripting.FileSystemObject")
here = fso.GetParentFolderName(WScript.ScriptFullName)
scriptPath = fso.BuildPath(here, "install.ps1")
ps = shell.ExpandEnvironmentStrings("%SystemRoot%") & "\System32\WindowsPowerShell\v1.0\powershell.exe"

' Run from the temp folder so the install directory is never the current
' directory of a running process (that would block later removal).
shell.CurrentDirectory = fso.GetSpecialFolder(2)

cmd = Chr(34) & ps & Chr(34) & " -NoProfile -ExecutionPolicy Bypass -File " & QuoteArg(scriptPath)
For i = 0 To WScript.Arguments.Count - 1
    cmd = cmd & " " & QuoteArg(WScript.Arguments(i))
Next

' Window style 0 hides the PowerShell console; True waits for the installer.
rc = shell.Run(cmd, 0, True)
If rc <> 0 Then
    MsgBox "PortTunnel installation failed." & vbCrLf & vbCrLf & _
           "Exit code: " & rc & vbCrLf & _
           "For details, run install.ps1 from PowerShell.", _
           vbExclamation, "PortTunnel"
    WScript.Quit rc
End If
WScript.Quit 0

Function QuoteArg(value)
    Dim s
    s = Replace(value, Chr(34), Chr(34) & Chr(34))
    QuoteArg = Chr(34) & s & Chr(34)
End Function