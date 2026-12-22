// Package logging 记录命令执行日志。
//
// 目录结构（按天分目录 + 时间戳分片）：
//
//	logs/
//	  2026-12-20/
//	    093015.txt   <- 当天第 1 个分片，文件名 = 该时段起始时间 HHMMSS
//	    101530.txt   <- 上一个分片超 1MB 后自动新建，时间戳见时段
//	  2026-12-21/
//	    ...
//
// 特性：
//   - 按天分子目录，某天日志按大小 1MB 切分，超限自动新建带时间戳的 txt。
//   - 文件名带时间戳，可看出一天内不同时段、能找出最新日志（Latest）。
//   - 可按时间段筛选查看（Filter：HH:MM 或 HH:MM:SS）。
//   - 兼容读取旧版平铺日志（logs/YYYY-MM-DD.txt 与 _HHMMSS 分片），不丢历史。
package logging

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Entry 一条执行记录。
type Entry struct {
	Time     time.Time
	Label    string // 命令标签
	Command  string // 命令本体（单行）
	ExitCode int
	Cost     time.Duration
	Output   string // 全量输出
}

// Logger 日志写入器。
type Logger struct {
	Dir string // logs 目录路径
}

// New 创建日志器（dir 为 logs 目录，自动创建）。
func New(dir string) *Logger {
	_ = os.MkdirAll(dir, 0o755)
	return &Logger{Dir: dir}
}

// maxLogSize 单个日志文件超过 1MB 就新建时间戳分片。
const maxLogSize int64 = 1024 * 1024

var dayDirRE = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)

// Log 追加一条执行记录。写入 logs/YYYY-MM-DD/ 下当天最新分片；
// 若分片已超 1MB 则新建以当前时间命名的分片。
func (l *Logger) Log(e Entry) error {
	if l == nil || l.Dir == "" {
		return nil
	}
	if e.Time.IsZero() {
		e.Time = time.Now()
	}
	p := l.resolveFile(e.Time)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	fmt.Fprintf(w, "===== %s | %s =====\n", e.Time.Format("15:04:05"), e.Label)
	fmt.Fprintf(w, "命令: %s\n", e.Command)
	fmt.Fprintf(w, "退出码: %d | 耗时: %s\n", e.ExitCode, e.Cost.Round(time.Millisecond))
	if s := strings.TrimSpace(e.Output); s != "" {
		fmt.Fprintf(w, "输出:\n%s\n", s)
	}
	fmt.Fprintln(w)
	return w.Flush()
}

// resolveFile 计算本次应写入的日志文件（当日子目录内）。
func (l *Logger) resolveFile(t time.Time) string {
	day := t.Format("2006-01-02")
	dir := filepath.Join(l.Dir, day)
	_ = os.MkdirAll(dir, 0o755)
	files := l.shardFiles(dir)
	if len(files) > 0 {
		last := files[len(files)-1]
		if fi, e := os.Stat(last); e == nil && fi.Size() < maxLogSize {
			return last // 最新分片未满，继续追加
		}
	}
	// 新建以当前时间命名的分片。
	name := l.newShardName(dir, t)
	return filepath.Join(dir, name)
}

// newShardName 生成不冲突的时间戳分片名：HHMMSS.txt / HHMMSSa.txt / ...
// 后缀用字母保证字典序 = 时间序（'.' < 'a' < 'b'）。
func (l *Logger) newShardName(dir string, t time.Time) string {
	base := t.Format("150405")
	candidates := []string{base + ".txt"}
	for c := byte('a'); c <= 'z'; c++ {
		candidates = append(candidates, base+string(c)+".txt")
	}
	for _, name := range candidates {
		if _, e := os.Stat(filepath.Join(dir, name)); os.IsNotExist(e) {
			return name
		}
	}
	return t.Format("150405.000000000") + ".txt" // 极端兜底
}

// shardFiles 返回某天目录内全部分片（按文件名时间序）。
func (l *Logger) shardFiles(dir string) []string {
	files, _ := filepath.Glob(filepath.Join(dir, "*.txt"))
	sort.Strings(files)
	return files
}

// LogFile 某天的一个分片文件信息。
type LogFile struct {
	Name string // 文件名（含时间戳）
	Size int64  // 字节数
}

// Days 列出有日志的日期（倒序，最新在前）。同时识别新目录与旧平铺文件。
func (l *Logger) Days() ([]string, error) {
	if l == nil || l.Dir == "" {
		return nil, nil
	}
	entries, e := os.ReadDir(l.Dir)
	if e != nil {
		if os.IsNotExist(e) {
			return nil, nil
		}
		return nil, e
	}
	set := map[string]bool{}
	for _, en := range entries {
		n := en.Name()
		// 新结构：YYYY-MM-DD 目录
		if en.IsDir() && dayDirRE.MatchString(n) {
			set[n] = true
		}
		// 旧结构：YYYY-MM-DD.txt 或 YYYY-MM-DD_HHMMSS.txt
		for _, ext := range []string{".txt", ".log"} {
			if strings.HasSuffix(n, ext) {
				stem := strings.TrimSuffix(n, ext)
				if len(stem) >= 10 && dayDirRE.MatchString(stem[:10]) {
					set[stem[:10]] = true
				}
			}
		}
	}
	days := make([]string, 0, len(set))
	for d := range set {
		days = append(days, d)
	}
	sort.Sort(sort.Reverse(sort.StringSlice(days)))
	return days, nil
}

// Files 返回某天的分片列表（时间序）。不含旧平铺文件。
func (l *Logger) Files(day string) []LogFile {
	if l == nil || l.Dir == "" || !dayDirRE.MatchString(day) {
		return nil
	}
	paths := l.shardFiles(filepath.Join(l.Dir, day))
	out := make([]LogFile, 0, len(paths))
	for _, p := range paths {
		fi, e := os.Stat(p)
		if e != nil {
			continue
		}
		out = append(out, LogFile{Name: filepath.Base(p), Size: fi.Size()})
	}
	return out
}

// dayFiles 返回某天全部日志文件路径（新分片 + 旧平铺），按时间序。
func (l *Logger) dayFiles(day string) []string {
	var files []string
	if dayDirRE.MatchString(day) {
		files = append(files, l.shardFiles(filepath.Join(l.Dir, day))...)
	}
	// 旧平铺兜底
	base, _ := filepath.Glob(filepath.Join(l.Dir, day+".txt"))
	shards, _ := filepath.Glob(filepath.Join(l.Dir, day+"_*.txt"))
	legacyLog, _ := filepath.Glob(filepath.Join(l.Dir, day+".log"))
	files = append(files, base...)
	files = append(files, shards...)
	files = append(files, legacyLog...)
	sort.Strings(files)
	return files
}

// Read 读取某天全部日志（含当天所有分片与旧平铺文件，按时间拼接）。
func (l *Logger) Read(day string) (string, error) {
	if l == nil || l.Dir == "" {
		return "", nil
	}
	files := l.dayFiles(day)
	var sb strings.Builder
	for _, p := range files {
		data, e := os.ReadFile(p)
		if e != nil {
			continue
		}
		sb.Write(data)
		if !strings.HasSuffix(string(data), "\n") {
			sb.WriteString("\n")
		}
	}
	if sb.Len() == 0 {
		return "", fmt.Errorf("无日志: %s", day)
	}
	return sb.String(), nil
}

// Latest 返回最新日志：日期、分片文件名、内容。
// 先取最新日期，再取该日时间序最后一个分片。
func (l *Logger) Latest() (day, file, content string, err error) {
	days, e := l.Days()
	if e != nil || len(days) == 0 {
		return "", "", "", fmt.Errorf("暂无日志")
	}
	day = days[0]
	files := l.Files(day)
	if len(files) > 0 {
		file = files[len(files)-1].Name
		content, err = l.ReadShard(day, file)
		return
	}
	// 旧平铺兜底
	all := l.dayFiles(day)
	if len(all) > 0 {
		file = filepath.Base(all[len(all)-1])
	}
	content, err = l.Read(day)
	return
}

// ReadShard 读取某天的单个分片。
func (l *Logger) ReadShard(day, name string) (string, error) {
	if l == nil || l.Dir == "" {
		return "", nil
	}
	data, e := os.ReadFile(filepath.Join(l.Dir, day, filepath.Base(name)))
	if e != nil {
		return "", e
	}
	return string(data), nil
}

// Filter 按时间段筛选某天日志。
// from / to 支持 "HH:MM" 与 "HH:MM:SS"；空串表示该端不限。
// 例如 Filter("2026-12-20", "14:30", "15:00") 取 14:30:00~15:00:59 的记录。
func (l *Logger) Filter(day, from, to string) (string, error) {
	content, e := l.Read(day)
	if e != nil {
		return "", e
	}
	lo, hi := normTime(from, false), normTime(to, true)
	if lo == "" && hi == "" {
		return content, nil
	}
	entries := splitEntries(content)
	var sb strings.Builder
	kept := 0
	for _, en := range entries {
		tm := en.time
		if tm == "" {
			continue
		}
		if lo != "" && tm < lo {
			continue
		}
		if hi != "" && tm > hi {
			continue
		}
		sb.WriteString(en.text)
		kept++
	}
	if kept == 0 {
		return "", fmt.Errorf("该时间段无日志: %s %s~%s", day, from, to)
	}
	return sb.String(), nil
}

// logEntry 一条原始日志记录（按 ===== 头切分）。
type logEntry struct {
	time string // HH:MM:SS
	text string // 完整原文（含头行）
}

// splitEntries 把日志文本按 "===== HH:MM:SS | ..." 头行切成多条。
func splitEntries(content string) []logEntry {
	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	var out []logEntry
	var cur *logEntry
	for _, line := range lines {
		if strings.HasPrefix(line, "=====") {
			if cur != nil {
				out = append(out, *cur)
			}
			cur = &logEntry{time: parseEntryTime(line), text: line + "\n"}
			continue
		}
		if cur != nil {
			cur.text += line + "\n"
		}
	}
	if cur != nil {
		out = append(out, *cur)
	}
	return out
}

// parseEntryTime 从 "===== HH:MM:SS | label =====" 提取 HH:MM:SS。
func parseEntryTime(header string) string {
	rest := strings.TrimSpace(strings.TrimPrefix(header, "====="))
	if i := strings.Index(rest, " | "); i > 0 {
		return strings.TrimSpace(rest[:i])
	}
	return ""
}

// normTime 归一化时间：HH:MM → HH:MM:00（from）或 HH:MM:59（to）；HH:MM:SS 原样。
func normTime(s string, isTo bool) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	parts := strings.Split(s, ":")
	if len(parts) == 2 {
		if isTo {
			return s + ":59"
		}
		return s + ":00"
	}
	if len(parts) == 3 {
		return s
	}
	return ""
}
