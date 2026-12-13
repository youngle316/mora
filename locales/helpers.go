package locales

import (
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
)

// IsChinese reports whether msgs formats in Chinese.
func (msgs Messages) IsChinese() bool {
	loc := msgs.locale
	if loc == "" {
		loc = i18n.Locale()
	}
	return strings.HasPrefix(strings.ToLower(loc), "zh")
}

// Weekday returns the localized weekday name for day.
func (msgs Messages) Weekday(day time.Time) string {
	loc := msgs.locale
	if loc == "" {
		loc = i18n.Locale()
	}
	names := i18n.Weekdays(loc, i18n.Wide, true)
	return names[day.Weekday()]
}

// MonthHeading formats a journal month header in the active locale.
func (msgs Messages) MonthHeading(day time.Time) string {
	if msgs.IsChinese() {
		return day.Format("2006 年 01 月")
	}
	return day.Format("Jan 2006")
}
