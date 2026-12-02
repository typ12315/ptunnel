using System;
using System.Reflection;
using Microsoft.Win32;

namespace PtunnelShell
{
    internal static class AutoStart
    {
        private const string RunKey = @"Software\Microsoft\Windows\CurrentVersion\Run";
        private const string ValueName = "PortTunnel";

        private static string Command()
        {
            string exe = Assembly.GetExecutingAssembly().Location;
            return "\"" + exe + "\" -tray";
        }

        public static bool IsEnabled()
        {
            using (RegistryKey key = Registry.CurrentUser.OpenSubKey(RunKey, false))
            {
                if (key == null)
                {
                    return false;
                }
                string value = key.GetValue(ValueName) as string;
                return !string.IsNullOrEmpty(value) && value == Command();
            }
        }

        public static void SetEnabled(bool enabled)
        {
            using (RegistryKey key = Registry.CurrentUser.CreateSubKey(RunKey))
            {
                if (key == null)
                {
                    throw new InvalidOperationException("无法写入注册表启动项");
                }
                if (enabled)
                {
                    key.SetValue(ValueName, Command(), RegistryValueKind.String);
                }
                else
                {
                    key.DeleteValue(ValueName, false);
                }
            }
        }
    }
}