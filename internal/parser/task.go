package parser

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// TaskMeta represents parsed task fields extracted from a block or quick-capture line.
type TaskMeta struct {
	IsTask   bool
	Status   string // "todo" or "done"
	Priority int    // 0 (none), 1 (P1), 2 (P2), 3 (P3)
	Due      string // YYYY-MM-DD or ""
	Title    string // display title stripped of leading TODO/DONE and trailing metadata tokens
}

var (
	reISODate  = regexp.MustCompile(`(?i)\b(\d{4}-\d{2}-\d{2})\b`)
	rePriority = regexp.MustCompile(`(?i)(?:^|\s)(p[1-3])(?:\s|$)`)
	reNextDay  = regexp.MustCompile(`(?i)(?:^|\s)(next\s+(?:mon|monday|tue|tues|tuesday|wed|wednesday|thu|thur|thurs|thursday|fri|friday|sat|saturday|sun|sunday))(?:\s|$)`)
	reWordDue  = regexp.MustCompile(`(?i)(?:^|\s)(today|tomorrow|tmr|今天|明天|后天)(?:\s|$)`)
)

// ParseBlockTask inspects an outliner block's content to determine whether it is a task
// (TODO / DONE / [ ] / [x]) and extracts its status, priority (p1-p3), and due date.
func ParseBlockTask(content string, now time.Time) TaskMeta {
	trimmed := strings.TrimSpace(content)
	if trimmed == "" {
		return TaskMeta{}
	}

	var status, rest string
	switch {
	case hasPrefixFold(trimmed, "TODO "):
		status, rest = "todo", strings.TrimSpace(trimmed[5:])
	case strings.EqualFold(trimmed, "TODO"):
		status, rest = "todo", ""
	case hasPrefixFold(trimmed, "DONE "):
		status, rest = "done", strings.TrimSpace(trimmed[5:])
	case strings.EqualFold(trimmed, "DONE"):
		status, rest = "done", ""
	case strings.HasPrefix(trimmed, "[ ] "):
		status, rest = "todo", strings.TrimSpace(trimmed[4:])
	case strings.HasPrefix(trimmed, "[x] "), strings.HasPrefix(trimmed, "[X] "):
		status, rest = "done", strings.TrimSpace(trimmed[4:])
	case strings.HasPrefix(trimmed, "- [ ] "):
		status, rest = "todo", strings.TrimSpace(trimmed[6:])
	case strings.HasPrefix(trimmed, "- [x] "), strings.HasPrefix(trimmed, "- [X] "):
		status, rest = "done", strings.TrimSpace(trimmed[6:])
	default:
		return TaskMeta{}
	}

	prio, due, clean := extractTaskModifiers(rest, now)
	return TaskMeta{
		IsTask:   true,
		Status:   status,
		Priority: prio,
		Due:      due,
		Title:    clean,
	}
}

// ParseQuickTask parses a natural-language task capture line (without requiring "TODO " prefix),
// e.g. "实现 FTS5 中文索引 next Fri p1".
func ParseQuickTask(input string, now time.Time) TaskMeta {
	trimmed := strings.TrimSpace(input)
	if trimmed == "" {
		return TaskMeta{}
	}
	if m := ParseBlockTask(trimmed, now); m.IsTask {
		return m
	}
	prio, due, clean := extractTaskModifiers(trimmed, now)
	return TaskMeta{
		IsTask:   true,
		Status:   "todo",
		Priority: prio,
		Due:      due,
		Title:    clean,
	}
}

// FormatTaskBlock converts a parsed TaskMeta into a canonical outliner block string.
func FormatTaskBlock(m TaskMeta) string {
	prefix := "TODO"
	if m.Status == "done" {
		prefix = "DONE"
	}
	parts := []string{prefix}
	if strings.TrimSpace(m.Title) != "" {
		parts = append(parts, strings.TrimSpace(m.Title))
	}
	if m.Priority >= 1 && m.Priority <= 3 {
		parts = append(parts, fmt.Sprintf("p%d", m.Priority))
	}
	if m.Due != "" {
		parts = append(parts, m.Due)
	}
	return strings.Join(parts, " ")
}

// ToggleBlockTaskContent flips a task block between TODO and DONE while preserving its text.
func ToggleBlockTaskContent(content string) string {
	lead := content[:len(content)-len(strings.TrimLeft(content, " \t"))]
	trimmed := strings.TrimLeft(content, " \t")
	switch {
	case hasPrefixFold(trimmed, "TODO "):
		return lead + "DONE " + trimmed[5:]
	case strings.EqualFold(trimmed, "TODO"):
		return lead + "DONE"
	case hasPrefixFold(trimmed, "DONE "):
		return lead + "TODO " + trimmed[5:]
	case strings.EqualFold(trimmed, "DONE"):
		return lead + "TODO"
	case strings.HasPrefix(trimmed, "[ ] "):
		return lead + "[x] " + trimmed[4:]
	case strings.HasPrefix(trimmed, "[x] "), strings.HasPrefix(trimmed, "[X] "):
		return lead + "[ ] " + trimmed[4:]
	case strings.HasPrefix(trimmed, "- [ ] "):
		return lead + "- [x] " + trimmed[6:]
	case strings.HasPrefix(trimmed, "- [x] "), strings.HasPrefix(trimmed, "- [X] "):
		return lead + "- [ ] " + trimmed[6:]
	default:
		return content
	}
}

func extractTaskModifiers(s string, now time.Time) (prio int, due string, clean string) {
	if now.IsZero() {
		now = time.Now()
	}
	work := " " + s + " "

	// Priority: p1 / p2 / p3
	if m := rePriority.FindStringSubmatchIndex(work); m != nil {
		token := strings.ToLower(work[m[2]:m[3]])
		switch token {
		case "p1":
			prio = 1
		case "p2":
			prio = 2
		case "p3":
			prio = 3
		}
		work = work[:m[2]] + work[m[3]:]
	}

	// Explicit ISO date: YYYY-MM-DD
	if m := reISODate.FindStringSubmatchIndex(work); m != nil {
		cand := work[m[2]:m[3]]
		if _, err := time.Parse("2006-01-02", cand); err == nil {
			due = cand
			work = work[:m[2]] + work[m[3]:]
		}
	}

	// "next Fri" / "next Monday"
	if due == "" {
		if m := reNextDay.FindStringSubmatchIndex(work); m != nil {
			phrase := strings.ToLower(strings.TrimSpace(work[m[2]:m[3]]))
			fields := strings.Fields(phrase)
			if len(fields) == 2 {
				if wd, ok := parseWeekday(fields[1]); ok {
					due = nextWeekday(now, wd).Format("2006-01-02")
					work = work[:m[2]] + work[m[3]:]
				}
			}
		}
	}

	// "today" / "tomorrow" / "今天" / "明天" / "后天"
	if due == "" {
		if m := reWordDue.FindStringSubmatchIndex(work); m != nil {
			word := strings.ToLower(work[m[2]:m[3]])
			switch word {
			case "today", "今天":
				due = now.Format("2006-01-02")
			case "tomorrow", "tmr", "明天":
				due = now.AddDate(0, 0, 1).Format("2006-01-02")
			case "后天":
				due = now.AddDate(0, 0, 2).Format("2006-01-02")
			}
			work = work[:m[2]] + work[m[3]:]
		}
	}

	clean = strings.Join(strings.Fields(work), " ")
	return prio, due, clean
}

func parseWeekday(s string) (time.Weekday, bool) {
	switch s {
	case "sun", "sunday":
		return time.Sunday, true
	case "mon", "monday":
		return time.Monday, true
	case "tue", "tues", "tuesday":
		return time.Tuesday, true
	case "wed", "wednesday":
		return time.Wednesday, true
	case "thu", "thur", "thurs", "thursday":
		return time.Thursday, true
	case "fri", "friday":
		return time.Friday, true
	case "sat", "saturday":
		return time.Saturday, true
	default:
		return 0, false
	}
}

func nextWeekday(from time.Time, target time.Weekday) time.Time {
	diff := (int(target) - int(from.Weekday()) + 7) % 7
	if diff == 0 {
		diff = 7
	}
	return from.AddDate(0, 0, diff)
}

func hasPrefixFold(s, prefix string) bool {
	if len(s) < len(prefix) {
		return false
	}
	return strings.EqualFold(s[:len(prefix)], prefix)
}
