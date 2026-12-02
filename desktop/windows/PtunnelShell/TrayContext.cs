using System;
using System.Diagnostics;
using System.Drawing;
using System.Threading;
using System.Windows.Forms;

namespace PtunnelShell
{
    internal sealed class TrayContext : ApplicationContext
    {
        private readonly NotifyIcon tray;
        private readonly SidecarManager sidecar;
        private readonly ToolStripMenuItem autoStartItem;
        private readonly EventWaitHandle showEvent;
        private readonly Control invoker;
        private readonly Thread showThread;
        private WebViewForm consoleForm;
        private volatile bool stopping;
        private bool openingConsole;

        public TrayContext(EventWaitHandle showEvent)
        {
            this.showEvent = showEvent;
            sidecar = new SidecarManager();

            // 用一个隐藏控件把“第二个实例请求显示控制台”的调用切回 UI 线程。
            invoker = new Control();
            invoker.CreateControl();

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

            showThread = new Thread(WatchShowEvent);
            showThread.IsBackground = true;
            showThread.Start();

            sidecar.Start();
        }

        private void WatchShowEvent()
        {
            while (true)
            {
                try
                {
                    showEvent.WaitOne();
                }
                catch (ObjectDisposedException)
                {
                    return;
                }

                if (stopping)
                {
                    return;
                }

                try
                {
                    invoker.BeginInvoke(new Action(ShowConsole));
                }
                catch (Exception)
                {
                    // 外壳正在退出，忽略这次请求
                    return;
                }
            }
        }

        private void OnOpenConsole(object sender, EventArgs e)
        {
            ShowConsole();
        }

        private void ShowConsole()
        {
            if (stopping || openingConsole)
            {
                return;
            }

            openingConsole = true;
            Cursor previous = Cursor.Current;
            Cursor.Current = Cursors.WaitCursor;
            try
            {
                sidecar.EnsureStarted();
                if (consoleForm == null || consoleForm.IsDisposed)
                {
                    try
                    {
                        consoleForm = new WebViewForm(SidecarManager.ConsoleUrl());
                    }
                    catch (Exception ex)
                    {
                        // WebView2 组件缺失时仍保证用户能打开控制台。
                        SidecarManager.Log("创建 WebView2 窗口失败：" + ex.Message);
                        SidecarManager.OpenConsoleInBrowser();
                        return;
                    }
                }
                if (!consoleForm.Visible)
                {
                    consoleForm.Show();
                }
                else
                {
                    if (consoleForm.WindowState == FormWindowState.Minimized)
                    {
                        consoleForm.WindowState = FormWindowState.Normal;
                    }
                    consoleForm.Activate();
                }
                consoleForm.BringToFront();
            }
            catch (Exception ex)
            {
                ShowBalloon("无法打开控制台：" + ex.Message, ToolTipIcon.Error);
            }
            finally
            {
                Cursor.Current = previous;
                openingConsole = false;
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
            stopping = true;
            try
            {
                showEvent.Set();
            }
            catch (Exception)
            {
                // 事件句柄可能已失效
            }
            if (showThread != null)
            {
                showThread.Join(1000);
            }

            if (consoleForm != null)
            {
                try
                {
                    consoleForm.CloseForExit();
                }
                catch (Exception)
                {
                    // 退出阶段忽略窗口关闭异常
                }
            }

            sidecar.Stop();
            tray.Visible = false;
            tray.Dispose();
            invoker.Dispose();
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