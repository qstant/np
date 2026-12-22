package segfmt

import (
	"strings"
	"testing"
)

// TestParseStandard 标准格式：#标签|描述 首行 + 多行命令，空行分段。
func TestParseStandard(t *testing.T) {
	content := `#端口|查看监听端口
ss -tulnp
netstat -tulnp

#路由|查看路由表
ip route

#网卡|重启网卡（多行一次执行）
sudo ip link set eth0 down
sleep 1
sudo ip link set eth0 up
`
	segs := ParseSegments(content)
	if len(segs) != 3 {
		t.Fatalf("期望 3 段，实际 %d", len(segs))
	}
	if segs[0].Label != "端口" || segs[0].Desc != "查看监听端口" {
		t.Errorf("第 1 段标签/描述错误：%q / %q", segs[0].Label, segs[0].Desc)
	}
	// 段内两行命令都属于同一条（一次执行）。
	if segs[0].Exec() != "ss -tulnp\nnetstat -tulnp" {
		t.Errorf("第 1 段多行命令错误：%q", segs[0].Exec())
	}
	if segs[2].Exec() != "sudo ip link set eth0 down\nsleep 1\nsudo ip link set eth0 up" {
		t.Errorf("第 3 段多行命令错误：%q", segs[2].Exec())
	}
}

// TestParseSkipsEmptySegments 只有说明没有命令的段应被忽略。
func TestParseSkipsEmptySegments(t *testing.T) {
	content := "#文件级注释|无命令\n\n#真正命令|有命令\nls -al\n"
	segs := ParseSegments(content)
	if len(segs) != 1 {
		t.Fatalf("期望 1 段（忽略纯说明段），实际 %d", len(segs))
	}
	if segs[0].Exec() != "ls -al" {
		t.Errorf("命令错误：%q", segs[0].Exec())
	}
}

// TestRenderRoundTrip 序列化后再解析应保持一致。
func TestRenderRoundTrip(t *testing.T) {
	segs := []Segment{
		{Label: "磁盘", Desc: "查看磁盘", Body: []string{"df -h"}},
		{Label: "脚本", Desc: "多行脚本", Body: []string{"cd /tmp", "ls"}},
	}
	text := Render(segs)
	if !strings.Contains(text, "#磁盘|查看磁盘") {
		t.Errorf("渲染产物应含 #标签|描述：%q", text)
	}
	back := ParseSegments(text)
	if len(back) != 2 {
		t.Fatalf("往返后段数不一致：%d", len(back))
	}
	if back[1].Exec() != "cd /tmp\nls" {
		t.Errorf("多行命令往返丢失：%q", back[1].Exec())
	}
	if back[0].Label != "磁盘" || back[0].Desc != "查看磁盘" {
		t.Errorf("标签/描述往返丢失：%q / %q", back[0].Label, back[0].Desc)
	}
}

// TestExecFiltersLabelDesc 执行文本必须过滤 #标签|描述 说明行。
func TestExecFiltersLabelDesc(t *testing.T) {
	segs := ParseSegments("#端口|查看端口\n#这是第二行说明\necho hi\n\n")
	if len(segs) != 1 {
		t.Fatalf("期望 1 段，实际 %d", len(segs))
	}
	got := segs[0].Exec()
	if got != "echo hi" {
		t.Errorf("Exec 应只保留命令本体，实际 %q", got)
	}
	if strings.Contains(got, "#") || strings.Contains(got, "端口") || strings.Contains(got, "查看") {
		t.Error("Exec 结果不应包含任何 # 说明/标签/描述内容")
	}
}

// TestMisorderedLabelNotExecuted 容错：即便把 #标签|描述 写在命令之后，
// 也绝不能把描述当命令执行——# 行始终是说明，非 # 行才是命令。
func TestMisorderedLabelNotExecuted(t *testing.T) {
	content := "echo hello\n#标签|这是描述不该执行\n"
	segs := ParseSegments(content)
	if len(segs) != 1 {
		t.Fatalf("期望 1 段，实际 %d", len(segs))
	}
	if got := segs[0].Exec(); got != "echo hello" {
		t.Errorf("执行文本只能是命令本体，实际 %q", got)
	}
	if segs[0].Label != "标签" || segs[0].Desc != "这是描述不该执行" {
		t.Errorf("标签/描述仍应被正确提取：%q / %q", segs[0].Label, segs[0].Desc)
	}
}

// TestMultiLineNoBlankIsOneCommand 段内无空行的多行 = 同一条命令。
func TestMultiLineNoBlankIsOneCommand(t *testing.T) {
	segs := ParseSegments("#部署|部署脚本\ncd /app\npull\nmake\n")
	if len(segs) != 1 {
		t.Fatalf("无空行应算 1 条命令，实际 %d 段", len(segs))
	}
	if segs[0].Exec() != "cd /app\npull\nmake" {
		t.Errorf("多行命令错误：%q", segs[0].Exec())
	}
}
