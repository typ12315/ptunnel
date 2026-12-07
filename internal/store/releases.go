package store

import (
	"database/sql"
	"time"
)

// 升级包适用的客户端类型。
const (
	ReleaseKindAgent = "agent" // 内网客户端
	ReleaseKindUser  = "user"  // 用户端
)

// ClientRelease 一个可供在线升级下发的客户端二进制包。
type ClientRelease struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"` // agent / user
	Version    string    `json:"version"`
	OS         string    `json:"os"`
	Arch       string    `json:"arch"`
	Filename   string    `json:"filename"`
	Size       int64     `json:"size"`
	SHA256     string    `json:"sha256"`
	Note       string    `json:"note"`
	UploadedAt time.Time `json:"uploaded_at"`
}

const releaseCols = `id, kind, version, os, arch, filename, size, sha256, note, uploaded_at`

func scanRelease(sc interface {
	Scan(dest ...any) error
}) (*ClientRelease, error) {
	var r ClientRelease
	var uploaded int64
	if err := sc.Scan(&r.ID, &r.Kind, &r.Version, &r.OS, &r.Arch, &r.Filename, &r.Size, &r.SHA256, &r.Note, &uploaded); err != nil {
		return nil, err
	}
	r.UploadedAt = time.UnixMilli(uploaded)
	return &r, nil
}

// ListReleases 返回升级包（按上传时间倒序）；kind 为空表示不过滤。
func (s *Store) ListReleases(kind string) ([]*ClientRelease, error) {
	q := `SELECT ` + releaseCols + ` FROM client_releases`
	args := []any{}
	if kind != "" {
		q += ` WHERE kind = ?`
		args = append(args, kind)
	}
	q += ` ORDER BY uploaded_at DESC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*ClientRelease
	for rows.Next() {
		r, err := scanRelease(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// GetRelease 按 ID 查询升级包。
func (s *Store) GetRelease(id string) (*ClientRelease, error) {
	r, err := scanRelease(s.db.QueryRow(`SELECT `+releaseCols+` FROM client_releases WHERE id = ?`, id))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return r, err
}

// FindRelease 按 类型+版本+系统+架构 查询升级包（用于上传时的重名校验）。
func (s *Store) FindRelease(kind, version, osName, arch string) (*ClientRelease, error) {
	r, err := scanRelease(s.db.QueryRow(
		`SELECT `+releaseCols+` FROM client_releases WHERE kind = ? AND version = ? AND os = ? AND arch = ?`,
		kind, version, osName, arch))
	if err == sql.ErrNoRows {
		return nil, nil
	}
	return r, err
}

// CreateRelease 写入升级包记录。
func (s *Store) CreateRelease(r *ClientRelease) error {
	now := nowMS()
	_, err := s.db.Exec(`INSERT INTO client_releases(id, kind, version, os, arch, filename, size, sha256, note, uploaded_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.Kind, r.Version, r.OS, r.Arch, r.Filename, r.Size, r.SHA256, r.Note, now)
	if err == nil {
		r.UploadedAt = time.UnixMilli(now)
	}
	return err
}

// DeleteRelease 删除升级包记录。
func (s *Store) DeleteRelease(id string) error {
	_, err := s.db.Exec(`DELETE FROM client_releases WHERE id = ?`, id)
	return err
}