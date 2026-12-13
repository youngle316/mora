package store

import "database/sql"

// GetPref returns the stored preference value for key, or defaultVal if absent.
func (s *Store) GetPref(key, defaultVal string) string {
	var val string
	err := s.db.QueryRow(`SELECT value FROM app_prefs WHERE key = ?`, key).Scan(&val)
	if err == sql.ErrNoRows || err != nil {
		return defaultVal
	}
	return val
}

// SetPref persists key=value into app_prefs.
func (s *Store) SetPref(key, value string) error {
	_, err := s.db.Exec(
		`INSERT INTO app_prefs (key, value) VALUES (?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`,
		key, value,
	)
	return err
}
