package cli

import (
	"np/internal/param"
)

// fillParams 在执行/打印前解析命令体里的 <说明：提示> 占位符，逐个提示填写，
// 返回替换后的实际命令。ok=false 表示用户取消（某项留空）或替换未完成，调用方须中止。
//
// 关键：复用 a.promptLine（内部退出 raw、复用 Term.in 同一个 reader、再恢复 raw），
// 避免另起 Scanner 与 raw 逐键读取的双缓冲竞争导致快速输入丢字节。
func (a *App) fillParams(it CmdItem) (string, bool) {
	prompts := param.Prompts(it.Command)
	if len(prompts) == 0 {
		return it.Command, true // 无参数：原样返回
	}

	values := make(map[string]string, len(prompts))
	for _, p := range prompts {
		ans := a.promptLine("请填写【" + p + "】（直接回车 = 取消执行）：")
		if ans == "" {
			a.status = "已取消：参数【" + p + "】未填写，命令未执行"
			return "", false
		}
		values[p] = ans
	}

	// 防御性复核：只检查待填项是否都有值，不重扫结果串——
	// 用户填入值本身若含 <说明：x>（如粘贴的说明文本）不应被误判为未填。
	if missing := param.Missing(prompts, values); len(missing) > 0 {
		a.status = "参数替换未完成（缺 " + joinPrompts(missing) + "），已取消执行"
		return "", false
	}
	filled := param.Fill(it.Command, values)
	return filled, true
}

// joinPrompts 把参数提示拼成展示串（详情/状态用）。
func joinPrompts(ps []string) string {
	out := ""
	for i, p := range ps {
		if i > 0 {
			out += "、"
		}
		out += p
	}
	return out
}
