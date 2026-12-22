package cli

import (
	"sort"
	"strings"

	"np/internal/model"
	"np/internal/param"
	"np/internal/search"
	"np/internal/store"
)

// Mode 交互模式：执行 / 只打印 / 捕获执行（不退出面板，可连续执行）。
type Mode int

const (
	ModeExec    Mode = iota // n：选中后终端接管执行，执行完退出面板
	ModePrint               // p：选中后只打印命令
	ModeCapture             // np：面板内捕获执行，执行完回到面板可连续执行
	ModeEdit                // ne：直接进入编辑维护视图（目录树+文件命令管理）
)

// View 当前视图层级。
type View int

const (
	ViewCategory View = iota // 目录浏览视图（显示当前目录的直接子目录）
	ViewCommand              // 命令列表（叶子目录的直属命令 / 全库）
	ViewSearch               // 搜索结果列表（跨目录）
)

// 目录层级上限：最多 3 级（顶层=1，子=2，孙=3；根=0 是库根，不算分类）。
const MaxDirLevel = 3

// DirNode 目录浏览的一个节点。Children 只含直接子目录，Cmds 只含直属文件命令（非递归）。
type DirNode struct {
	Rel      string    // 相对库根路径（"" = 库根）
	Name     string    // 目录显示名（库根 = "全部命令"）
	Level    int       // 层级：根=0，顶层=1，最多 MaxDirLevel
	Children []string  // 直接子目录的 rel（排序）
	Cmds     []CmdItem // 本目录直属命令（非递归）
}

// DirEntry 目录浏览列表的一项。
type DirEntry struct {
	Rel        string // 子目录 rel；特殊值 "__ALL__" = 全库入口
	Name       string
	Level      int
	ChildCount int  // 直接子目录数
	CmdCount   int  // 直属命令数
	Global     bool // 是否全库入口
}

// CmdItem 命令列表的一项（已按新格式拆好字段）。
type CmdItem struct {
	Index   int      // 列表序号（1 起）
	Label   string   // 标签（#行 | 前，或文件名）
	Desc    string   // 描述（#行 | 后）
	Command string   // 具体命令（完整，多行用 \n）
	Cat     string   // 所属目录显示名（相对路径，根=全部命令）
	FileRel string   // 所在文件相对路径
	SegIdx  int      // 段序号
	ID      string   // 唯一键
	Params  []string // 待填参数提示（命令体里的 <说明：...>，去重）
}

// Data 交互所需的全部数据（加载一次，增删改后 Reload）。
type Data struct {
	Root     string
	st       *store.Store
	dirs     map[string]*DirNode // rel → 节点；"" 为库根
	allCmds  []CmdItem           // 全库命令（全库入口 / 搜索引擎共用来源）
	engine   *search.Engine      // 本地 fzf 模糊检索引擎（全库）
	itemByID map[string]CmdItem  // 结果 ID → 条目，供搜索结果反查
	issues   []store.FormatIssue // 命令格式问题（不规范条目未加载）
}

// LoadData 扫描库根目录，基于 store 的 Category 树构建目录导航数据。
func LoadData(root string) (*Data, error) {
	st := store.New(root)
	if err := st.Rescan(); err != nil {
		return nil, err
	}
	d := &Data{Root: root, st: st, issues: st.Issues, dirs: map[string]*DirNode{}}
	// 库根节点（Level 0，相对路径 ""）。
	d.dirs[""] = &DirNode{Rel: "", Name: "全部命令", Level: 0}
	// 顶层分类按目录名排序。
	tops := append([]*model.Category(nil), st.Cats...)
	sort.SliceStable(tops, func(i, j int) bool { return tops[i].Name < tops[j].Name })
	for _, c := range tops {
		d.addDir(c, "")
	}
	// 子节点在 addDir 递归时已挂到各自父节点；这里确保根的直接子目录有序。
	sort.Strings(d.dirs[""].Children)
	// 为每个目录节点填充直属命令。
	bySub := map[string][]model.Command{}
	for _, c := range st.Cmds {
		bySub[c.SubPath] = append(bySub[c.SubPath], c)
	}
	for rel, node := range d.dirs {
		node.Cmds = toItems(bySub[rel])
	}
	// 全库命令。
	d.allCmds = toItems(st.All())
	// 构建本地 fzf 模糊检索引擎。
	d.buildEngine()
	return d, nil
}

// addDir 把一个 Category（含其子树）登记到 dirs，并挂到父节点的 Children。
func (d *Data) addDir(c *model.Category, parentRel string) {
	if c == nil {
		return
	}
	level := strings.Count(c.Rel, "/") + 1
	node := &DirNode{Rel: c.Rel, Name: c.Name, Level: level}
	d.dirs[c.Rel] = node
	// 把自己挂到父节点的直接子目录（根由 LoadData 统一挂）。
	if parentRel != "" || c.Rel != "" {
		if parent := d.dirs[parentRel]; parent != nil {
			parent.Children = append(parent.Children, c.Rel)
		}
	}
	// 递归登记子节点；每个子节点会把自己的 rel 追加到本节点 Children。
	kids := append([]*model.Category(nil), c.Children...)
	sort.SliceStable(kids, func(i, j int) bool { return kids[i].Name < kids[j].Name })
	for _, ch := range kids {
		d.addDir(ch, c.Rel)
	}
}

// dirEntries 返回某目录的直接子目录浏览项。
// 根目录：第一行固定为「全部命令」入口（默认选中项），其后才是各一级分类。
// 名字只写主题「全部命令」，不带（跨目录）之类后缀。
func (d *Data) dirEntries(rel string) []DirEntry {
	node := d.dirs[rel]
	if node == nil {
		return nil
	}
	out := make([]DirEntry, 0, len(node.Children)+1)
	if rel == "" {
		out = append(out, DirEntry{
			Rel: "__ALL__", Name: "全部命令", Global: true, CmdCount: len(d.allCmds),
		})
	}
	for _, childRel := range node.Children {
		ch := d.dirs[childRel]
		if ch == nil {
			continue
		}
		out = append(out, DirEntry{
			Rel: ch.Rel, Name: ch.Name, Level: ch.Level,
			ChildCount: len(ch.Children), CmdCount: len(ch.Cmds),
		})
	}
	return out
}

// parentRel 返回上一级目录 rel（根的上级仍是根）。
func parentRel(rel string) string {
	if i := strings.LastIndex(rel, "/"); i >= 0 {
		return rel[:i]
	}
	return ""
}

// dirPath 返回面包屑路径（用 / 连接，根显示为"根"，紧凑无多余符号）。
func (d *Data) dirPath(rel string) string {
	if rel == "" {
		return "根"
	}
	parts := strings.Split(rel, "/")
	var names []string
	cur := ""
	for _, p := range parts {
		if cur == "" {
			cur = p
		} else {
			cur += "/" + p
		}
		if n := d.dirs[cur]; n != nil {
			names = append(names, n.Name)
		} else {
			names = append(names, p)
		}
	}
	return "根/" + strings.Join(names, "/")
}

// buildEngine 用全库命令构建 fzf 模糊检索引擎，并记录 ID→条目映射供结果反查。
func (d *Data) buildEngine() {
	docs := make([]search.Doc, 0, len(d.st.All()))
	d.itemByID = make(map[string]CmdItem, len(d.allCmds))
	for _, it := range d.allCmds {
		d.itemByID[it.ID] = it
		docs = append(docs, search.Doc{ID: it.ID, Fields: []search.Field{
			{Text: it.Label, Weight: 10},  // 标签权重最高
			{Text: it.Desc, Weight: 6},    // 描述
			{Text: it.Cat, Weight: 2},     // 目录路径
			{Text: it.Command, Weight: 1}, // 命令本体
		}})
	}
	d.engine = search.NewEngine(docs)
}

// scopedPool 返回某个目录子树内的命令集合（rel="" 表示整库）。
// 子树判定与 store 一致：SubPath == rel 或以 rel+"/" 开头。
// 这样进入 a 的子目录1，只会拿到子目录1及其后代的命令，不会混进 a 下子目录2或别的分类。
func (d *Data) scopedPool(rel string) []CmdItem {
	if rel == "" {
		return d.allCmds
	}
	out := make([]CmdItem, 0)
	for _, it := range d.allCmds {
		if it.Cat == rel || strings.HasPrefix(it.Cat, rel+"/") {
			out = append(out, it)
		}
	}
	return out
}

// SearchInScope 在指定目录子树范围内做 fzf 风格模糊检索。rel="" 表示全库（用于「全部命令」）。
// 多关键字按空白切词、词间 AND；大小写不敏感的子序列模糊匹配；按相关度排序。
// 目录范围严格限定在 rel 子树内，不会混入兄弟目录或他分类的命令。
func (d *Data) SearchInScope(query, rel string) []CmdItem {
	pool := d.scopedPool(rel)
	if len(pool) == 0 || strings.TrimSpace(query) == "" {
		return nil
	}
	docs := make([]search.Doc, 0, len(pool))
	byID := make(map[string]CmdItem, len(pool))
	for _, it := range pool {
		byID[it.ID] = it
		docs = append(docs, search.Doc{ID: it.ID, Fields: []search.Field{
			{Text: it.Label, Weight: 10},
			{Text: it.Desc, Weight: 6},
			{Text: it.Cat, Weight: 2},
			{Text: it.Command, Weight: 1},
		}})
	}
	eng := search.NewEngine(docs)
	res := eng.Search(query, search.Options{Limit: 300})
	out := make([]CmdItem, 0, len(res))
	for _, r := range res {
		if it, ok := byID[r.ID]; ok {
			out = append(out, it)
		}
	}
	for i := range out {
		out[i].Index = i + 1
	}
	return out
}

// Search 全库 fzf 模糊检索（保留给非 TUI 场景/测试）。TUI 分层检索请用 SearchInScope。
func (d *Data) Search(query string) []CmdItem {
	return d.SearchInScope(query, "")
}

// FilterDirs 按目录名过滤当前层的子目录条目（目录层的检索=检索分类名称，不检索命令）。
// 用同一套 fzf 模糊匹配逻辑（子序列、大小写不敏感、多关键字 AND），而非简单子串。
// 保留「全部命令」入口：只要匹配（或不填关键词）就在第一行。
func (d *Data) FilterDirs(query string, entries []DirEntry) []DirEntry {
	q := strings.TrimSpace(query)
	if q == "" {
		return entries
	}
	terms := strings.Fields(strings.ToLower(q))
	out := make([]DirEntry, 0, len(entries))
	for _, e := range entries {
		name := strings.ToLower(e.Name)
		allHit := true
		for _, term := range terms {
			if !search.Match(term, name) {
				allHit = false
				break
			}
		}
		if allHit {
			out = append(out, e)
		}
	}
	return out
}

// toItems 把 model.Command 转成 CmdItem（标签/描述已由解析器从首行拆好）。
func toItems(cmds []model.Command) []CmdItem {
	out := make([]CmdItem, 0, len(cmds))
	for _, c := range cmds {
		label, desc := splitTagDesc(c)
		out = append(out, CmdItem{
			Label:   label,
			Desc:    desc,
			Command: c.Body, // 已保证只含命令本体，不含 # 标签/描述
			Cat:     displayCat(c),
			FileRel: c.FileRel,
			SegIdx:  c.SegIdx,
			ID:      c.ID,
			Params:  param.Prompts(c.Body),
		})
	}
	// 按 标签 → 文件 → 段序号 稳定排序，保证序号连续有序。
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		if a.Label != b.Label {
			return a.Label < b.Label
		}
		if a.FileRel != b.FileRel {
			return a.FileRel < b.FileRel
		}
		return a.SegIdx < b.SegIdx
	})
	for i := range out {
		out[i].Index = i + 1
	}
	return out
}

// splitTagDesc 取条目标签/描述：优先首行标签，其次文件标签，再次描述。
func splitTagDesc(c model.Command) (label, desc string) {
	label = strings.TrimSpace(c.Label)
	if label == "" {
		label = strings.TrimSpace(c.Tag)
	}
	desc = strings.TrimSpace(c.Desc)
	if label == "" {
		label = "(未命名)"
	}
	return label, desc
}

// displayCat 取命令的分类显示名（目录相对路径，根 = 全部命令）。
func displayCat(c model.Command) string {
	if c.SubPath != "" {
		return c.SubPath
	}
	return "全部命令"
}

// Reload 重新扫描（增删改命令后调用）。
func (d *Data) Reload() error {
	nd, err := LoadData(d.Root)
	if err != nil {
		return err
	}
	*d = *nd
	return nil
}
