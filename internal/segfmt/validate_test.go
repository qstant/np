package segfmt

import (
	"strings"
	"testing"
)

// TestValidateOK 合法条目应零问题、全部加载。
func TestValidateOK(t *testing.T) {
	content := `#端口|查看监听端口
ss -tulnp

#重启网卡|多行一次执行
sudo ip link set eth0 down
sleep 1
sudo ip link set eth0 up
`
	v := Validate(content)
	if len(v.Issues) != 0 {
		t.Fatalf("合法格式不应有问题，实际 %+v", v.Issues)
	}
	if len(v.Segs) != 2 {
		t.Fatalf("应加载 2 条，实际 %d", len(v.Segs))
	}
}

// TestValidateCommandFirst 首行是命令（缺标签头）→ 判错、不加载。
func TestValidateCommandFirst(t *testing.T) {
	content := "ss -tulnp\n#端口|查看端口\n"
	v := Validate(content)
	if len(v.Issues) == 0 {
		t.Fatal("首行为命令应判为不规范")
	}
	if len(v.Segs) != 0 {
		t.Fatalf("非法条目不应加载，实际加载 %d 条", len(v.Segs))
	}
	if !strings.Contains(v.Issues[0].Reason, "首行") {
		t.Errorf("问题应指出首行错误：%s", v.Issues[0].Reason)
	}
}

// TestValidateMisorderedLabel 命令后错位 #标签|描述 → 判错、不加载（防描述被当命令）。
func TestValidateMisorderedLabel(t *testing.T) {
	content := "echo hello\n#标签|这是描述不该执行\n"
	v := Validate(content)
	if len(v.Issues) == 0 {
		t.Fatal("命令后错位标签行应判为不规范")
	}
	found := false
	for _, is := range v.Issues {
		if strings.Contains(is.Reason, "#说明行只能在条目首行") {
			found = true
		}
	}
	if !found {
		t.Errorf("应报告 # 说明行错位：%+v", v.Issues)
	}
	if len(v.Segs) != 0 {
		t.Fatalf("错位条目不应加载，实际加载 %d 条", len(v.Segs))
	}
}

// TestValidateEmptyLabelOrDesc 空标签/空描述/缺| → 判错。
func TestValidateEmptyLabelOrDesc(t *testing.T) {
	cases := []struct {
		name, content, want string
	}{
		{"空标签", "#|描述\necho hi\n", "标签不能为空"},
		{"空描述", "#标签|\necho hi\n", "描述不能为空"},
		{"缺竖线", "#标签无竖线\necho hi\n", "|"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			v := Validate(c.content)
			if len(v.Issues) == 0 {
				t.Fatalf("%s 应判错", c.name)
			}
			joined := ""
			for _, is := range v.Issues {
				joined += is.Reason + " "
			}
			if !strings.Contains(joined, c.want) {
				t.Errorf("应包含「%s」，实际：%s", c.want, joined)
			}
			if len(v.Segs) != 0 {
				t.Errorf("非法条目不应加载：%d", len(v.Segs))
			}
		})
	}
}

// TestValidateNoCommand 只有标签描述没命令 → 判错。
func TestValidateNoCommand(t *testing.T) {
	v := Validate("#端口|只有说明没有命令\n")
	if len(v.Issues) == 0 || len(v.Segs) != 0 {
		t.Fatalf("空条目应判错且不加载：issues=%d segs=%d", len(v.Issues), len(v.Segs))
	}
}

// TestValidateMixed 合法与非法混排：合法加载、非法报错，行号正确。
func TestValidateMixed(t *testing.T) {
	content := `#合法一|正常
echo ok

ss -tulnp
#错位|描述

#合法二|正常
echo ok2
`
	v := Validate(content)
	if len(v.Segs) != 2 {
		t.Fatalf("应加载 2 条合法，实际 %d", len(v.Segs))
	}
	if len(v.Issues) == 0 {
		t.Fatal("错位条目应报错")
	}
	// 第二个块（ss 命令）从第 4 行开始。
	if v.Issues[0].Line != 4 {
		t.Errorf("问题行号应为 4，实际 %d", v.Issues[0].Line)
	}
}
