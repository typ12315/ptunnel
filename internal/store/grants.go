package store

// Grant 一条「代理 ↔ 用户端」授权，附带代理的展示信息（不含转发目标）。
type Grant struct {
	ProxyID    string `json:"proxy_id"`
	ClientID   string `json:"client_id"`
	Name       string `json:"name"`
	RemotePort int    `json:"remote_port"`
}

// ListGrantProxyIDs 返回某代理被授权给的用户端 ID 列表。
func (s *Store) ListGrantProxyIDs(proxyID string) ([]string, error) {
	rows, err := s.db.Query(`SELECT client_id FROM proxy_grants WHERE proxy_id = ? ORDER BY created_at ASC`, proxyID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]string, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// CountGrantsByProxy 返回每个代理被授权的用户端数量，用于列表展示。
func (s *Store) CountGrantsByProxy() (map[string]int, error) {
	rows, err := s.db.Query(`SELECT proxy_id, COUNT(1) FROM proxy_grants GROUP BY proxy_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]int)
	for rows.Next() {
		var id string
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// ListGrantsByClient 返回某用户端可用的代理（仅启用且已通过审批的）。
func (s *Store) ListGrantsByClient(clientID string) ([]Grant, error) {
	rows, err := s.db.Query(`SELECT g.proxy_id, g.client_id, p.name, p.remote_port
		FROM proxy_grants g JOIN proxies p ON p.id = g.proxy_id
		WHERE g.client_id = ? AND p.enabled = 1 AND p.approval = 'approved'
		ORDER BY p.remote_port ASC`, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Grant, 0)
	for rows.Next() {
		var g Grant
		if err := rows.Scan(&g.ProxyID, &g.ClientID, &g.Name, &g.RemotePort); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// ListGrantsByClientAll 返回某用户端的全部代理授权（含已停用/未审批的代理，用于管理界面）。
func (s *Store) ListGrantsByClientAll(clientID string) ([]Grant, error) {
	rows, err := s.db.Query(`SELECT g.proxy_id, g.client_id, p.name, p.remote_port
		FROM proxy_grants g JOIN proxies p ON p.id = g.proxy_id
		WHERE g.client_id = ?
		ORDER BY p.remote_port ASC`, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Grant, 0)
	for rows.Next() {
		var g Grant
		if err := rows.Scan(&g.ProxyID, &g.ClientID, &g.Name, &g.RemotePort); err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// AddGrant 为某用户端新增一条代理授权（幂等）。
func (s *Store) AddGrant(proxyID, clientID string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(1) FROM proxy_grants WHERE proxy_id = ? AND client_id = ?`,
		proxyID, clientID).Scan(&n); err != nil {
		_ = tx.Rollback()
		return err
	}
	if n == 0 {
		if _, err := tx.Exec(`INSERT INTO proxy_grants(proxy_id, client_id, created_at) VALUES (?, ?, ?)`,
			proxyID, clientID, nowMS()); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// DeleteGrant 删除某用户端的一条代理授权。
func (s *Store) DeleteGrant(proxyID, clientID string) error {
	_, err := s.db.Exec(`DELETE FROM proxy_grants WHERE proxy_id = ? AND client_id = ?`, proxyID, clientID)
	return err
}

// HasGrant 判断某用户端是否被授权访问某代理。
func (s *Store) HasGrant(clientID, proxyID string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM proxy_grants WHERE client_id = ? AND proxy_id = ?`,
		clientID, proxyID).Scan(&n)
	return n > 0, err
}

// SetGrants 全量替换某代理的授权用户端列表。
func (s *Store) SetGrants(proxyID string, clientIDs []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM proxy_grants WHERE proxy_id = ?`, proxyID); err != nil {
		_ = tx.Rollback()
		return err
	}
	now := nowMS()
	for _, cid := range clientIDs {
		if _, err := tx.Exec(`INSERT INTO proxy_grants(proxy_id, client_id, created_at) VALUES (?, ?, ?)`,
			proxyID, cid, now); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}

// DeleteGrantsByProxy 删除某代理的全部授权（代理被删除时调用）。
func (s *Store) DeleteGrantsByProxy(proxyID string) error {
	_, err := s.db.Exec(`DELETE FROM proxy_grants WHERE proxy_id = ?`, proxyID)
	return err
}
