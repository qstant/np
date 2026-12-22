package main

import (
	"fmt"
	"os"
	"strings"
	"time"

	"np/internal/logging"
)

// logCmd 终端查看日志（不进交互面板）。
//
//	np log                       列出所有日志日期（最新在前）
//	np log --today               看今天日志
//	np log --latest              看最新一份日志
//	np log 2026-12-20            看某天全部日志
//	np log 2026-12-20 14:30 15:00 按时间段筛选
func logCmd(args []string) {
	l := logging.New(root() + "/logs")

	// np log → 列日期
	if len(args) == 0 {
		days, e := l.Days()
		if e != nil {
			fmt.Fprintln(os.Stderr, "读取日志失败:", e)
			os.Exit(1)
		}
		if len(days) == 0 {
			fmt.Println("暂无日志。执行命令后会自动记录到", root()+"/logs")
			return
		}
		fmt.Println("日志日期（最新在前）：")
		for _, d := range days {
			files := l.Files(d)
			n := len(files)
			var size int64
			for _, f := range files {
				size += f.Size
			}
			fmt.Printf("  %s  (%d 个分片, %.1f KB)\n", d, n, float64(size)/1024)
		}
		fmt.Println("\n查看：np log <日期> [起始时间 结束时间]")
		return
	}

	// --today / --latest
	if args[0] == "--today" {
		args = []string{time.Now().Format("2006-01-02")}
	}
	if args[0] == "--latest" {
		day, file, content, e := l.Latest()
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		fmt.Printf("===== 最新日志：%s / %s =====\n", day, file)
		fmt.Print(content)
		return
	}

	day := args[0]
	if !validDay(day) {
		fmt.Fprintf(os.Stderr, "日期格式应为 YYYY-MM-DD，实际 %q\n", day)
		os.Exit(1)
	}

	var content string
	var e error
	if len(args) >= 3 {
		from, to := args[1], args[2]
		content, e = l.Filter(day, from, to)
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		fmt.Printf("===== %s %s ~ %s =====\n", day, from, to)
	} else {
		content, e = l.Read(day)
		if e != nil {
			fmt.Fprintln(os.Stderr, e)
			os.Exit(1)
		}
		fmt.Printf("===== %s 全部日志 =====\n", day)
	}
	fmt.Print(content)
}

// validDay 校验 YYYY-MM-DD 基本形态。
func validDay(s string) bool {
	if len(s) != 10 {
		return false
	}
	parts := strings.Split(s, "-")
	return len(parts) == 3 && len(parts[0]) == 4 && len(parts[1]) == 2 && len(parts[2]) == 2
}
