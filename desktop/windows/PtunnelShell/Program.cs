using System;
using System.Threading;
using System.Windows.Forms;

namespace PtunnelShell
{
    internal static class Program
    {
        private static Mutex mutex;

        [STAThread]
        private static void Main(string[] args)
        {
            bool created;
            mutex = new Mutex(true, "PtunnelShell.SingleInstance", out created);
            if (!created)
            {
                // 已在运行：再点一次图标视为“打开控制台”
                SidecarManager.OpenConsoleOrWarn();
                return;
            }

            Application.EnableVisualStyles();
            Application.SetCompatibleTextRenderingDefault(false);
            Application.Run(new TrayContext());
        }
    }
}