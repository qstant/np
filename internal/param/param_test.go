package param

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	cases := []struct {
		name string
		in   string
		want []string // 只比对 Prompt 顺序
	}{
		{"单个全角", `git commit -m "<说明：提交信息>"`, []string{"提交信息"}},
		{"单个半角", `git commit -m "<说明:提交信息>"`, []string{"提交信息"}},
		{"冒号后空格", `echo <说明：   名字>`, []string{"名字"}},
		{"多个不同", `curl -H "<说明：请求头>" <说明：网址>`, []string{"请求头", "网址"}},
		{"相同只问一次", `<说明：路径> -o <说明：路径>`, []string{"路径"}},
		{"无标记", `echo hello`, nil},
		{"空提示忽略", `echo <说明：>`, nil},
		{"跨行不误匹配", "echo <说明：甲\n乙>", nil},
		{"中文冒号混排", `#端口|查看 <说明：端口> 状态`, []string{"端口"}},
		{"源码通用尖括号", `ss -tulnp | grep <端口>`, []string{"端口"}},
		{"通用多参数", `echo <名字> <值> <名字>`, []string{"名字", "值"}},
		{"两格式混合去重", `echo <说明：端口> <端口>`, []string{"端口"}},
		{"空名参数", `echo <>`, []string{""}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Prompts(c.in)
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("Prompts(%q)=%v, want %v", c.in, got, c.want)
			}
		})
	}
}

func TestFill(t *testing.T) {
	in := `git commit -m "<说明：提交信息>" && echo <说明：提交信息>/done <说明：分支>`
	values := map[string]string{
		"提交信息": "修复登录 bug",
		"分支":   "main",
	}
	got := Fill(in, values)
	want := `git commit -m "修复登录 bug" && echo 修复登录 bug/done main`
	if got != want {
		t.Fatalf("Fill=\n%q\nwant\n%q", got, want)
	}
	if n := len(Unfilled(got)); n != 0 {
		t.Fatalf("替换后仍有 %d 个未填占位符: %q", n, got)
	}
}

func TestFillMissingKeepsRaw(t *testing.T) {
	in := `echo <说明：甲> <说明：乙>`
	got := Fill(in, map[string]string{"甲": "A"})
	want := `echo A <说明：乙>`
	if got != want {
		t.Fatalf("Fill=%q, want %q", got, want)
	}
	if prompts := Prompts(got); !reflect.DeepEqual(prompts, []string{"乙"}) {
		t.Fatalf("未填=%v", prompts)
	}
}

func TestFillDollarSign(t *testing.T) {
	// 填入值含 $ 与反斜杠，不能被当作正则反向引用或转义吃掉。
	in := `echo "<说明：值>"`
	got := Fill(in, map[string]string{"值": "a$1\\b"})
	want := `echo "a$1\b"`
	if got != want {
		t.Fatalf("Fill=%q, want %q", got, want)
	}
}

func TestMissing(t *testing.T) {
	prompts := []string{"甲", "乙", "甲"}
	vals := map[string]string{"甲": "A"}
	if got := Missing(prompts, vals); !reflect.DeepEqual(got, []string{"乙"}) {
		t.Fatalf("Missing=%v, want [乙]", got)
	}
	if got := Missing(prompts, map[string]string{"甲": "A", "乙": "B"}); len(got) != 0 {
		t.Fatalf("全填应无缺失, got=%v", got)
	}
	// 填入值本身含占位符标记：不应影响"是否填全"的判定。
	vals2 := map[string]string{"甲": "值含 <说明：乙> 也OK", "乙": "B"}
	if got := Missing(prompts, vals2); len(got) != 0 {
		t.Fatalf("填入值含标记不应判缺失, got=%v", got)
	}
}

func TestHasCount(t *testing.T) {
	in := `echo <说明：路径> <说明：路径> <说明：端口>`
	if !Has(in) {
		t.Fatal("Has=false")
	}
	if c := Count(in); c != 2 {
		t.Fatalf("Count=%d, want 2", c)
	}
	if Has("echo plain") {
		t.Fatal("纯命令不该 Has=true")
	}
}
