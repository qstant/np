package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// writeTree 构造多级测试库：
//
//	根散装.txt                      （根直属 1 条）
//	甲/leaf.txt                     （甲直属 1 条）
//	乙/子/孙/深.md                  （乙→子→孙 三级， deepest 1 条）
//	丙/独.md                        （丙叶子 1 条，丙直属文件又有子目录见下）
//	丙/子目录/内.txt                （丙既直属文件又有子目录）
func writeTree(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if e := os.MkdirAll(filepath.Dir(p), 0o755); e != nil {
			t.Fatal(e)
		}
		if e := os.WriteFile(p, []byte(content), 0o644); e != nil {
			t.Fatal(e)
		}
	}
	write("根散装.txt", "#根命令|根\necho ROOT\n")
	write("甲/leaf.txt", "#甲命令|甲\necho A\n")
	write("乙/子/孙/深.md", "#深命令|深\necho DEEP\n")
	write("丙/独.md", "#丙直属|丙\necho C\n")
	write("丙/子目录/内.txt", "#内命令|内\necho INNER\n")
	return root
}

// byRel 在目录项列表里按 rel 定位（避免依赖中文 UTF-8 排序假设）。
func byRel(entries []DirEntry, rel string) *DirEntry {
	for i := range entries {
		if entries[i].Rel == rel {
			return &entries[i]
		}
	}
	return nil
}

// TestDirTreeStructure 目录树结构：rel/层级/直接子目录正确。
func TestDirTreeStructure(t *testing.T) {
	d, err := LoadData(writeTree(t))
	if err != nil {
		t.Fatal(err)
	}
	// 根直接子目录：甲、乙、丙 + 全库入口（顺序按名排序，不依赖具体字节序）。
	rootEntries := d.dirEntries("")
	if len(rootEntries) != 4 {
		t.Fatalf("根应有 3 个子目录 + 1 全库入口，实际 %d", len(rootEntries))
	}
	for _, rel := range []string{"甲", "乙", "丙"} {
		if byRel(rootEntries, rel) == nil {
			t.Fatalf("根缺少子目录 %q：%+v", rel, rootEntries)
		}
	}
	all := byRel(rootEntries, "__ALL__")
	if all == nil || !all.Global {
		t.Fatal("根应含全库入口")
	}
	if rootEntries[0].Rel != "__ALL__" {
		t.Fatal("「全部命令」入口应排在第一行（默认选中项）")
	}
	if rootEntries[0].Name != "全部命令" {
		t.Fatalf("全库入口名应只写「全部命令」，实际 %q", rootEntries[0].Name)
	}
	// 层级：顶层=1，子=2，孙=3。
	if d.dirs["乙"].Level != 1 || d.dirs["乙/子"].Level != 2 || d.dirs["乙/子/孙"].Level != 3 {
		t.Fatalf("乙系层级错误：%d/%d/%d",
			d.dirs["乙"].Level, d.dirs["乙/子"].Level, d.dirs["乙/子/孙"].Level)
	}
	// 乙只有一个直接子目录"子"。
	if len(d.dirs["乙"].Children) != 1 || d.dirs["乙"].Children[0] != "乙/子" {
		t.Fatalf("乙的直接子目录错误：%+v", d.dirs["乙"].Children)
	}
	// 叶子"孙"无子目录。
	if len(d.dirs["乙/子/孙"].Children) != 0 {
		t.Fatalf("孙应为叶子，实际有子目录 %+v", d.dirs["乙/子/孙"].Children)
	}
}

// TestDirectVsRecursive 直属命令 vs 递归：甲的直属命令数=1，不含子目录；全库=所有。
func TestDirectVsRecursive(t *testing.T) {
	d, err := LoadData(writeTree(t))
	if err != nil {
		t.Fatal(err)
	}
	// 甲直属 1 条。
	if got := len(d.dirs["甲"].Cmds); got != 1 {
		t.Fatalf("甲直属命令应为 1，实际 %d", got)
	}
	// 丙：直属文件 1 条 + 子目录"子目录"1 条；丙自身直属只算 1（子目录命令不混入）。
	if got := len(d.dirs["丙"].Cmds); got != 1 {
		t.Fatalf("丙直属命令应为 1（不含子目录），实际 %d", got)
	}
	if got := len(d.dirs["丙/子目录"].Cmds); got != 1 {
		t.Fatalf("丙/子目录 直属命令应为 1，实际 %d", got)
	}
	// 根直属 1 条（根散装）。
	if got := len(d.dirs[""].Cmds); got != 1 {
		t.Fatalf("根直属命令应为 1，实际 %d", got)
	}
	// 全库 = 根1 + 甲1 + 乙/子/孙1 + 丙1 + 丙/子目录1 = 5。
	if got := len(d.allCmds); got != 5 {
		t.Fatalf("全库命令应为 5，实际 %d", got)
	}
	// dirEntries 提示：甲显示命令数=1（叶子），丙显示子目录数=1。
	root := d.dirEntries("")
	if e := byRel(root, "甲"); e == nil || e.CmdCount != 1 || e.ChildCount != 0 {
		t.Errorf("甲条目提示错误：%+v", e)
	}
	if e := byRel(root, "丙"); e == nil || e.ChildCount != 1 {
		t.Errorf("丙应显示 1 个子目录：%+v", e)
	}
}

// TestDirPathBreadcrumb 面包屑路径。
func TestDirPathBreadcrumb(t *testing.T) {
	d, err := LoadData(writeTree(t))
	if err != nil {
		t.Fatal(err)
	}
	if got := d.dirPath(""); got != "根" {
		t.Errorf("根路径错误：%q", got)
	}
	if got := d.dirPath("乙/子/孙"); got != "根/乙/子/孙" {
		t.Errorf("深层路径错误：%q", got)
	}
}

// TestParentRel 上一级 rel 计算。
func TestParentRel(t *testing.T) {
	cases := map[string]string{
		"":            "",
		"甲":           "",
		"乙/子":         "乙",
		"乙/子/孙":       "乙/子",
		"a/b/c/d/e/f": "a/b/c/d/e",
	}
	for in, want := range cases {
		if got := parentRel(in); got != want {
			t.Errorf("parentRel(%q)=%q，期望 %q", in, got, want)
		}
	}
}

// TestMaxDirLevel 3 级上限常量。
func TestMaxDirLevel(t *testing.T) {
	if MaxDirLevel != 3 {
		t.Fatalf("目录层级上限应为 3，实际 %d", MaxDirLevel)
	}
}
