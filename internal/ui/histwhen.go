package ui

import (
	"time"

	wui "github.com/egoist/mygo/ui"

	"github.com/lemoeade/grove/internal/app"
	"github.com/lemoeade/grove/internal/git"
	"github.com/lemoeade/grove/internal/i18n"
)

// 这个文件是历史里的时间怎么写：日期段头、行尾、卡片里的，和跟着时钟走的"今天""3 分钟前"。

// today 是今天的零点，跟着时钟走：过了零点跳一次，"今天""昨天"的段头和行尾时间都跟上。
func today() *wui.Memo[time.Time] {
	h := hook()
	return read(func() time.Time {
		now := time.Now()
		day := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.Local)
		h.wakeIn(day.AddDate(0, 0, 1).Sub(now))
		return day
	})
}

// agoNow 是 git.Ago(t)（"3 分钟前"），跟着时钟走。在 read 的函数里调。
func agoNow(t time.Time) string {
	followAgo(t)
	return git.Ago(t)
}

// followAgo 让读了 git.Ago(t) 的地方到了该换字的时候再读一遍（满一天的不管：日子、月份换的时候早有别的事跳过了）。
func followAgo(t time.Time) {
	step := time.Minute
	d := time.Since(t)
	if d >= time.Hour {
		step = time.Hour
	}
	if !t.IsZero() && d < 24*time.Hour {
		hook().wakeIn(step - d%step)
	}
}

// dayLabel 是卡片信息行里的日子："今天""昨天""11 月 3 日"，不是今年的带年份。
func dayLabel(d, now time.Time) string {
	d, now = d.Local(), now.Local()
	switch {
	case app.SameDay(d, now):
		return i18n.T("今天")
	case app.SameDay(d, now.AddDate(0, 0, -1)):
		return i18n.T("昨天")
	case d.Year() == now.Year():
		return i18n.Tf("%d 月 %d 日", int(d.Month()), d.Day())
	}
	return i18n.Tf("%d 年 %d 月 %d 日", d.Year(), int(d.Month()), d.Day())
}

// groupLabel 是日期段头的字（app.Bucket 的段）："今天""昨天""本周""上周""本月"，再早的"10 月"，不是今年的"2025 年 10 月"。
func groupLabel(d, now time.Time) string {
	b, start := app.Bucket(d, now)
	switch b {
	case 0:
		return i18n.T("今天")
	case 1:
		return i18n.T("昨天")
	case 2:
		return i18n.T("本周")
	case 3:
		return i18n.T("上周")
	case 4:
		return i18n.T("本月")
	}
	switch {
	case i18n.Lang() == "en" && start.Year() == now.Year():
		return start.Format("January")
	case i18n.Lang() == "en":
		return start.Format("January 2006")
	case start.Year() == now.Year():
		return i18n.Tf("%d 月", int(start.Month()))
	}
	return i18n.Tf("%d 年 %d 月", start.Year(), int(start.Month()))
}

// weekdays 是"周日"…"周六"（time.Weekday 的顺序）。
var weekdays = [...]string{"周日", "周一", "周二", "周三", "周四", "周五", "周六"}

// rowWhen 是指针移到提交行上时写的时间，配着段头（groupLabel）看：今天、昨天"15:04"，本周、上周"周四 15:04"，再早的"10-25"
// （悬停有完整的日期时间）。now 是今天里的随便一刻。
func rowWhen(d time.Time, now time.Time) string {
	d = d.Local()
	switch b, _ := app.Bucket(d, now); {
	case b <= 1:
		return d.Format("15:04")
	case b <= 3:
		return i18n.T(weekdays[d.Weekday()]) + " " + d.Format("15:04")
	}
	return d.Format("01-02")
}

// localWhen 是本地历史一行右边的时间：同 rowWhen，再早的也写几点（"10-25 15:04"），一天里常有好几条。
func localWhen(d time.Time, now time.Time) string {
	if b, _ := app.Bucket(d, now); b > 3 {
		return d.Local().Format("01-02 15:04")
	}
	return rowWhen(d, now)
}
