using System;
using System.Diagnostics;
using System.Drawing;
using System.Windows.Forms;

namespace PtunnelShell
{
    internal sealed class TrayContext : ApplicationContext
    {
        private readonly NotifyIcon tray;
        private readonly SidecarManager sidecar;
        private readonly ToolStripMenuItem autoStartItem;
        public TrayContext()
        {
            sidecar = new SidecarManager();
            tray = new NotifyIcon();
            tray.Icon = SystemIcons.Application;
            tray.Text = "PortTunnel 用户端";
            tray.Visible = true;

            ContextMenuStrip menu = new ContextMenuStrip();
            menu.Items.Add("打开控制台", null, OnOpenConsole);
            menu.Items.Add("重启隧道", null, OnRestart);
            menu.Items.Add("打开配置目录", null, OnOpenConfigDir);

            autoStartItem = new ToolStripMenuItem("开机自动启动");
            autoStartItem.CheckOnClick = true;
            autoStartItem.Checked = AutoStart.IsEnabled();
            autoStartItem.Click += OnToggleAutoStart;
            menu.Items.Add(autoStartItem);

            menu.Items.Add(new ToolStripSeparator());
            menu.Items.Add("退出", null, OnExit);
            tray.ContextMenuStrip = menu;
            tray.DoubleClick += OnOpenConsole;

            sidecar.Start();
        }

        private void OnOpenConsole(object sender, EventArgs e)
        {
            try
            {
                sidecar.EnsureStarted();
                string url = SidecarManager.ConsoleUrl();
                Process.Start(url);
            }
            catch (Exception ex)
            {
                ShowBalloon("无法打开控制台：" + ex.Message, ToolTipIcon.Error);
            }
        }

        private void OnRestart(object sender, EventArgs e)
        {
            try
            {
                sidecar.Restart();
                ShowBalloon("隧道进程已重启", ToolTipIcon.Info);
            }
            catch (Exception ex)
            {
                ShowBalloon("重启失败：" + ex.Message, ToolTipIcon.Error);
            }
        }

        private void OnOpenConfigDir(object sender, EventArgs e)
        {
            try
            {
                string dir = SidecarManager.ConfigDir();
                System.IO.Directory.CreateDirectory(dir);
                Process.Start("explorer.exe", "\"" + dir + "\"");
            }
            catch (Exception ex)
            {
                ShowBalloon("无法打开配置目录：" + ex.Message, ToolTipIcon.Error);
            }
        }

        private void OnToggleAutoStart(object sender, EventArgs e)
        {
            try
            {
                AutoStart.SetEnabled(autoStartItem.Checked);
            }
            catch (Exception ex)
            {
                autoStartItem.Checked = AutoStart.IsEnabled();
                ShowBalloon("设置开机启动失败：" + ex.Message, ToolTipIcon.Error);
            }
        }

        private void OnExit(object sender, EventArgs e)
        {
            sidecar.Stop();
            tray.Visible = false;
            tray.Dispose();
            ExitThread();
        }

        private void ShowBalloon(string text, ToolTipIcon icon)
        {
            tray.BalloonTipTitle = "PortTunnel";
            tray.BalloonTipText = text;
            tray.BalloonTipIcon = icon;
            tray.ShowBalloonTip(4000);
        }
    }
}