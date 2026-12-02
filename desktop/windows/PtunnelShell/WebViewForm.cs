using System;
using System.Drawing;
using System.IO;
using System.Windows.Forms;
using Microsoft.Web.WebView2.Core;
using Microsoft.Web.WebView2.WinForms;

namespace PtunnelShell
{
    /// <summary>
    /// 用 WebView2 承载本地 Vue 控制台，避免把浏览器标签页暴露给用户。
    /// 缺少 WebView2 Runtime 时自动回退到系统浏览器，保证仍可使用。
    /// </summary>
    internal sealed class WebViewForm : Form
    {
        private readonly string url;
        private readonly WebView2 webView;
        private bool initialized;
        private bool allowClose;

        public WebViewForm(string url)
        {
            this.url = url;

            Text = "PortTunnel 控制台";
            StartPosition = FormStartPosition.CenterScreen;
            Size = new Size(1100, 760);
            MinimumSize = new Size(860, 600);
            Icon = SystemIcons.Application;

            webView = new WebView2();
            webView.Dock = DockStyle.Fill;
            Controls.Add(webView);

            Shown += OnShown;
            FormClosing += OnFormClosing;
        }

        /// <summary>退出外壳时允许真正关闭窗口。</summary>
        public void CloseForExit()
        {
            allowClose = true;
            Close();
        }

        private async void OnShown(object sender, EventArgs e)
        {
            if (initialized)
            {
                return;
            }
            initialized = true;

            try
            {
                string dataDir = Path.Combine(
                    Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                    "PtunnelShell",
                    "WebView2");
                Directory.CreateDirectory(dataDir);

                CoreWebView2Environment environment =
                    await CoreWebView2Environment.CreateAsync(null, dataDir, null);
                await webView.EnsureCoreWebView2Async(environment);

                CoreWebView2 core = webView.CoreWebView2;
                core.Settings.AreDevToolsEnabled = false;
                core.Settings.AreDefaultContextMenusEnabled = false;
                core.Settings.IsStatusBarEnabled = false;
                core.NavigationCompleted += OnNavigationCompleted;
                core.Navigate(url);

                SidecarManager.Log("WebView2 已启动，浏览器版本=" + core.Environment.BrowserVersionString);
            }
            catch (Exception ex)
            {
                SidecarManager.Log("WebView2 初始化失败：" + ex.Message);
                if (allowClose || IsDisposed)
                {
                    return;
                }
                MessageBox.Show(
                    this,
                    "当前系统无法启动内置浏览器（Microsoft Edge WebView2 运行时缺失或损坏）。\n" +
                    "已改用系统浏览器打开控制台。\n\n" + ex.Message,
                    "PortTunnel",
                    MessageBoxButtons.OK,
                    MessageBoxIcon.Warning);

                allowClose = true;
                Close();
                SidecarManager.OpenConsoleInBrowser();
            }
        }

        private void OnNavigationCompleted(object sender, CoreWebView2NavigationCompletedEventArgs e)
        {
            if (!e.IsSuccess)
            {
                SidecarManager.Log("WebView2 导航失败：" + e.WebErrorStatus);
            }
        }

        private void OnFormClosing(object sender, FormClosingEventArgs e)
        {
            // 用户点右上角关闭时只隐藏，托盘外壳继续运行。
            if (!allowClose && e.CloseReason == CloseReason.UserClosing)
            {
                e.Cancel = true;
                Hide();
            }
        }
    }
}