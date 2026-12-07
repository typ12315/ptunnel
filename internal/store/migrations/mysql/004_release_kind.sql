-- 升级包区分客户端类型：agent（内网客户端）/ user（用户端）。
ALTER TABLE client_releases
    ADD COLUMN kind VARCHAR(16) NOT NULL DEFAULT 'agent' AFTER id,
    DROP INDEX uk_release_version,
    ADD UNIQUE KEY uk_release_version (version, os, arch, kind);