package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"np/internal/index"
)

// writeLib 构造一个测试库：
//
//	网络/常用.txt    —— 2 段命令
//	散装.txt         —— 1 段命令（未分类）
func writeLib(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	if e := os.MkdirAll(filepath.Join(root, "网络"), 0o755); e != nil {
		t.Fatal(e)
	}
	common := "#端口|查看端口\nnetstat -tulnp\n\n#路由|查看路由\nip route\n"
	if e := os.WriteFile(filepath.Join(root, "网络", "常用.txt"), []byte(common), 0o644); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(root, "散装.txt"), []byte("#打招呼|打招呼\necho hi\n"), 0o644); e != nil {
		t.Fatal(e)
	}
	return root
}

// TestScanThreeLayer 三层结构扫描：分类 → 文件 → 命令段。
func TestScanThreeLayer(t *testing.T) {
	root := writeLib(t)
	st := New(root)
	if e := st.Rescan(); e != nil {
		t.Fatalf("扫描失败：%v", e)
	}
	cats, files, cmds := st.Stats()
	if cats != 1 || files != 2 || cmds != 3 {
		t.Fatalf("期望 1 分类 / 2 文件 / 3 命令，实际 %d / %d / %d", cats, files, cmds)
	}
	byFile := st.ByFile("网络/常用.txt")
	if len(byFile) != 2 {
		t.Fatalf("网络/常用.txt 应有 2 条命令，实际 %d", len(byFile))
	}
	if byFile[0].Desc != "查看端口" || byFile[0].Exec() != "netstat -tulnp" {
		t.Errorf("首条命令解析错误：%+v", byFile[0])
	}
	if byFile[0].Tag != "常用" {
		t.Errorf("标签应为文件名（去扩展名），实际 %q", byFile[0].Tag)
	}
}

// TestScopeQueries 未分类 / 分类（含子目录）/ 文件范围查询。
func TestScopeQueries(t *testing.T) {
	root := writeLib(t)
	st := New(root)
	_ = st.Rescan()

	if got := st.Uncategorized(); len(got) != 1 || got[0].Tag != "散装" {
		t.Fatalf("未分类应为 1 条（散装），实际 %+v", got)
	}
	if got := st.ByCategory("网络"); len(got) != 2 {
		t.Fatalf("分类 网络 应为 2 条，实际 %d", len(got))
	}
	if got := st.ByCategory(""); len(got) != 1 {
		t.Fatalf("空分类（未分类）应为 1 条，实际 %d", len(got))
	}
	if got := st.FilesIn("网络"); len(got) != 1 || got[0].Tag != "常用" {
		t.Fatalf("网络目录下应有 1 个文件（常用），实际 %+v", got)
	}
	if c := st.CategoryByRel("网络"); c == nil || c.Name != "网络" {
		t.Errorf("CategoryByRel 查找失败：%+v", c)
	}
}

// TestCategoryRecursive 子目录命令应包含在父分类查询中。
func TestCategoryRecursive(t *testing.T) {
	root := t.TempDir()
	_ = os.MkdirAll(filepath.Join(root, "内网", "交换机"), 0o755)
	_ = os.WriteFile(filepath.Join(root, "内网", "交换机", "常用.txt"), []byte("#配置|查看配置\nshow run\n"), 0o644)
	st := New(root)
	_ = st.Rescan()
	if got := st.ByCategory("内网"); len(got) != 1 {
		t.Fatalf("父分类应含子目录命令，实际 %d 条", len(got))
	}
	if got := st.ByCategory("内网/交换机"); len(got) != 1 {
		t.Fatalf("子目录应为 1 条，实际 %d", len(got))
	}
}

// TestSearchAndMatch 检索。
func TestSearchAndMatch(t *testing.T) {
	root := writeLib(t)
	st := New(root)
	_ = st.Rescan()
	if got := st.Search([]string{"端口"}); len(got) != 1 {
		t.Errorf("搜索 端口 应 1 条，实际 %d", len(got))
	}
	if got := st.Search([]string{"tulnp"}); len(got) != 1 {
		t.Errorf("搜索命令本体应命中，实际 %d", len(got))
	}
	if got := st.Search([]string{"端口", "路由"}); len(got) != 0 {
		t.Errorf("多关键词 AND 应为 0 条，实际 %d", len(got))
	}
}

// TestIncrementalSync 增量巡检：文件变更后才报告变化。
func TestIncrementalSync(t *testing.T) {
	root := writeLib(t)
	st := New(root)
	_ = st.Rescan()
	if changed, _ := st.SyncIfChanged(); changed {
		t.Error("无变化时不应报告变更")
	}
	p := filepath.Join(root, "散装.txt")
	future := time.Now().Add(time.Second * 5)
	if e := os.WriteFile(p, []byte("#新命令|新命令\nwhoami\n"), 0o644); e != nil {
		t.Fatal(e)
	}
	if e := os.Chtimes(p, future, future); e != nil {
		t.Fatal(e)
	}
	changed, e := st.SyncIfChanged()
	if e != nil {
		t.Fatal(e)
	}
	if !changed {
		t.Fatal("文件修改后应报告变更")
	}
	got := st.ByFile("散装.txt")
	if len(got) != 1 || got[0].Exec() != "whoami" {
		t.Fatalf("变更后应解析为新命令，实际 %+v", got)
	}
	// 删除文件后也应报告变化
	if e := os.Remove(p); e != nil {
		t.Fatal(e)
	}
	if changed, _ := st.SyncIfChanged(); !changed {
		t.Error("删除文件后应报告变更")
	}
}

// TestMetaDirIgnored 元数据目录（.np）不被扫描。
func TestMetaDirIgnored(t *testing.T) {
	root := writeLib(t)
	_ = os.MkdirAll(filepath.Join(root, MetaDir, "logs"), 0o755)
	_ = os.WriteFile(filepath.Join(root, MetaDir, "np.db"), []byte("x"), 0o644)
	st := New(root)
	_ = st.Rescan()
	_, files, _ := st.Stats()
	if files != 2 {
		t.Errorf(".np 目录应被忽略，文件数应为 2，实际 %d", files)
	}
}

// TestIndexSyncAndRebuild 索引随扫描自动同步，且可从索引内容还原文件树。
func TestIndexSyncAndRebuild(t *testing.T) {
	root := writeLib(t)
	x, e := index.Open(index.DefaultPath(root))
	if e != nil {
		t.Fatalf("打开索引失败：%v", e)
	}
	defer x.Close()

	st := New(root)
	st.AttachIndex(x)
	if e := st.Rescan(); e != nil {
		t.Fatal(e)
	}
	xf, xc, e := x.Counts()
	if e != nil {
		t.Fatal(e)
	}
	if xf != 2 || xc != 3 {
		t.Fatalf("索引应记录 2 文件 / 3 命令，实际 %d / %d", xf, xc)
	}

	// 从索引内容还原到一个全新库根（模拟"只拷贝 np.db 也能恢复"）
	restore := t.TempDir()
	created, e := RestoreFromIndex(restore, x)
	if e != nil {
		t.Fatalf("还原失败：%v", e)
	}
	if created != 2 {
		t.Fatalf("应还原 2 个文件，实际 %d", created)
	}
	st2 := New(restore)
	if e := st2.Rescan(); e != nil {
		t.Fatal(e)
	}
	_, files, cmds := st2.Stats()
	if files != 2 || cmds != 3 {
		t.Fatalf("还原后应为 2 文件 / 3 命令，实际 %d / %d", files, cmds)
	}
	if got := st2.ByFile("网络/常用.txt"); len(got) != 2 || got[0].Desc != "查看端口" {
		t.Errorf("还原后命令内容不一致：%+v", got)
	}
}

// writeBadLib 构造含非法格式的库：一条合法 + 一条首行是命令的非法条目。
func writeBadLib(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	content := "#端口|查看端口\nss -tulnp\n\nss -tulnp\n#错位|描述不该执行\n"
	if e := os.WriteFile(filepath.Join(root, "混排.txt"), []byte(content), 0o644); e != nil {
		t.Fatal(e)
	}
	return root
}

// TestStrictValidationCollectIssues 严格扫描：非法条目不加载，问题被收集，合法条目正常。
func TestStrictValidationCollectIssues(t *testing.T) {
	root := writeBadLib(t)
	st := New(root)
	if e := st.Rescan(); e != nil {
		t.Fatal(e)
	}
	// 只加载 1 条合法命令（错位条目被拒绝）。
	if len(st.Cmds) != 1 {
		t.Fatalf("应只加载 1 条合法命令，实际 %d", len(st.Cmds))
	}
	if st.Cmds[0].Exec() != "ss -tulnp" {
		t.Errorf("合法命令解析错误：%q", st.Cmds[0].Exec())
	}
	// 应收集到格式问题（首行命令 + #说明行错位）。
	if len(st.Issues) == 0 {
		t.Fatal("应收集到格式问题，实际为空")
	}
	foundWrongOrder := false
	for _, is := range st.Issues {
		if is.File != "混排.txt" {
			t.Errorf("问题文件应为 混排.txt，实际 %q", is.File)
		}
		if strings.Contains(is.Reason, "#说明行只能在条目首行") {
			foundWrongOrder = true
		}
	}
	if !foundWrongOrder {
		t.Errorf("应报告 #说明行错位问题：%+v", st.Issues)
	}

	// ParseFileStrict 单文件接口也应返回问题。
	f := st.Files[0]
	cmds, issues, e := ParseFileStrict(*f)
	if e != nil {
		t.Fatal(e)
	}
	if len(cmds) != 1 || len(issues) == 0 {
		t.Fatalf("ParseFileStrict 应返回 1 命令 + 问题，实际 %d/%d", len(cmds), len(issues))
	}
}
