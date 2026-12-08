package store

// ListUserClientAccess 返回 admin 授权给某用户的客户端 ID 列表。
func (s *Store) ListUserClientAccess(userID int64) ([]string, error) {
	rows, err := s.db.Query(`SELECT client_id FROM user_client_access WHERE user_id = ? ORDER BY created_at ASC`, userID)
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

// SetUserClientAccess 全量替换某用户被授权的客户端列表。
func (s *Store) SetUserClientAccess(userID int64, clientIDs []string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM user_client_access WHERE user_id = ?`, userID); err != nil {
		_ = tx.Rollback()
		return err
	}
	now := nowMS()
	for _, cid := range clientIDs {
		if _, err := tx.Exec(`INSERT INTO user_client_access(user_id, client_id, created_at) VALUES (?, ?, ?)`,
			userID, cid, now); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}