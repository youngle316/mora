package store

import (
	"fmt"
	"time"

	"github.com/yanglele/mora/internal/parser"
)

// TaskItem is a cross-page task aggregated from blocks with task_status != NULL.
type TaskItem struct {
	BlockID      string
	PageID       string
	PageTitle    string
	IsJournal    bool
	ParentText   string
	Content      string
	Title        string
	Status       string // "todo" | "done"
	Priority     int    // 0 | 1 | 2 | 3
	Due          string // YYYY-MM-DD or ""
	UpdatedAt    int64
}

// ListTasks returns all task blocks across the database. statusFilter may be "", "todo", or "done".
func (s *Store) ListTasks(statusFilter string) ([]TaskItem, error) {
	query := `
		SELECT b.id,
		       b.page_id,
		       p.title,
		       p.is_journal,
		       COALESCE(parent.content, ''),
		       b.content,
		       b.task_status,
		       COALESCE(b.task_prio, 0),
		       COALESCE(b.task_due, ''),
		       b.updated_at
		FROM blocks b
		JOIN pages p ON p.id = b.page_id
		LEFT JOIN blocks parent ON parent.id = b.parent_id
		WHERE b.task_status IS NOT NULL
		  AND b.deleted_at = 0
		  AND p.deleted_at = 0
	`
	var args []any
	if statusFilter != "" {
		query += ` AND b.task_status = ?`
		args = append(args, statusFilter)
	}
	query += `
		ORDER BY
		  CASE WHEN b.task_due IS NULL OR b.task_due = '' THEN 1 ELSE 0 END ASC,
		  b.task_due ASC,
		  CASE WHEN b.task_prio IS NULL OR b.task_prio = 0 THEN 9 ELSE b.task_prio END ASC,
		  b.updated_at DESC
	`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	now := time.Now()
	var out []TaskItem
	for rows.Next() {
		var item TaskItem
		var isJ int
		if err := rows.Scan(
			&item.BlockID, &item.PageID, &item.PageTitle, &isJ,
			&item.ParentText, &item.Content, &item.Status,
			&item.Priority, &item.Due, &item.UpdatedAt,
		); err != nil {
			return nil, err
		}
		item.IsJournal = isJ != 0
		meta := parser.ParseBlockTask(item.Content, now)
		item.Title = meta.Title
		if item.Title == "" {
			item.Title = item.Content
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// ToggleTask flips a block's TODO/DONE state in SQLite and returns the updated content.
func (s *Store) ToggleTask(blockID string) (string, error) {
	var content string
	if err := s.db.QueryRow(`SELECT content FROM blocks WHERE id = ?`, blockID).Scan(&content); err != nil {
		return "", fmt.Errorf("load task block %q: %w", blockID, err)
	}
	next := parser.ToggleBlockTaskContent(content)
	if next == content {
		return content, nil
	}
	if err := s.UpdateBlockContent(blockID, next); err != nil {
		return "", err
	}
	return next, nil
}

// CountDueOrOverdueOpenTasks counts open tasks due on or before today (for sidebar badge).
func (s *Store) CountDueOrOverdueOpenTasks(today string) (int, error) {
	var n int
	err := s.db.QueryRow(`
		SELECT COUNT(*)
		FROM blocks
		WHERE deleted_at = 0
		  AND task_status = 'todo'
		  AND task_due IS NOT NULL
		  AND task_due != ''
		  AND task_due <= ?
	`, today).Scan(&n)
	return n, err
}

func taskColumnValues(content string, now time.Time) (status any, prio any, due any) {
	meta := parser.ParseBlockTask(content, now)
	if !meta.IsTask {
		return nil, nil, nil
	}
	status = meta.Status
	if meta.Priority > 0 {
		prio = meta.Priority
	}
	if meta.Due != "" {
		due = meta.Due
	}
	return status, prio, due
}
