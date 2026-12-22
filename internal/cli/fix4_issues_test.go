package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"
)

// ===== 问题2：底部帮助区三行三列、整齐居中（样板） =====

// previewKeyItems 项目负责人画的样板：编辑预览层 9 项，行优先 3 列。
func previewKeyItems() []keyHint {
	return []keyHint{
		{"↑↓", "选命令"}, {"a", "追加"}, {"d", "删除"},
		{"e", "修改"}, {"←→", "看长命令"}, {"Esc", "返回目录"},
		{"^B", "返回目录"}, {"^Q", "退出"}, {"F1", "帮助"},
	}
}

// TestRenderKeyBarThreeColumns 固化：9 项在宽屏排成 3 行 3 列，整块居中，列内说明起点对齐。
func TestRenderKeyBarThreeColumns(t *testing.T) {
	lines := renderKeyBar(previewKeyItems(), 80)
	if len(lines) != 3 {
		t.Fatalf("9 项应排 3 行，实际 %d 行: %#v", len(lines), lines)
	}
	// 每行 3 项（用说明文本计数，注意“返回目录”等唯一文本）。
	for i, ln := range lines {
		n := 0
		for _, k := range []string{"选命令", "追加", "删除", "修改", "看长命令", "返回目录", "退出", "帮助"} {
			if strings.Contains(ln, k) {
				n++
			}
		}
		// 第 2/3 行含“返回目录”一次，其余按行统计；统一要求每行至少 2 项文本。
		if n < 2 {
			t.Errorf("第 %d 行含项过少(%d): %q", i+1, n, ln)
		}
	}
	// 逐行文本严格等于样板（键后单空格、列间紧凑均匀、整块居中）——防参差回退。
	// 列距 3（项目负责人 2026-12-22 令：紧凑一点），居中前导空格按新整块宽度计算。
	want := []string{
		"                    ↑↓ 选命令     a 追加        d 删除",
		"                    e 修改        ←→ 看长命令   Esc 返回目录",
		"                    ^B 返回目录   ^Q 退出       F1 帮助",
	}
	for i := range want {
		if got := stripANSI(lines[i]); got != want[i] {
			t.Errorf("第 %d 行与样板不符\n got=%q\nwant=%q", i+1, got, want[i])
		}
	}
}

// TestRenderKeyBarNoGapCollapse 固化：末行各项之间仍有列间距，绝不粘连（历史 bug：^B…^Q…F1 贴一起）。
func TestRenderKeyBarNoGapCollapse(t *testing.T) {
	lines := renderKeyBar(previewKeyItems(), 80)
	last := stripANSI(lines[2])
	// 末行 3 列各自的说明起点应彼此分开（连续两个说明文本之间必有 ≥2 空格）。
	for _, pair := range [][2]string{{"返回目录", "^Q"}, {"退出", "F1"}} {
		i := strings.Index(last, pair[0])
		j := strings.Index(last[i+len(pair[0]):], pair[1])
		if i >= 0 && j >= 0 {
			gap := last[i+len(pair[0]) : i+len(pair[0])+j]
			if strings.Count(gap, " ") < 2 {
				t.Errorf("末行列间距不足导致粘连: %q (间隔=%q)", last, gap)
			}
		}
	}
}

// TestRenderKeyBarNoTruncate 固化：窄屏优雅降列，绝不省略号截断、每项完整显示。
func TestRenderKeyBarNoTruncate(t *testing.T) {
	items := []keyHint{{"↑↓", "选命令"}, {"Enter", "执行/打印"}, {"^Q", "退出"}}
	for _, w := range []int{12, 24, 40} {
		lines := renderKeyBar(items, w)
		for _, ln := range lines {
			if strings.Contains(ln, "...") || strings.Contains(ln, "…") {
				t.Errorf("w=%d 不得省略号截断: %q", w, ln)
			}
		}
		joined := strings.Join(lines, "")
		for _, k := range []string{"选命令", "执行/打印", "退出"} {
			if !strings.Contains(joined, k) {
				t.Errorf("w=%d 仍须完整显示 %q, got %q", w, k, joined)
			}
		}
	}
}

// ===== 问题3：展开子目录颜色随层级区分 =====

// TestEditDirColorByDepth 固化：一级目录(cDir)与子目录(cWarn)配色不同，文件(cFile)又不同。
func TestEditDirColorByDepth(t *testing.T) {
	// 直接验证配色分支所用的颜色常量互不相同（防止后续改回同色导致层级难辨）。
	if lipgloss.Color(cDir) == lipgloss.Color(cWarn) {
		t.Error("一级目录色(cDir)与子目录色(cWarn)不能相同")
	}
	if lipgloss.Color(cWarn) == lipgloss.Color(cFile) {
		t.Error("子目录色(cWarn)与文件色(cFile)不能相同")
	}
}

// ===== 问题4：命令详情区封顶 1/3 =====

// TestDetailBoxCapOneThird 固化：renderDetailBox 内容高度不超过传入的 contentH，超长内容产生滚动（行数不超框）。
func TestDetailBoxCapOneThird(t *testing.T) {
	// 造一个远超屏高的详情正文（命令占 40 行）。
	var b strings.Builder
	b.WriteString("─ 命令详情 ─\n")
	for i := 0; i < 40; i++ {
		b.WriteString("【命令】 echo line-" + string(rune('a'+i%26)) + "\n")
	}
	body := strings.TrimRight(b.String(), "\n")
	m := &tuiModel{}
	contentH := 8 // 模拟 24 行屏的 1/3
	box := m.renderDetailBox(body, contentH, 40)
	// renderDetailBox 输出 = 内容 contentH 行 + 上下边框 2 行。
	lines := strings.Split(box, "\n")
	if len(lines) != contentH+2 {
		t.Errorf("详情框行数应为 contentH+2=%d，实际 %d（详情区未封顶）", contentH+2, len(lines))
	}
}

// ===== 问题1：编辑器可执行预检与回退 =====

// TestProbeExecutable 固化：预检能识别可执行文件（/bin/sh 或 /bin/true）与不存在路径。
func TestProbeExecutable(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows 无 /bin/true")
	}
	good := "/bin/true"
	if _, err := os.Stat(good); err == nil {
		if err := probeExecutable(good); err != nil {
			t.Errorf("/bin/true 应可执行，预检却失败: %v", err)
		}
	}
	bad := filepath.Join(os.TempDir(), "np-no-such-binary-xyz")
	if err := probeExecutable(bad); err == nil {
		t.Error("不存在的二进制预检应失败")
	}
}

// TestEditorEnvNoDeadTerminfo 固化：editorEnv 不保留编译期写死的 TERMINFO，避免全屏编辑报 Error opening terminal。
func TestEditorEnvNoDeadTerminfo(t *testing.T) {
	t.Setenv("TERMINFO", "/tmp/ncurses-arm64/share/terminfo")
	env := editorEnv()
	for _, kv := range env {
		if strings.HasPrefix(kv, "TERMINFO=/tmp/ncurses-arm64") {
			t.Errorf("不应保留编译期死路径 TERMINFO: %s", kv)
		}
	}
}

// ===== 问题2 补充：多屏宽行为逐项固化（防止批量 pass 掩盖单项回归） =====

// TestKeyBarWide3Cols 宽屏=3 列 3 行。
func TestKeyBarWide3Cols(t *testing.T) {
	lines := renderKeyBar(previewKeyItems(), 80)
	if len(lines) != 3 {
		t.Fatalf("宽屏应 3 行，实际 %d", len(lines))
	}
	for _, want := range []string{"选命令", "看长命令", "返回目录", "F1 帮助"} {
		if !strings.Contains(strings.Join(lines, "\n"), want) {
			t.Errorf("宽屏缺项 %q", want)
		}
	}
}

// TestKeyBarNeverDowngrade 固化项目负责人 2026-12-22 令：帮助栏绝不因窄屏降列，
// 任意宽度都恒 3 行（≤3 行），不占满屏把详情挤没。旧行为（5 行/9 行）已废弃。
func TestKeyBarNeverDowngrade(t *testing.T) {
	// w≥34（传宽）时三列恒装得下：恒 3 行不降列。
	for _, w := range []int{80, 60, 48, 42, 38, 34, 36} {
		lines := renderKeyBar(cmdBrowseItemsForTest(), w)
		if len(lines) != 3 {
			t.Errorf("w=%d 帮助栏应恒 3 行，实际 %d: %#v", w, len(lines), lines)
		}
	}
	// 极窄屏（<34）三列物理装不下时允许降到 2/1 列保完整，但绝不省略号截断。
	joined := strings.Join(renderKeyBar(cmdBrowseItemsForTest(), 30), "\n")
	if strings.Contains(joined, "...") || strings.Contains(joined, "…") {
		t.Errorf("窄屏不得省略号截断: %q", joined)
	}
	for _, want := range []string{"选命令", "执行", "跳序", "复制", "返回", "滚动", "日志", "退出", "帮助"} {
		if !strings.Contains(joined, want) {
			t.Errorf("极窄屏仍须完整显示 %q: %q", want, joined)
		}
	}
}

// cmdBrowseItemsForTest 命令浏览层 9 项（文案已压短，与 tipHints 一致）。
func cmdBrowseItemsForTest() []keyHint {
	return []keyHint{
		{"↑↓", "选命令"}, {"Enter", "执行"}, {"数字", "跳序"},
		{"^K", "复制"}, {"^B", "返回"}, {"^U/^F", "滚动"},
		{"^L", "日志"}, {"^Q", "退出"}, {"F1", "帮助"},
	}
}

// TestKeyBarCentered 各屏宽整块居中：每行前导空格一致（同一块网格）。
func TestKeyBarCentered(t *testing.T) {
	for _, w := range []int{80, 60, 48} {
		lines := renderKeyBar(previewKeyItems(), w)
		lead := func(s string) int {
			n := 0
			for _, r := range s {
				if r == ' ' {
					n++
				} else {
					break
				}
			}
			return n
		}
		base := lead(stripANSI(lines[0]))
		if base <= 0 {
			t.Errorf("w=%d 应整块居中(前导空格>0)，实际 %q", w, lines[0])
		}
		for i, ln := range lines {
			if got := lead(stripANSI(ln)); got != base {
				t.Errorf("w=%d 第%d行前导空格 %d != 首行 %d（不齐）: %q", w, i+1, got, base, ln)
			}
		}
	}
}

// ===== v1.0.3：帮助栏恒定最多 3 列（修手机竖屏第四列截断成残缺"E"） =====

// TestEditTreeTipsNineItems 目录树层提示精简为 9 项 = 恰 3 列 × 3 行。
func TestEditTreeTipsNineItems(t *testing.T) {
	items := editTipItems(editLayerTree)
	if len(items) != 9 {
		t.Fatalf("目录树层提示应精简为 9 项，实际 %d 项: %#v", len(items), items)
	}
	lines := renderKeyBar(items, 38) // 手机竖屏典型宽度
	if len(lines) != 3 {
		t.Fatalf("9 项应排 3 行，实际 %d 行: %#v", len(lines), lines)
	}
	joined := strings.Join(lines, "\n")
	for _, want := range []string{"折叠展开", "预览文件", "建目录", "建文件", "改名删除", "退出", "帮助"} {
		if !strings.Contains(joined, want) {
			t.Errorf("树层帮助缺项 %q", want)
		}
	}
	// 旧长文案与新合并项不得再出现残缺四列布局的痕迹。
	for _, banned := range []string{"nano 编辑", "返回执行"} {
		if strings.Contains(joined, banned) {
			t.Errorf("树层帮助不应再出现旧文案 %q", banned)
		}
	}
}

// TestKeyBarNeverMoreThan3Cols 任何项数都不得排到第 4 列：超 9 项加行、不升列。
func TestKeyBarNeverMoreThan3Cols(t *testing.T) {
	// 11 项若升 4 列会排 3 行（旧 bug 行为）；现在必须 3 列 × 4 行。
	items := make([]keyHint, 0, 11)
	for i := 0; i < 11; i++ {
		items = append(items, keyHint{fmt.Sprintf("K%d", i+1), "测试"})
	}
	lines := renderKeyBar(items, 80)
	if len(lines) != 4 {
		t.Fatalf("11 项应 3 列 × 4 行（不升 4 列），实际 %d 行: %#v", len(lines), lines)
	}
	// 每行最多 3 项。
	for i, ln := range lines {
		if n := strings.Count(ln, "K"); n > 3 {
			t.Errorf("第 %d 行含 %d 项，超过 3 列上限: %q", i+1, n, ln)
		}
	}
}

// TestKeyBarNoWrapAtNarrowWidth 窄屏每行显示宽度不得超出传宽（防止终端折行截断行尾字）。
func TestKeyBarNoWrapAtNarrowWidth(t *testing.T) {
	for _, w := range []int{36, 38, 40, 48, 53} {
		for _, layer := range []int{editLayerTree, editLayerPreview} {
			items := editTipItems(layer)
			for _, ln := range renderKeyBar(items, w-2) {
				if dw := dispW(stripANSI(ln)); dw > w-2 {
					t.Errorf("layer=%d w=%d 行宽 %d 超出 %d 会折行截断: %q", layer, w, dw, w-2, ln)
				}
			}
		}
	}
}
