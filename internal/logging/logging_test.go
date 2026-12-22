package logging

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

// TestDaySubdir 按天分目录写入，跨天切换，输出全量保留。
func TestDaySubdir(t *testing.T) {
	dir := t.TempDir()
	l := New(dir)
	d1 := time.Date(2026, 9, 15, 10, 0, 0, 0, time.Local)
	d2 := time.Date(2026, 9, 16, 9, 30, 0, 0, time.Local)

	long := make([]string, 30)
	for i := range long {
		long[i] = "line-" + string(rune('a'+i%26)) + "-" + strings.Repeat("x", 3)
	}
	if e := l.Log(Entry{Time: d1, Label: "l1", Command: "cmd1", ExitCode: 0, Output: strings.Join(long, "\n")}); e != nil {
		t.Fatal(e)
	}
	if e := l.Log(Entry{Time: d1.Add(time.Hour), Label: "l2", Command: "cmd2", ExitCode: 1, Output: "err-out"}); e != nil {
		t.Fatal(e)
	}
	if e := l.Log(Entry{Time: d2, Label: "l3", Command: "cmd3", ExitCode: 0, Output: "day2"}); e != nil {
		t.Fatal(e)
	}

	// 第一天在 logs/2026-09-15/ 子目录内
	files := l.Files("2026-09-15")
	if len(files) == 0 {
		t.Fatal("2026-09-15 子目录应有分片")
	}
	all, _ := l.Read("2026-09-15")
	if strings.Count(all, "命令: ") != 2 {
		t.Fatalf("第一天应 2 条，实际 %d", strings.Count(all, "命令: "))
	}
	if !strings.Contains(all, "line-a-xxx") || !strings.Contains(all, "err-out") {
		t.Fatal("输出应全量保留")
	}
	if !strings.Contains(all, "===== 10:00:00 | l1") || !strings.Contains(all, "===== 11:00:00 | l2") {
		t.Fatal("日志头应含时间戳与标签")
	}

	day2, _ := l.Read("2026-09-16")
	if !strings.Contains(day2, "day2") {
		t.Fatal("跨天应写入新日期子目录")
	}

	days, _ := l.Days()
	if len(days) != 2 || days[0] != "2026-09-16" || days[1] != "2026-09-15" {
		t.Fatalf("Days 应倒序 [2026-09-16 2026-09-15]，实际 %v", days)
	}
}

// TestShardOver1MB 某天日志超 1MB 后自动新建时间戳分片。
func TestShardOver1MB(t *testing.T) {
	dir := t.TempDir()
	l := New(dir)
	base := time.Date(2026, 10, 1, 12, 0, 0, 0, time.Local)
	big := strings.Repeat("x", int(maxLogSize)+1024)
	if e := l.Log(Entry{Time: base, Label: "big", Command: "cmd", Output: big}); e != nil {
		t.Fatal(e)
	}
	// 第二条：主分片已满 → 新建以 12:00:05 命名的分片
	if e := l.Log(Entry{Time: base.Add(5 * time.Second), Label: "next", Command: "cmd2", Output: "tail"}); e != nil {
		t.Fatal(e)
	}
	files := l.Files("2026-10-01")
	if len(files) != 2 {
		t.Fatalf("超 1MB 应有 2 个分片，实际 %d", len(files))
	}
	// 文件名带时间戳且按时间序
	re := regexp.MustCompile(`^\d{6}[a-z]?\.txt$`)
	for _, f := range files {
		if !re.MatchString(f.Name) {
			t.Errorf("分片名应带时间戳 HHMMSS.txt，实际 %q", f.Name)
		}
	}
	if !strings.HasPrefix(files[1].Name, "120005") {
		t.Errorf("新分片应以第二条时间 120005 命名，实际 %q", files[1].Name)
	}
	// 最新分片含第二条
	last, _ := l.ReadShard("2026-10-01", files[1].Name)
	if !strings.Contains(last, "next") {
		t.Fatal("第二条应写入新分片")
	}
	// Read 拼回全部
	all, _ := l.Read("2026-10-01")
	if !strings.Contains(all, "big") || !strings.Contains(all, "next") {
		t.Fatal("Read 应拼接全部分片")
	}
}

// TestFilterByTime 按时间段筛选日志。
func TestFilterByTime(t *testing.T) {
	dir := t.TempDir()
	l := New(dir)
	entries := []struct {
		hh, mm int
		label  string
	}{
		{9, 5, "早"}, {9, 30, "上午"}, {14, 20, "下午"}, {18, 45, "晚"},
	}
	for _, en := range entries {
		tm := time.Date(2026, 11, 2, en.hh, en.mm, 0, 0, time.Local)
		if e := l.Log(Entry{Time: tm, Label: en.label, Command: "cmd", Output: en.label}); e != nil {
			t.Fatal(e)
		}
	}
	// 筛 14:00~15:00，应只有"下午"
	got, e := l.Filter("2026-11-02", "14:00", "15:00")
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(got, "下午") || strings.Contains(got, "早") || strings.Contains(got, "晚") {
		t.Fatalf("时间筛选结果错误：\n%s", got)
	}
	// 只给 from：09:30 之后（含）
	got2, e := l.Filter("2026-11-02", "09:30", "")
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(got2, "| 早") || !strings.Contains(got2, "| 晚") {
		t.Fatalf("from 筛选错误：\n%s", got2)
	}
	// 精确秒
	got3, e := l.Filter("2026-11-02", "14:20:00", "14:20:00")
	if e != nil || !strings.Contains(got3, "下午") {
		t.Fatalf("秒级筛选错误：%v\n%s", e, got3)
	}
}

// TestLatest 找最新日志：最新日期 + 最新分片。
func TestLatest(t *testing.T) {
	dir := t.TempDir()
	l := New(dir)
	d1 := time.Date(2026, 12, 1, 8, 0, 0, 0, time.Local)
	d2 := time.Date(2026, 12, 3, 20, 15, 0, 0, time.Local)
	_ = l.Log(Entry{Time: d1, Label: "旧", Command: "c1"})
	_ = l.Log(Entry{Time: d2, Label: "新", Command: "c2"})

	day, file, content, e := l.Latest()
	if e != nil {
		t.Fatal(e)
	}
	if day != "2026-12-03" {
		t.Errorf("最新日期应为 2026-12-03，实际 %q", day)
	}
	if !strings.HasPrefix(file, "201500") {
		t.Errorf("最新分片应以 20:15:00 命名，实际 %q", file)
	}
	if !strings.Contains(content, "| 新") || strings.Contains(content, "| 旧") {
		t.Fatalf("Latest 内容应为最新一条：\n%s", content)
	}
}

// TestLegacyFlatRead 兼容读取旧版平铺日志（logs/YYYY-MM-DD.txt）。
func TestLegacyFlatRead(t *testing.T) {
	dir := t.TempDir()
	_ = os.MkdirAll(dir, 0o755)
	legacy := "===== 08:00:00 | 旧格式 =====\n命令: echo old\n退出码: 0 | 耗时: 1ms\n\n"
	if e := os.WriteFile(filepath.Join(dir, "2026-08-01.txt"), []byte(legacy), 0o644); e != nil {
		t.Fatal(e)
	}
	l := New(dir)
	days, _ := l.Days()
	if len(days) != 1 || days[0] != "2026-08-01" {
		t.Fatalf("应识别旧平铺日志日期，实际 %v", days)
	}
	all, e := l.Read("2026-08-01")
	if e != nil || !strings.Contains(all, "echo old") {
		t.Fatalf("应能读取旧平铺日志：%v\n%s", e, all)
	}
}

// TestEmptyFilterBound 时间段两端都不给 = 返回全部。
func TestEmptyFilterBound(t *testing.T) {
	dir := t.TempDir()
	l := New(dir)
	_ = l.Log(Entry{Time: time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local), Label: "a", Command: "c"})
	got, e := l.Filter("2026-12-05", "", "")
	if e != nil || !strings.Contains(got, "| a") {
		t.Fatalf("空边界应返回全部：%v\n%s", e, got)
	}
}
