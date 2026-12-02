using System;
using System.Threading;
using System.Windows.Forms;

namespace PtunnelShell
{
    internal static class Program
    {
        private const string MutexName = "PtunnelShell.SingleInstance";
        private const string ShowEventName = "PtunnelShell.ShowConsole";

        private static Mutex mutex;

        [STAThread]
        private static void Main(string[] args)
        {
            bool created;
            mutex = new Mutex(true, MutexName, out created);
            EventWaitHandle showEvent = new EventWaitHandle(
                false, EventResetMode.AutoReset, ShowEventName);

            if (!created)
            {
                // 已在运行：通知第一个实例显示控制台窗口，然后退出。
                try
                {
                    showEvent.Set();
                }
                catch (Exception ex)
                {
                    SidecarManager.Log("通知已运行实例失败：" + ex.Message);
                }
                return;
            }

            Application.EnableVisualStyles();
            Application.SetCompatibleTextRenderingDefault(false);
            Application.Run(new TrayContext(showEvent));
        }
    }
}