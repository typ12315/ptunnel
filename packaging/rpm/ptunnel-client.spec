%{!?ptunnel_version:%global ptunnel_version 0.6.0}

Name:           ptunnel-client
Version:        %{ptunnel_version}
Release:        1%{?dist}
Summary:        PortTunnel 房联OPS
License:        Proprietary
URL:            https://github.com/typ12315/ptunnel
Source0:        ptunnel-client
Source1:        client.yaml
Source2:        ptunnel-client.service
AutoReqProv:    no
Requires(pre):  shadow-utils

%global debug_package %{nil}
%global __strip /bin/true
%global __os_install_post %{nil}
%{!?_unitdir:%global _unitdir /usr/lib/systemd/system}

%description
PortTunnel 客户端部署在内网机器上。

安装位置：
  - 二进制：/usr/bin/ptunnel-client
  - 配置：  /etc/ptunnel/client.yaml
  - 数据：  /usr/local/share/ptunnel（证书、密钥等运行数据）
  - 服务：  /usr/lib/systemd/system/ptunnel-client.service

%prep

%build

%install
rm -rf %{buildroot}
install -d -m 0755 %{buildroot}%{_bindir}
install -m 0755 %{SOURCE0} %{buildroot}%{_bindir}/ptunnel-client
install -d -m 0755 %{buildroot}%{_sysconfdir}/ptunnel
install -m 0640 %{SOURCE1} %{buildroot}%{_sysconfdir}/ptunnel/client.yaml
install -d -m 0755 %{buildroot}%{_unitdir}
install -m 0644 %{SOURCE2} %{buildroot}%{_unitdir}/ptunnel-client.service
install -d -m 0750 %{buildroot}/usr/local/share/ptunnel

%pre
getent group ptunnel >/dev/null 2>&1 || groupadd -r ptunnel
getent passwd ptunnel >/dev/null 2>&1 || useradd -r -g ptunnel -d /usr/local/share/ptunnel -s /sbin/nologin -c "PortTunnel Client" ptunnel
exit 0

%post
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload >/dev/null 2>&1 || :
  systemctl enable ptunnel-client.service >/dev/null 2>&1 || :
fi
cat <<'EOM'
ptunnel-client 已安装。
1) 编辑 /etc/ptunnel/client.yaml，填写 server.addr、server.name 与 server.enroll_token；
2) 数据目录 /usr/local/share/ptunnel 由 ptunnel 用户读写，用于保存 ca.pem / client.crt / client.key；
3) 执行 systemctl restart ptunnel-client 启动服务。
EOM
exit 0

%preun
if [ "$1" -eq 0 ] && [ -d /run/systemd/system ]; then
  systemctl disable --now ptunnel-client.service >/dev/null 2>&1 || :
fi
exit 0

%postun
if [ -d /run/systemd/system ]; then
  systemctl daemon-reload >/dev/null 2>&1 || :
fi
exit 0

%files
%attr(0755,root,root) %{_bindir}/ptunnel-client
%dir %attr(0755,root,root) %{_sysconfdir}/ptunnel
%config(noreplace) %attr(0640,root,ptunnel) %{_sysconfdir}/ptunnel/client.yaml
%attr(0644,root,root) %{_unitdir}/ptunnel-client.service
%dir %attr(0750,ptunnel,ptunnel) /usr/local/share/ptunnel

%changelog
* Tue Dec 08 2026 PortTunnel <dev@example.com> - 0.6.0-1
- 新增 ptunnel-client RPM 打包