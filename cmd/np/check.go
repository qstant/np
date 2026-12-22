package main

import (
	"fmt"
	"os"

	"np/internal/store"
)

// checkCmd 命令格式体检：扫描全库，打印所有格式不规范的命令条目。
// 格式不规范的命令不会被 n/p 加载；此处告诉维护者（agent）错在哪、怎么改。
func checkCmd(args []string) {
	root := root()
	st := store.New(root)
	if e := st.Rescan(); e != nil {
		fmt.Fprintln(os.Stderr, "扫描命令库失败:", e)
		os.Exit(1)
	}
	cats, files, cmds := st.Stats()
	if len(st.Issues) == 0 {
		fmt.Printf("✓ 格式体检通过：%d 分类 / %d 文件 / %d 条命令，全部格式规范。\n", cats, files, cmds)
		return
	}

	fmt.Printf("✗ 发现 %d 处命令格式问题（这些条目不会被加载）：\n\n", len(st.Issues))
	for _, is := range st.Issues {
		fmt.Printf("  【%s 第%d行 · 第%d条】%s\n", is.File, is.Line, is.Block, is.Reason)
		if is.Excerpt != "" {
			fmt.Printf("      出错内容：%s\n", is.Excerpt)
		}
	}
	fmt.Println()
	fmt.Println("正确格式（每条命令 = 一段，段间空一行）：")
	fmt.Println("  #标签|描述")
	fmt.Println("  具体命令（第二行起，可多行）")
	fmt.Println()
	fmt.Println("详见：p --help 的「命令文件格式」章节，或库内 .np/命令格式说明书.md")
	os.Exit(2) // 有格式错误 → 非零退出码，便于 agent 检测
}
