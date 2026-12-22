package fsops

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSafeName 验证名称安全校验（路径穿越/分隔符/控制字符/Windows保留名）。
func TestSafeName(t *testing.T) {
	cases := []struct {
		in   string
		want bool // true = 合法
	}{
		{"正常名称", true},
		{"my-dir_01", true},
		{"", false},
		{"a/b", false},
		{"a\\b", false},
		{"a:b", false},
		{"..", false},
		{"../etc", false},
		{".", false},
		{"CON", false},         // Windows 保留名
		{"nul", false},         // 大小写不敏感
		{"bad\x01name", false}, // 控制字符
	}
	for _, c := range cases {
		_, err := SafeName(c.in)
		if c.want && err != nil {
			t.Errorf("SafeName(%q) 期望合法，实际报错: %v", c.in, err)
		}
		if !c.want && err == nil {
			t.Errorf("SafeName(%q) 期望非法，实际通过", c.in)
		}
	}
}

// TestMkdirAndFile 验证建目录、建命令文件、重命名、删除。
func TestMkdirAndFile(t *testing.T) {
	root := t.TempDir()

	dir, e := Mkdir(root, "网络工具")
	if e != nil {
		t.Fatalf("Mkdir 失败: %v", e)
	}
	if _, e := os.Stat(dir); e != nil {
		t.Fatalf("目录未创建: %v", e)
	}
	// 重复建同名目录应报错
	if _, e := Mkdir(root, "网络工具"); e == nil {
		t.Error("重复建同名目录应报错")
	}
	// 非法名应报错
	if _, e := Mkdir(root, "../逃逸"); e == nil {
		t.Error("路径穿越名应被拒绝")
	}

	// 建命令文件（无扩展名自动补 .md）
	f, e := CreateCmdFile(dir, "端口")
	if e != nil {
		t.Fatalf("CreateCmdFile 失败: %v", e)
	}
	if filepath.Base(f) != "端口.md" {
		t.Errorf("期望自动补 .md，实际 %q", filepath.Base(f))
	}
	data, _ := os.ReadFile(f)
	if len(data) == 0 {
		t.Error("新建命令文件应有模板内容")
	}

	// 重命名
	nf, e := Rename(f, "端口新")
	if e != nil {
		t.Fatalf("Rename 失败: %v", e)
	}
	if filepath.Base(nf) != "端口新.md" {
		t.Errorf("重命名应保留 .md 扩展名，实际 %q", filepath.Base(nf))
	}

	// 删除
	if e := Delete(nf); e != nil {
		t.Fatalf("Delete 失败: %v", e)
	}
	if _, e := os.Stat(nf); !os.IsNotExist(e) {
		t.Error("删除后文件仍存在")
	}
}

// TestSegmentOps 段级编辑：追加 / 替换 / 删除（段式）。
func TestSegmentOps(t *testing.T) {
	root := t.TempDir()
	p, e := CreateCmdFile(root, "常用")
	if e != nil {
		t.Fatalf("建文件失败：%v", e)
	}
	// 新建的模板只有说明注释，解析应为 0 段
	if segs, _, _ := ReadSegments(p); len(segs) != 0 {
		t.Fatalf("空模板应解析出 0 段，实际 %d", len(segs))
	}

	if _, e := AppendSegment(p, "端口", "查看端口", []string{"netstat -tulnp"}); e != nil {
		t.Fatalf("追加失败：%v", e)
	}
	if _, e := AppendSegment(p, "路由", "查看路由", []string{"ip route"}); e != nil {
		t.Fatalf("追加失败：%v", e)
	}
	segs, _, _ := ReadSegments(p)
	if len(segs) != 2 {
		t.Fatalf("应有 2 段，实际 %d", len(segs))
	}
	if segs[0].Label != "端口" || segs[0].Desc != "查看端口" || segs[0].Exec() != "netstat -tulnp" {
		t.Errorf("首段内容错误：%q / %q / %q", segs[0].Label, segs[0].Desc, segs[0].Exec())
	}

	// 替换第 0 段
	if e := ReplaceSegment(p, 0, "新端口", "改后说明", []string{"ss -tulnp"}); e != nil {
		t.Fatalf("替换失败：%v", e)
	}
	segs, _, _ = ReadSegments(p)
	if segs[0].Label != "新端口" || segs[0].Desc != "改后说明" || segs[0].Exec() != "ss -tulnp" {
		t.Errorf("替换后内容错误：%q / %q / %q", segs[0].Label, segs[0].Desc, segs[0].Exec())
	}

	// 删除第 1 段
	if e := DeleteSegment(p, 1); e != nil {
		t.Fatalf("删除失败：%v", e)
	}
	segs, _, _ = ReadSegments(p)
	if len(segs) != 1 {
		t.Fatalf("删除后应剩 1 段，实际 %d", len(segs))
	}

	// 越界应报错
	if e := DeleteSegment(p, 9); e == nil {
		t.Error("越界删除应报错")
	}
	if e := ReplaceSegment(p, -1, "", "", []string{"x"}); e == nil {
		t.Error("越界替换应报错")
	}
}

// TestCreateFileWithSegment 直接带首条命令建文件。
func TestCreateFileWithSegment(t *testing.T) {
	root := t.TempDir()
	p, e := CreateFileWithSegment(root, "网络", "IP", "查看 IP", []string{"ip addr"})
	if e != nil {
		t.Fatalf("建文件失败：%v", e)
	}
	segs, _, _ := ReadSegments(p)
	if len(segs) != 1 || segs[0].Label != "IP" || segs[0].Desc != "查看 IP" {
		t.Fatalf("首段应为 IP / 查看 IP，实际 %+v", segs)
	}
}
