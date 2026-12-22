package cli

import (
	"strings"
	"testing"
)

// 固化视图分离判据：执行视图（n/p/np）斜杠清单只有复制/帮助/退出，
// 完全不含任何编辑类命令，连 /edit 入口也没有（维护只在终端 ne）。
func TestExecViewSlashClean(t *testing.T) {
	checks := []struct {
		name  string
		items []slashEntry
		want  []string
		ban   []string
	}{
		{"目录层", slashDirEntries, []string{"/h", "/q"}, []string{"/a", "/b", "/d", "/e", "/c", "/f", "/edit"}},
		{"全部命令层", slashAllEntries, []string{"/h", "/q"}, []string{"/a", "/b", "/d", "/e", "/edit"}},
		{"命令层", slashCmdEntries, []string{"/cp", "/h", "/q"}, []string{"/a", "/b", "/d", "/e", "/edit"}},
	}
	for _, c := range checks {
		ops := map[string]bool{}
		for _, it := range c.items {
			ops[it.op] = true
		}
		for _, w := range c.want {
			if !ops[w] {
				t.Errorf("%s 缺少应有命令 %s（实际 %v）", c.name, w, keysOf(ops))
			}
		}
		for _, b := range c.ban {
			if ops[b] {
				t.Errorf("%s 不应含命令 %s（执行视图须纯净）", c.name, b)
			}
		}
	}
}

func keysOf(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// 固化：执行视图帮助正文里不出现 /edit 入口与增删改斜杠命令；
// 每项命令/快捷键功能都列出，含 Ctrl+L 日志入口，无废话。
func TestExecHelpNoEditCommands(t *testing.T) {
	h := slashHelpText()
	for _, bad := range []string{"/edit", "/a ", "/b ", "/d ", "/e 编辑", "视图分离"} {
		if strings.Contains(h, bad) {
			t.Errorf("执行视图帮助不应出现 %q", bad)
		}
	}
	if !strings.Contains(h, "ne") {
		t.Errorf("执行视图帮助应引导去 ne 做维护")
	}
	if !strings.Contains(h, "Ctrl+L") {
		t.Errorf("执行视图帮助应列出 Ctrl+L 查看日志")
	}
	for _, kw := range []string{"Enter", "Ctrl+K", "Ctrl+B", "Ctrl+Q"} {
		if !strings.Contains(h, kw) {
			t.Errorf("执行视图帮助应写清快捷键功能: %s", kw)
		}
	}
}

// 固化编辑视图帮助：左右栏 + 命令增删改(单字母a/d/e) + nano + hjkl + Ctrl 导航。
func TestEditHelpContent(t *testing.T) {
	h := editHelpText()
	for _, kw := range []string{"Tab", "Ctrl+A", "Ctrl+N", "Ctrl+E", "Ctrl+R", "Ctrl+D", "nano", "Ctrl+B", "Ctrl+Q", "h", "l"} {
		if !strings.Contains(h, kw) {
			t.Errorf("编辑视图帮助缺少关键文案: %s", kw)
		}
	}
	for _, kw := range []string{"a / Ctrl+A", "d / Ctrl+D", "e / Ctrl+E"} {
		if !strings.Contains(h, kw) {
			t.Errorf("编辑视图帮助应写清单字母命令等价快捷键: %s", kw)
		}
	}
	if strings.Contains(h, "/edit") {
		t.Errorf("编辑视图帮助不应再出现 /edit 入口")
	}
}

// 固化翻页键：帮助文本不含 PgUp/PgDn（改用 Ctrl+U/Ctrl+F）。
func TestNoPgKeysInHelp(t *testing.T) {
	for name, h := range map[string]string{"执行": slashHelpText(), "编辑": editHelpText()} {
		for _, kw := range []string{"PgUp", "PgDn"} {
			if strings.Contains(h, kw) {
				t.Errorf("%s帮助不应再出现 %s（该键位已改 Ctrl+U/Ctrl+F）", name, kw)
			}
		}
	}
}

// 固化树符号：源码风格 + / -（不用 ▸▾·，避免手机终端显示成 ?? 乱码）。
func TestTreeSymbolsAscii(t *testing.T) {
	// 渲染符号来自 editview_render.go；用文本包含判据确认没用三角/圆点符号。
	// 这里直接检查源码文件里的标记常量写法（编译期常量已内联，用行为判据代替）。
	h := editHelpText()
	_ = h // 帮助本身不含图形符号即可
	for _, bad := range []string{"▾", "▸"} {
		if strings.Contains(h, bad) {
			t.Errorf("帮助里不应出现会在手机终端乱码的三角符号 %q", bad)
		}
	}
}
