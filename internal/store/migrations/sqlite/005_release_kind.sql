-- 升级包区分客户端类型：agent（内网客户端）/ user（用户端）。
-- SQLite 不支持直接修改表级 UNIQUE 约束，只能重建表：同一版本可以分别为两类客户端各存一份包。
CREATE TABLE client_releases_new (
    id          TEXT PRIMARY KEY,
    kind        TEXT NOT NULL DEFAULT 'agent',
    version     TEXT NOT NULL,
    os          TEXT NOT NULL,
    arch        TEXT NOT NULL,
    filename    TEXT NOT NULL,
    size        INTEGER NOT NULL,
    sha256      TEXT NOT NULL,
    note        TEXT NOT NULL DEFAULT '',
    uploaded_at INTEGER NOT NULL,
    UNIQUE (version, os, arch, kind)
);

INSERT INTO client_releases_new(id, kind, version, os, arch, filename, size, sha256, note, uploaded_at)
    SELECT id, 'agent', version, os, arch, filename, size, sha256, note, uploaded_at FROM client_releases;

DROP TABLE client_releases;

ALTER TABLE client_releases_new RENAME TO client_releases;