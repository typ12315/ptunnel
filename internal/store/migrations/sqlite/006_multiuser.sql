-- 多用户与数据归属
-- 管理面账号：enabled 用于禁用普通用户
ALTER TABLE users ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1;

-- 内网客户端归属：0 表示系统/历史数据（仅 admin 可见）
ALTER TABLE clients ADD COLUMN owner_id INTEGER NOT NULL DEFAULT 0;
CREATE INDEX IF NOT EXISTS idx_clients_owner ON clients(owner_id);

-- admin 给普通用户授权的内网客户端（用户端不需要授权，普通用户可管理全部用户端）
CREATE TABLE IF NOT EXISTS user_client_access (
    user_id    INTEGER NOT NULL,
    client_id  TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    PRIMARY KEY (user_id, client_id)
);
CREATE INDEX IF NOT EXISTS idx_user_client_access_client ON user_client_access(client_id);