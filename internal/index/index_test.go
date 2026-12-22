package index

import (
	"path/filepath"
	"testing"
	"time"

	"np/internal/model"
)

func newIndex(t *testing.T) *Index {
	t.Helper()
	p := filepath.Join(t.TempDir(), "np.db")
	x, e := Open(p)
	if e != nil {
		t.Fatalf("打开索引失败：%v", e)
	}
	t.Cleanup(func() { _ = x.Close() })
	return x
}

func sampleFile() model.File {
	return model.File{
		Name: "常用.txt", Tag: "常用", Rel: "网络/常用.txt",
		Category: "网络", SubPath: "网络",
		Size: 42, ModTime: time.Unix(1700000000, 0), Segs: 2, Format: "v3",
	}
}

func sampleCmds() []model.Command {
	return []model.Command{
		{ID: "网络/常用.txt#0", Tag: "常用", FileRel: "网络/常用.txt", SegIdx: 0,
			Desc: "查看端口", Body: "netstat -tulnp", Category: "网络", SubPath: "网络"},
		{ID: "网络/常用.txt#1", Tag: "常用", FileRel: "网络/常用.txt", SegIdx: 1,
			Desc: "查看路由", Body: "ip route", Category: "网络", SubPath: "网络"},
	}
}

// TestOpenMigrateAndCounts 建库、写入、计数。
func TestOpenMigrateAndCounts(t *testing.T) {
	x := newIndex(t)
	if e := x.UpsertFile(sampleFile(), sampleCmds()); e != nil {
		t.Fatalf("写入失败：%v", e)
	}
	files, cmds, e := x.Counts()
	if e != nil {
		t.Fatalf("计数失败：%v", e)
	}
	if files != 1 || cmds != 2 {
		t.Fatalf("期望 1 文件 / 2 命令，实际 %d / %d", files, cmds)
	}
	// 重复写入应更新而不是新增（幂等）
	if e := x.UpsertFile(sampleFile(), sampleCmds()); e != nil {
		t.Fatal(e)
	}
	if files, cmds, _ := x.Counts(); files != 1 || cmds != 2 {
		t.Errorf("幂等写入后应为 1/2，实际 %d/%d", files, cmds)
	}
}

// TestStatesAndRemove 状态查询与删除。
func TestStatesAndRemove(t *testing.T) {
	x := newIndex(t)
	_ = x.UpsertFile(sampleFile(), sampleCmds())
	st, e := x.States()
	if e != nil {
		t.Fatal(e)
	}
	s, ok := st["网络/常用.txt"]
	if !ok {
		t.Fatal("状态表缺少文件")
	}
	if s.Mtime != 1700000000 || s.Size != 42 || s.Segs != 2 {
		t.Errorf("状态字段错误：%+v", s)
	}
	if e := x.RemoveFile("网络/常用.txt"); e != nil {
		t.Fatal(e)
	}
	if files, cmds, _ := x.Counts(); files != 0 || cmds != 0 {
		t.Errorf("删除后应为 0/0，实际 %d/%d", files, cmds)
	}
}

// TestSearchCommands SQL 检索（多关键词 AND）。
func TestSearchCommands(t *testing.T) {
	x := newIndex(t)
	_ = x.UpsertFile(sampleFile(), sampleCmds())
	got, e := x.SearchCommands([]string{"端口"}, 10)
	if e != nil {
		t.Fatal(e)
	}
	if len(got) != 1 || got[0].Body != "netstat -tulnp" {
		t.Fatalf("搜索 端口 应命中 1 条，实际 %+v", got)
	}
	if got, _ := x.SearchCommands([]string{"端口", "ip"}, 10); len(got) != 0 {
		t.Errorf("AND 语义：端口+ip 应为 0 条，实际 %d", len(got))
	}
	if got, _ := x.SearchCommands([]string{"网络"}, 10); len(got) != 2 {
		t.Errorf("按分类搜索应为 2 条，实际 %d", len(got))
	}
}

// TestUsage 使用统计。
func TestUsage(t *testing.T) {
	x := newIndex(t)
	_ = x.UpsertFile(sampleFile(), sampleCmds())
	for i := 0; i < 3; i++ {
		code := 0
		if i == 2 {
			code = 2 // 最后一次退出码 2
		}
		if e := x.BumpUsage("网络/常用.txt#0", code); e != nil {
			t.Fatal(e)
		}
	}
	runs, last, e := x.UsageOf("网络/常用.txt#0")
	if e != nil {
		t.Fatal(e)
	}
	if runs != 3 || last == 0 {
		t.Errorf("期望 3 次运行，实际 %d（last=%d）", runs, last)
	}
	if r, _, _ := x.UsageOf("不存在"); r != 0 {
		t.Errorf("不存在的命令应为 0 次，实际 %d", r)
	}
	// 上次退出码（运行管理：详情区显示"上次成功/失败"）
	if _, _, lc, e := x.LastRun("网络/常用.txt#0"); e != nil || lc != 2 {
		t.Errorf("上次退出码应为 2，实际 %d（err=%v）", lc, e)
	}
	// 收藏
	if e := x.SetFavorite("cmd", "网络/常用.txt#0", true); e != nil {
		t.Fatal(e)
	}
	favs, e := x.Favorites("cmd")
	if e != nil || !favs["网络/常用.txt#0"] {
		t.Errorf("收藏应生效，实际 %+v", favs)
	}
	if e := x.SetFavorite("cmd", "网络/常用.txt#0", false); e != nil {
		t.Fatal(e)
	}
	if favs, _ := x.Favorites("cmd"); favs["网络/常用.txt#0"] {
		t.Error("取消收藏后不应存在")
	}
	top, e := x.TopUsage(5)
	if e != nil {
		t.Fatal(e)
	}
	if len(top) != 1 || top[0].Runs != 3 {
		t.Errorf("Top 统计错误：%+v", top)
	}
}

// TestSnapshot 内容快照（供只拷 db 也能还原）。
func TestSnapshot(t *testing.T) {
	x := newIndex(t)
	_ = x.UpsertFile(sampleFile(), sampleCmds())
	files, e := x.SnapshotFiles()
	if e != nil {
		t.Fatal(e)
	}
	if len(files) != 1 || files[0].Rel != "网络/常用.txt" {
		t.Fatalf("快照文件清单错误：%+v", files)
	}
	cmds, e := x.AllCommands()
	if e != nil {
		t.Fatal(e)
	}
	if len(cmds) != 2 {
		t.Fatalf("快照命令数错误：%d", len(cmds))
	}
	if cmds[0].Body == "" || cmds[1].Body == "" {
		t.Error("快照应包含命令内容")
	}
}
