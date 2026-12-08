ALTER TABLE users ADD COLUMN enabled TINYINT(1) NOT NULL DEFAULT 1;

ALTER TABLE clients ADD COLUMN owner_id BIGINT NOT NULL DEFAULT 0;
CREATE INDEX idx_clients_owner ON clients(owner_id);

CREATE TABLE IF NOT EXISTS user_client_access (
    user_id    BIGINT      NOT NULL,
    client_id  VARCHAR(36) NOT NULL,
    created_at BIGINT      NOT NULL,
    PRIMARY KEY (user_id, client_id),
    KEY idx_user_client_access_client (client_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;