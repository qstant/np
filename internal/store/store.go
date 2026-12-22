// Package store 负责命令库的扫描、解析与检索（三层结构）。
//
//	分类（目录） → 标签（文件） → 命令（段）
//
// 设计要点：
//  1. 目录树文本文件是唯一数据真源；SQLite 索引（internal/index）只做加速与内容快照。
//  2. 索引可缺失/损坏：store 能完全脱离索引工作（纯文件模式）。
//  3. 增量扫描：对比 mtime + size，未变的文件复用上次解析结果。
//  4. 内容快照可反向还原文件树（RestoreFromIndex），支持"只拷 db 也能恢复"。
package store

import (
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"np/internal/index"
	"np/internal/model"
	"np/internal/segfmt"
)

// MetaDir 库内元数据目录名（索引与日志存放处，扫描时跳过）。
const MetaDir = ".np"

// textExts 视为命令文件的扩展名：仅 .txt 与 .md 两种文本格式。
var textExts = map[string]bool{
	".txt": true, ".md": true,
}

// Store 命令库实例。
type Store struct {
	Root  string
	Cats  []*model.Category // 分类树（顶层节点，节点挂直属文件）
	Files []*model.File     // 全库命令文件
	Cmds  []model.Command   // 全库命令条目

	idx *index.Index

	states     map[string]index.FileState // 上次扫描的文件状态
	cache      map[string][]model.Command // 上次解析结果（增量复用）
	issueCache map[string][]FormatIssue   // 上次扫描的格式问题（增量复用）
	Issues     []FormatIssue              // 本次扫描全库格式问题汇总
	lastScan   time.Time
	err        error
}

// New 创建库实例（不立即扫描，需调用 Rescan）。
func New(root string) *Store {
	return &Store{Root: root, cache: map[string][]model.Command{}, issueCache: map[string][]FormatIssue{}}
}

// AttachIndex 挂载索引（可选）。挂载后扫描会自动增量同步索引。
func (s *Store) AttachIndex(x *index.Index) { s.idx = x }

// Index 返回当前挂载的索引（可能为 nil）。
func (s *Store) Index() *index.Index { return s.idx }

// Err 返回最近一次扫描的错误。
func (s *Store) Err() error { return s.err }

// LastScan 返回最近一次扫描时间。
func (s *Store) LastScan() time.Time { return s.lastScan }

// Rescan 全量重新扫描（指数级重建列表；未变文件仍复用缓存）。
func (s *Store) Rescan() error {
	_, e := s.scan(false)
	return e
}

// Rebuild 强制重新解析全部文件（忽略缓存）。
func (s *Store) Rebuild() error {
	_, e := s.scan(true)
	return e
}

// SyncIfChanged 轻量巡检：对比文件 mtime/size，有变化才重解析，返回是否发生变化。
func (s *Store) SyncIfChanged() (bool, error) {
	return s.scan(false)
}

// scan 扫描实现：force = true 时忽略缓存全量重解析。
func (s *Store) scan(force bool) (bool, error) {
	if s.Root == "" {
		return false, nil
	}
	if fi, e := os.Stat(s.Root); e != nil || !fi.IsDir() {
		if e == nil {
			e = os.ErrNotExist
		}
		s.err = e
		return false, e
	}
	prev := s.states
	if prev == nil {
		prev = map[string]index.FileState{}
	}
	if s.cache == nil {
		s.cache = map[string][]model.Command{}
	}

	cats, files, e := s.walk()
	if e != nil {
		s.err = e
		return false, e
	}

	changed := false
	nextStates := map[string]index.FileState{}
	nextCache := map[string][]model.Command{}
	nextIssueCache := map[string][]FormatIssue{}
	allIssues := make([]FormatIssue, 0)
	cmds := make([]model.Command, 0, len(s.Cmds))
	var toIndexFiles []model.File
	var toIndexCmds [][]model.Command

	for i := range files {
		f := files[i]
		old, had := prev[f.Rel]
		unchanged := had && old.Mtime == f.ModTime.Unix() && old.Size == f.Size
		var list []model.Command
		var issues []FormatIssue
		if s.issueCache == nil {
			s.issueCache = map[string][]FormatIssue{}
		}
		if unchanged && !force {
			if c, ok := s.cache[f.Rel]; ok {
				list = c
				issues = s.issueCache[f.Rel]
			} else {
				unchanged = false
			}
		}
		needParse := !unchanged || force
		if needParse {
			list, issues, _ = ParseFileStrict(*f)
			changed = true
		}
		f.Segs = len(list)
		nextStates[f.Rel] = index.FileState{Rel: f.Rel, Mtime: f.ModTime.Unix(), Size: f.Size, Segs: f.Segs}
		nextCache[f.Rel] = list
		nextIssueCache[f.Rel] = issues
		allIssues = append(allIssues, issues...)
		cmds = append(cmds, list...)
		if needParse {
			toIndexFiles = append(toIndexFiles, *f)
			toIndexCmds = append(toIndexCmds, list)
		}
	}

	// 检测被删除的文件
	for rel := range prev {
		if _, ok := nextStates[rel]; !ok {
			changed = true
			if s.idx != nil {
				_ = s.idx.RemoveFile(rel)
			}
		}
	}

	sort.SliceStable(allIssues, func(i, j int) bool {
		a, b := allIssues[i], allIssues[j]
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Line < b.Line
	})
	sortCmds(cmds)
	s.Cmds = cmds
	s.Files = files
	s.Cats = cats
	s.states = nextStates
	s.cache = nextCache
	s.issueCache = nextIssueCache
	s.Issues = allIssues
	s.lastScan = time.Now()

	// 索引增量同步
	if s.idx != nil {
		for i := range toIndexFiles {
			_ = s.idx.UpsertFile(toIndexFiles[i], toIndexCmds[i])
		}
		s.idx.SetLastScan(s.lastScan)
	}
	s.err = nil
	return changed, nil
}

// RebuildIndex 用当前扫描结果重建索引（清空后全量写入）。
func (s *Store) RebuildIndex() (int, error) {
	if s.idx == nil {
		return 0, nil
	}
	if e := s.idx.Clear(); e != nil {
		return 0, e
	}
	n := 0
	byFile := map[string][]model.Command{}
	for _, c := range s.Cmds {
		byFile[c.FileRel] = append(byFile[c.FileRel], c)
	}
	for _, f := range s.Files {
		if e := s.idx.UpsertFile(*f, byFile[f.Rel]); e != nil {
			return n, e
		}
		n++
	}
	s.idx.SetLastScan(time.Now())
	return n, nil
}

// ---------- 查询 ----------

// All 返回全库所有条目。
func (s *Store) All() []model.Command { return s.Cmds }

// Search 多关键词空格分隔，AND 匹配。
func (s *Store) Search(keywords []string) []model.Command {
	if len(keywords) == 0 {
		return s.All()
	}
	var out []model.Command
	for _, c := range s.Cmds {
		if c.Match(keywords) {
			out = append(out, c)
		}
	}
	return out
}

// Uncategorized 返回未分类条目（根目录下的散装命令文件）。
func (s *Store) Uncategorized() []model.Command {
	var out []model.Command
	for _, c := range s.Cmds {
		if c.SubPath == "" {
			out = append(out, c)
		}
	}
	return out
}

// ByCategory 返回指定分类下的全部条目（**含子分类递归**）。rel 为空 = 未分类。
func (s *Store) ByCategory(rel string) []model.Command {
	var out []model.Command
	for _, c := range s.Cmds {
		if rel == "" {
			if c.SubPath == "" {
				out = append(out, c)
			}
			continue
		}
		if c.SubPath == rel || strings.HasPrefix(c.SubPath, rel+"/") {
			out = append(out, c)
		}
	}
	return out
}

// ByFile 返回某个命令文件内的全部条目。
func (s *Store) ByFile(rel string) []model.Command {
	var out []model.Command
	for _, c := range s.Cmds {
		if c.FileRel == rel {
			out = append(out, c)
		}
	}
	return out
}

// FilesIn 返回某目录下的直属命令文件（rel 为空 = 库根）。
func (s *Store) FilesIn(rel string) []*model.File {
	var out []*model.File
	for _, f := range s.Files {
		if f.SubPath == rel {
			out = append(out, f)
		}
	}
	return out
}

// CategoryByRel 按相对路径查找分类节点（找不到返回 nil）。
func (s *Store) CategoryByRel(rel string) *model.Category {
	var found *model.Category
	for _, c := range s.Cats {
		c.Walk(func(n *model.Category) {
			if found == nil && n.Rel == rel {
				found = n
			}
		})
	}
	return found
}

// Stats 返回（分类数, 文件数, 命令数）。
func (s *Store) Stats() (int, int, int) {
	n := 0
	for _, c := range s.Cats {
		c.Walk(func(*model.Category) { n++ })
	}
	return n, len(s.Files), len(s.Cmds)
}

// ---------- 扫描辅助 ----------

func (s *Store) walk() ([]*model.Category, []*model.File, error) {
	var cats []*model.Category
	var files []*model.File
	entries, e := os.ReadDir(s.Root)
	if e != nil {
		return nil, nil, e
	}
	for _, en := range entries {
		if skipEntry(en.Name(), en.IsDir()) {
			continue
		}
		p := filepath.Join(s.Root, en.Name())
		if en.IsDir() {
			if c := s.walkDir(p, en.Name(), 0, &files); c != nil {
				cats = append(cats, c)
			}
			continue
		}
		if !isCmdFile(en.Name()) {
			continue
		}
		if f := s.fileMeta(p, en.Name(), "", ""); f != nil {
			files = append(files, f)
		}
	}
	return cats, files, nil
}

func (s *Store) walkDir(dir, rel string, depth int, files *[]*model.File) *model.Category {
	c := &model.Category{Name: filepath.Base(dir), Path: dir, Rel: rel, Depth: depth}
	entries, e := os.ReadDir(dir)
	if e != nil {
		return c
	}
	for _, en := range entries {
		if skipEntry(en.Name(), en.IsDir()) {
			continue
		}
		p := filepath.Join(dir, en.Name())
		childRel := rel + "/" + en.Name()
		if en.IsDir() {
			if ch := s.walkDir(p, childRel, depth+1, files); ch != nil {
				c.Children = append(c.Children, ch)
			}
			continue
		}
		if !isCmdFile(en.Name()) {
			continue
		}
		sub := rel
		cat := ""
		if i := strings.Index(rel, "/"); i >= 0 {
			cat = rel[:i]
		} else {
			cat = rel
		}
		if f := s.fileMeta(p, childRel, sub, cat); f != nil {
			c.Files = append(c.Files, f)
			*files = append(*files, f)
		}
	}
	return c
}

// fileMeta 读取文件元数据。
func (s *Store) fileMeta(path, rel, sub, cat string) *model.File {
	fi, e := os.Stat(path)
	if e != nil {
		return nil
	}
	name := filepath.Base(path)
	tag := strings.TrimSuffix(name, filepath.Ext(name))
	return &model.File{
		Name:     name,
		Tag:      tag,
		Path:     path,
		Rel:      filepath.ToSlash(rel),
		Category: cat,
		SubPath:  filepath.ToSlash(sub),
		Size:     fi.Size(),
		ModTime:  fi.ModTime(),
	}
}

// FormatIssue 带文件路径的格式问题（供 np check 与界面提示）。
type FormatIssue struct {
	File    string // 文件相对路径
	Line    int    // 行号
	Block   int    // 条目序号
	Reason  string // 原因
	Excerpt string // 出错片段
}

// ParseFileStrict 严格解析：只加载格式合法的条目，并返回格式问题列表。
// 非法条目（首行非 #标签|描述、空标签/描述、命令后错位 # 行、无命令体等）不加载。
func ParseFileStrict(f model.File) ([]model.Command, []FormatIssue, error) {
	data, e := os.ReadFile(f.Path)
	if e != nil {
		return nil, nil, e
	}
	v := segfmt.Validate(string(data))
	issues := make([]FormatIssue, 0, len(v.Issues))
	for _, is := range v.Issues {
		issues = append(issues, FormatIssue{
			File: filepath.ToSlash(f.Rel), Line: is.Line, Block: is.Block,
			Reason: is.Reason, Excerpt: is.Excerpt,
		})
	}
	out, _ := commandsFromSegs(f, v.Segs, segfmt.FormatStd)
	return out, issues, nil
}

// ParseFile 宽松解析（兼容既有调用）：仍保证执行文本只含纯命令。
func ParseFile(f model.File) ([]model.Command, error) {
	data, e := os.ReadFile(f.Path)
	if e != nil {
		return nil, e
	}
	segs, format := segfmt.Parse(string(data))
	return commandsFromSegs(f, segs, format)
}

// commandsFromSegs 把段列表转成命令条目。
func commandsFromSegs(f model.File, segs []segfmt.Segment, format segfmt.Format) ([]model.Command, error) {
	out := make([]model.Command, 0, len(segs))
	for i, sg := range segs {
		body := sg.Exec() // 执行文本：绝不含 # 标签/描述行
		if strings.TrimSpace(body) == "" {
			continue
		}
		out = append(out, model.Command{
			ID:       f.Rel + "#" + strconv.Itoa(i),
			Tag:      f.Tag,
			Label:    sg.Label,
			FileRel:  filepath.ToSlash(f.Rel),
			FilePath: f.Path,
			SegIdx:   i,
			Desc:     sg.Desc,
			Body:     body,
			Category: f.Category,
			SubPath:  f.SubPath,
			Format:   format.String(),
		})
	}
	return out, nil
}

// RestoreFromIndex 用索引中的内容快照还原命令文件（仅补齐缺失文件，不覆盖已存在内容）。
// 用于"只拷贝 np.db 也能恢复整个库"的场景。
func RestoreFromIndex(root string, x *index.Index) (int, error) {
	cmds, e := x.AllCommands()
	if e != nil {
		return 0, e
	}
	byFile := map[string][]model.Command{}
	var order []string
	for _, c := range cmds {
		if _, ok := byFile[c.FileRel]; !ok {
			order = append(order, c.FileRel)
		}
		byFile[c.FileRel] = append(byFile[c.FileRel], c)
	}
	created := 0
	for _, rel := range order {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if _, e := os.Stat(p); e == nil {
			continue // 已存在，不覆盖
		}
		if e := os.MkdirAll(filepath.Dir(p), 0o755); e != nil {
			return created, e
		}
		var segs []segfmt.Segment
		for _, c := range byFile[rel] {
			segs = append(segs, segfmt.Segment{
				Label: c.Label,
				Desc:  c.Desc,
				Body:  strings.Split(c.Body, "\n"),
			})
		}
		if e := os.WriteFile(p, []byte(segfmt.Render(segs)), 0o644); e != nil {
			return created, e
		}
		created++
	}
	return created, nil
}

// skipEntry 判断目录项是否跳过（隐藏项、元数据目录、logs）。
func skipEntry(name string, isDir bool) bool {
	if strings.HasPrefix(name, ".") {
		return true
	}
	if isDir && (name == "logs" || name == MetaDir) {
		return true
	}
	if !isDir && name == "logs" {
		return true
	}
	return false
}

// isCmdFile 判断是否为命令文件（按扩展名，无扩展名也接受）。
func isCmdFile(name string) bool {
	ext := strings.ToLower(filepath.Ext(name))
	if ext == "" {
		return true
	}
	return textExts[ext]
}

// sortCmds 排序：目录 → 标签 → 段序号。
func sortCmds(cmds []model.Command) {
	sort.SliceStable(cmds, func(i, j int) bool {
		a, b := cmds[i], cmds[j]
		if a.SubPath != b.SubPath {
			return a.SubPath < b.SubPath
		}
		if a.Tag != b.Tag {
			return a.Tag < b.Tag
		}
		return a.SegIdx < b.SegIdx
	})
}
