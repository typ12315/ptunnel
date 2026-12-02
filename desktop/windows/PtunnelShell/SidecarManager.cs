using System;
using System.Diagnostics;
using System.IO;
using System.Net.Sockets;
using System.Threading;
using System.Windows.Forms;

namespace PtunnelShell
{
    /// <summary>
    /// 管理 ptunnel-user.exe 子进程：启动、崩溃后按退避重启、升级退出码处理。
    /// </summary>
    internal sealed class SidecarManager
    {
        public const int ConsolePort = 17890;
        private const int SupervisedRestartExitCode = 75; // 与 Go 端约定：要求外壳重启
        private const string SupervisedEnv = "PTUNNEL_SUPERVISED";

        private readonly object gate = new object();
        private Process process;
        private System.Threading.Timer restartTimer;
        private DateTime processStartedAt;
        private int backoffMs = 2000;
        private bool quitting;

        public SidecarManager()
        {
            Log("外壳启动，sidecar=" + SidecarPath());
        }

        public static string InstallDir()
        {
            return Path.GetDirectoryName(Application.ExecutablePath);
        }

        public static string SidecarPath()
        {
            return Path.Combine(InstallDir(), "ptunnel-user.exe");
        }

        public static string ConfigDir()
        {
            return Path.Combine(
                Environment.GetFolderPath(Environment.SpecialFolder.ApplicationData),
                "ptunnel-user");
        }

        public static string ConsoleUrl()
        {
            string url = "http://127.0.0.1:" + ConsolePort + "/";
            string token = ReadToken();
            if (!string.IsNullOrEmpty(token))
            {
                url = url + "?token=" + Uri.EscapeDataString(token);
            }
            return url;
        }

        /// <summary>第二个实例启动时调用：尽力打开已运行实例的控制台。</summary>
        public static void OpenConsoleOrWarn()
        {
            try
            {
                if (WaitForPort(3000))
                {
                    Process.Start(ConsoleUrl());
                    return;
                }
            }
            catch (Exception)
            {
                // 落到下面的提示
            }
            MessageBox.Show(
                "PortTunnel 已在运行，但本地控制台尚未就绪。请通过托盘图标打开控制台。",
                "PortTunnel",
                MessageBoxButtons.OK,
                MessageBoxIcon.Information);
        }

        public void Start()
        {
            lock (gate)
            {
                quitting = false;
                StartLocked();
            }
        }

        public void Restart()
        {
            StopProcess(true);
            lock (gate)
            {
                quitting = false;
                backoffMs = 2000;
                StartLocked();
            }
            if (!WaitForPort(10000))
            {
                throw new TimeoutException("隧道进程未在预期时间内启动，请查看配置目录下的日志");
            }
        }

        /// <summary>确保进程已启动且控制台可访问。</summary>
        public void EnsureStarted()
        {
            lock (gate)
            {
                if (!IsRunningLocked())
                {
                    StartLocked();
                }
            }
            if (!WaitForPort(10000))
            {
                throw new TimeoutException("本地控制台未就绪，请查看配置目录下的日志");
            }
        }

        public void Stop()
        {
            lock (gate)
            {
                quitting = true;
            }
            StopProcess(false);
        }

        private void StartLocked()
        {
            if (IsRunningLocked())
            {
                return;
            }
            string exe = SidecarPath();
            if (!File.Exists(exe))
            {
                Log("缺少 ptunnel-user.exe：" + exe);
                ScheduleRestart();
                return;
            }

            ProcessStartInfo psi = new ProcessStartInfo();
            psi.FileName = exe;
            psi.Arguments = "-console-addr 127.0.0.1:" + ConsolePort + " -no-browser -parent-pid " + Process.GetCurrentProcess().Id;
            psi.WorkingDirectory = InstallDir();
            psi.UseShellExecute = false;
            psi.CreateNoWindow = true;
            psi.EnvironmentVariables[SupervisedEnv] = "1";

            try
            {
                Process p = new Process();
                p.StartInfo = psi;
                p.EnableRaisingEvents = true;
                p.Exited += OnProcessExited;
                p.Start();
                process = p;
                processStartedAt = DateTime.UtcNow;
                Log("已启动 sidecar，pid=" + p.Id);
                // 进程稳定运行后把退避重置，避免一次崩溃后永久慢重启
                System.Threading.Timer reset = new System.Threading.Timer(delegate
                {
                    lock (gate)
                    {
                        if (!quitting && IsRunningLocked())
                        {
                            backoffMs = 2000;
                        }
                    }
                }, null, 30000, Timeout.Infinite);
            }
            catch (Exception ex)
            {
                Log("启动 sidecar 失败：" + ex.Message);
                ScheduleRestart();
            }
        }

        private void OnProcessExited(object sender, EventArgs e)
        {
            int code = 0;
            try
            {
                code = ((Process)sender).ExitCode;
            }
            catch (Exception)
            {
                // 进程对象可能已被释放，按普通退出处理
            }
            lock (gate)
            {
                process = null;
                if (quitting)
                {
                    return;
                }
            }
            Log("sidecar 退出，exitCode=" + code);
            if (code == SupervisedRestartExitCode)
            {
                // 在线升级：立即由外壳拉起新版本，避免与自替换逻辑重复启动
                ScheduleRestart(300);
                return;
            }
            ScheduleRestart();
        }

        private void ScheduleRestart()
        {
            lock (gate)
            {
                int delay = backoffMs;
                if (backoffMs < 30000)
                {
                    backoffMs = backoffMs * 2;
                }
                ScheduleRestartLocked(delay);
            }
        }

        private void ScheduleRestart(int delayMs)
        {
            lock (gate)
            {
                ScheduleRestartLocked(delayMs);
            }
        }

        private void ScheduleRestartLocked(int delayMs)
        {
            if (quitting)
            {
                return;
            }
            if (restartTimer != null)
            {
                restartTimer.Dispose();
            }
            restartTimer = new System.Threading.Timer(delegate
            {
                lock (gate)
                {
                    restartTimer = null;
                    if (quitting || IsRunningLocked())
                    {
                        return;
                    }
                    StartLocked();
                }
            }, null, delayMs, Timeout.Infinite);
        }

        private bool IsRunningLocked()
        {
            try
            {
                return process != null && !process.HasExited;
            }
            catch (Exception)
            {
                return false;
            }
        }

        private void StopProcess(bool keepAlive)
        {
            Process p;
            lock (gate)
            {
                if (restartTimer != null)
                {
                    restartTimer.Dispose();
                    restartTimer = null;
                }
                p = process;
                process = null;
                if (!keepAlive)
                {
                    quitting = true;
                }
            }
            if (p == null)
            {
                return;
            }
            try
            {
                if (!p.HasExited)
                {
                    p.Kill();
                    p.WaitForExit(3000);
                }
            }
            catch (Exception ex)
            {
                Log("停止 sidecar 失败：" + ex.Message);
            }
            Log("sidecar 已停止");
        }

        public static bool WaitForPort(int timeoutMs)
        {
            DateTime deadline = DateTime.UtcNow.AddMilliseconds(timeoutMs);
            while (DateTime.UtcNow < deadline)
            {
                if (ProbePort(300))
                {
                    return true;
                }
                Thread.Sleep(150);
            }
            return false;
        }

        private static bool ProbePort(int timeoutMs)
        {
            TcpClient client = new TcpClient();
            try
            {
                IAsyncResult ar = client.BeginConnect("127.0.0.1", ConsolePort, null, null);
                if (!ar.AsyncWaitHandle.WaitOne(timeoutMs))
                {
                    return false;
                }
                client.EndConnect(ar);
                return true;
            }
            catch (Exception)
            {
                return false;
            }
            finally
            {
                client.Close();
            }
        }

        public static string ReadToken()
        {
            string path = Path.Combine(ConfigDir(), "console.token");
            for (int i = 0; i < 20; i++)
            {
                try
                {
                    if (File.Exists(path))
                    {
                        string token = File.ReadAllText(path).Trim();
                        if (token.Length > 0)
                        {
                            return token;
                        }
                    }
                }
                catch (Exception)
                {
                    // 文件可能正被写入，稍后重试
                }
                Thread.Sleep(100);
            }
            return "";
        }

        public static void Log(string message)
        {
            try
            {
                string dir = Path.Combine(
                    Environment.GetFolderPath(Environment.SpecialFolder.LocalApplicationData),
                    "PtunnelShell");
                Directory.CreateDirectory(dir);
                string line = DateTime.Now.ToString("yyyy-MM-dd HH:mm:ss") + " " + message + Environment.NewLine;
                File.AppendAllText(Path.Combine(dir, "shell.log"), line);
            }
            catch (Exception)
            {
                // 日志失败不影响主流程
            }
        }
    }
}