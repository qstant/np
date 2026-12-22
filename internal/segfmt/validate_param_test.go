package segfmt

import (
	"strings"
	"testing"

	"np/internal/param"
)

// TestValidateWithParams 含 <说明：> 参数占位符的命令必须是合法条目：
// 标签行里的 <说明：> 只作描述，命令体里的 <说明：> 必须原样保留进 Body/Exec，
// 且不能触发"命令后再插 # 行"之类误判。
func TestValidateWithParams(t *testing.T) {
	doc := `#提交代码|提交当前改动 <说明：提交信息>
git add -A
git commit -m "<说明：提交信息>"

#查端口|查看指定端口 <说明：端口>
ss -tulnp | grep <说明：端口>
`
	v := Validate(doc)
	if len(v.Issues) != 0 {
		t.Fatalf("不应有问题，实际 %d 条: %+v", len(v.Issues), v.Issues)
	}
	if len(v.Segs) != 2 {
		t.Fatalf("应有 2 个合法段，实际 %d", len(v.Segs))
	}
	// 命令体里的占位符必须原样保留，供执行前填写。
	if !strings.Contains(v.Segs[0].Exec(), "<说明：提交信息>") {
		t.Fatalf("命令体占位符丢失: %q", v.Segs[0].Exec())
	}
	if !strings.Contains(v.Segs[1].Exec(), "<说明：端口>") {
		t.Fatalf("命令体占位符丢失: %q", v.Segs[1].Exec())
	}
	// 描述里的 <说明：> 是给人看的注释，不该进入命令本体。
	if strings.Contains(v.Segs[0].Exec(), "提交当前改动") {
		t.Fatalf("描述文字混入命令体: %q", v.Segs[0].Exec())
	}
}

// TestParamPromptsFromSegment 从段的标签/描述/命令体提取参数提示，供 UI 展示。
func TestParamPromptsFromSegment(t *testing.T) {
	segs := ParseSegments("#git提交|提交 <说明：提交信息>\ngit commit -m \"<说明：提交信息>\"")
	if len(segs) != 1 {
		t.Fatalf("段数=%d", len(segs))
	}
	got := param.Prompts(segs[0].Label + "|" + segs[0].Desc + "\n" + segs[0].Exec())
	if len(got) != 1 || got[0] != "提交信息" {
		t.Fatalf("参数提示=%v", got)
	}
}
