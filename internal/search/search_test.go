package search

import (
	"fmt"
	"testing"
	"time"
)

func sampleDocs() []Doc {
	return []Doc{
		{ID: "1", Fields: []Field{
			{Text: "端口", Weight: 10}, {Text: "查看监听端口", Weight: 6},
			{Text: "网络常用", Weight: 3}, {Text: "网络", Weight: 2}, {Text: "ss -tulnp", Weight: 1},
		}},
		{ID: "2", Fields: []Field{
			{Text: "路由", Weight: 10}, {Text: "查看路由表", Weight: 6},
			{Text: "网络常用", Weight: 3}, {Text: "网络", Weight: 2}, {Text: "ip route", Weight: 1},
		}},
		{ID: "3", Fields: []Field{
			{Text: "删除进程", Weight: 10}, {Text: "按端口杀掉占用进程", Weight: 6},
			{Text: "系统管理", Weight: 3}, {Text: "运维", Weight: 2}, {Text: "kill -9 PID", Weight: 1},
		}},
		{ID: "4", Fields: []Field{
			{Text: "磁盘", Weight: 10}, {Text: "查看磁盘空间占用", Weight: 6},
			{Text: "系统管理", Weight: 3}, {Text: "运维", Weight: 2}, {Text: "df -h", Weight: 1},
		}},
		{ID: "5", Fields: []Field{
			{Text: "连通", Weight: 10}, {Text: "测试到网关连通性", Weight: 6},
			{Text: "网络常用", Weight: 3}, {Text: "网络", Weight: 2}, {Text: "ping -c 3 8.8.8.8", Weight: 1},
		}},
	}
}

func ids(results []Result) []string {
	out := make([]string, 0, len(results))
	for _, r := range results {
		out = append(out, r.ID)
	}
	return out
}

func containsID(results []Result, id string) bool {
	for _, r := range results {
		if r.ID == id {
			return true
		}
	}
	return false
}

func TestKeyword(t *testing.T) {
	e := NewEngine(sampleDocs())
	r := e.Search("路由", Options{Limit: 10})
	if !containsID(r, "2") {
		t.Errorf("关键词「路由」应命中文档2，实际 %v", ids(r))
	}
	if r[0].ID != "2" {
		t.Errorf("「路由」最高分应是文档2，实际 %s", r[0].ID)
	}
}

func TestNoSemanticExpansion(t *testing.T) {
	// 语义检索已取消：sampleDocs 里没有字段字面含 port/del，搜 port/del 不应命中。
	e := NewEngine(sampleDocs())
	r := e.Search("port", Options{Limit: 10})
	if containsID(r, "1") || containsID(r, "3") {
		t.Errorf("语义已取消，port 不应靠同义词命中端口条目，实际 %v", ids(r))
	}
	r2 := e.Search("del", Options{Limit: 10})
	if containsID(r2, "3") {
		t.Errorf("语义已取消，del 不应靠同义词命中删除进程，实际 %v", ids(r2))
	}
}

func TestMultiKeywordAND(t *testing.T) {
	e := NewEngine(sampleDocs())
	// 多关键字 AND：「进程 端口」应命中文档3（描述含"按端口杀掉占用进程"）。
	r := e.Search("进程 端口", Options{Limit: 10})
	if !containsID(r, "3") {
		t.Errorf("多关键字 AND「进程 端口」应命中文档3，实际 %v", ids(r))
	}
	if containsID(r, "2") {
		t.Errorf("AND 模式不应命中只讲路由的文档2，实际 %v", ids(r))
	}
	// 「磁盘 网关」两个词不在同一条，应无命中。
	r2 := e.Search("磁盘 网关", Options{Limit: 10})
	if len(r2) != 0 {
		t.Errorf("AND 模式无共同命中应返回空，实际 %v", ids(r2))
	}
}

func TestSubsequenceFuzzy(t *testing.T) {
	// fzf 子序列：字符按顺序出现即可，不必连续。
	e := NewEngine([]Doc{{ID: "x", Fields: []Field{
		{Text: "ss -tulnp", Weight: 1},
	}}})
	if !Match("stlp", "ss -tulnp") {
		t.Error("子序列 stlp 应命中 ss -tulnp")
	}
	if Match("plts", "ss -tulnp") {
		t.Error("乱序 plts 不应命中 ss -tulnp")
	}
	r := e.Search("stlp", Options{Limit: 10})
	if !containsID(r, "x") {
		t.Errorf("子序列检索应命中，实际 %v", ids(r))
	}
}

func TestCaseInsensitive(t *testing.T) {
	if !Match("DF", "df -h") {
		t.Error("大小写不敏感：DF 应命中 df -h")
	}
	if !Match("kill", "KILL -9 PID") {
		t.Error("大小写不敏感：kill 应命中 KILL -9 PID")
	}
}

func TestTagWeightPriority(t *testing.T) {
	e := NewEngine(sampleDocs())
	// 搜「磁盘」：标签命中的文档4 得分应高于其他。
	r := e.Search("磁盘", Options{Limit: 10})
	if len(r) == 0 || r[0].ID != "4" {
		t.Errorf("标签加权排序，文档4 应第一，实际 %v", ids(r))
	}
}

func TestLimit(t *testing.T) {
	e := NewEngine(sampleDocs())
	r := e.Search("网络", Options{Limit: 2})
	if len(r) != 2 {
		t.Errorf("Limit=2 应返回 2 条，实际 %d", len(r))
	}
}

func TestPerformance100K(t *testing.T) {
	docs := make([]Doc, 0, 100000)
	words := []string{"端口", "路由", "磁盘", "进程", "网络", "内存", "日志", "服务", "备份", "编译"}
	for i := 0; i < 100000; i++ {
		a := words[i%len(words)]
		b := words[(i*7+3)%len(words)]
		docs = append(docs, Doc{ID: fmt.Sprint(i), Fields: []Field{
			{Text: a, Weight: 10}, {Text: "查看" + b + "信息", Weight: 6},
			{Text: "分类", Weight: 2}, {Text: fmt.Sprintf("cmd --opt %d", i), Weight: 1},
		}})
	}
	t0 := time.Now()
	e := NewEngine(docs)
	build := time.Since(t0)
	t1 := time.Now()
	// 多关键字 AND：样本里没有同时含两词的文档，单关键字验证海量数据查询性能。
	r := e.Search("端口", Options{Limit: 20})
	q := time.Since(t1)
	if q > 3*time.Second {
		t.Errorf("查询过慢: %v", q)
	}
	if len(r) == 0 {
		t.Error("海量数据查询应有结果")
	}
	t.Logf("10万条：建引擎 %v，查询 %v，命中库 %d（返回 %d）", build, q, e.Len(), len(r))
}
