package store

import (
	"database/sql"
	"time"
)

// URLMeta stores cached link preview metadata fetched in the background.
type URLMeta struct {
	URL         string
	Title       string
	Description string
	SiteName    string
	Author      string
	ImageURL    string
	ImageData   []byte
	FaviconData []byte
	Status      string // "ok" | "failed"
	FetchedAt   int64
}

// GetURLMeta retrieves cached metadata for rawURL.
func (s *Store) GetURLMeta(rawURL string) (URLMeta, bool, error) {
	var m URLMeta
	err := s.db.QueryRow(`
		SELECT url, title, description, site_name, author, image_url, image_data, favicon_data, status, fetched_at
		FROM url_meta WHERE url = ?
	`, rawURL).Scan(
		&m.URL, &m.Title, &m.Description, &m.SiteName, &m.Author,
		&m.ImageURL, &m.ImageData, &m.FaviconData, &m.Status, &m.FetchedAt,
	)
	if err == sql.ErrNoRows {
		return URLMeta{}, false, nil
	}
	if err != nil {
		return URLMeta{}, false, err
	}
	return m, true, nil
}

// UpsertURLMeta inserts or updates cached link metadata in SQLite.
func (s *Store) UpsertURLMeta(m URLMeta) error {
	if m.FetchedAt == 0 {
		m.FetchedAt = time.Now().UnixMilli()
	}
	if m.Status == "" {
		m.Status = "ok"
	}
	_, err := s.db.Exec(`
		INSERT INTO url_meta (url, title, description, site_name, author, image_url, image_data, favicon_data, status, fetched_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(url) DO UPDATE SET
			title = excluded.title,
			description = excluded.description,
			site_name = excluded.site_name,
			author = excluded.author,
			image_url = excluded.image_url,
			image_data = excluded.image_data,
			favicon_data = excluded.favicon_data,
			status = excluded.status,
			fetched_at = excluded.fetched_at
	`, m.URL, m.Title, m.Description, m.SiteName, m.Author, m.ImageURL, m.ImageData, m.FaviconData, m.Status, m.FetchedAt)
	return err
}

// ListAllURLMeta loads all cached URL metadata rows into memory for O(1) UI lookup.
func (s *Store) ListAllURLMeta() (map[string]URLMeta, error) {
	rows, err := s.db.Query(`
		SELECT url, title, description, site_name, author, image_url, image_data, favicon_data, status, fetched_at
		FROM url_meta
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := map[string]URLMeta{}
	for rows.Next() {
		var m URLMeta
		if err := rows.Scan(
			&m.URL, &m.Title, &m.Description, &m.SiteName, &m.Author,
			&m.ImageURL, &m.ImageData, &m.FaviconData, &m.Status, &m.FetchedAt,
		); err != nil {
			return nil, err
		}
		out[m.URL] = m
	}
	return out, rows.Err()
}
