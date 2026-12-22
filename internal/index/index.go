// Package index 提供 SQLite 索引层：索引 + 内容快照 + 使用统计。
//
// 设计原则：
//  1. 目录树文本文件是数据的唯一真源；本索引只是加速与快照，**可随时删除重建**。
//  2. 索引里同时保存命令内容快照（commands 表），因此只拷贝 np.db 也能还原整个库。
//  3. 增量同步：扫描时对比 mtime + size，未变的文件跳过重新解析。
//
// 使用纯 Go 驱动 modernc.org/sqlite，支持 CGO_ENABLED=0 交叉编译（手机/多平台可直接运行）。
package index

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"

	"np/internal/model"
)

// SchemaVersion 索引结构版本（变更时自动重建）。
const SchemaVersion = 3

// Index SQLite 索引实例。
type Index struct {
	db   *sql.DB
	Path string
}

// FileState 文件在索引中的状态（用于增量判断）。
type FileState struct {
	Rel   string
	Mtime int64
	Size  int64
	Segs  int
}

// UsageStat 使用统计行。
type UsageStat struct {
	CmdID    string
	Runs     int
	LastRun  int64
	LastCode int // 上次执行的退出码（0=成功，未知用 0 表示）
}

// Open 打开（或创建）索引文件，自动建表。
func Open(path string) (*Index, error) {
	if e := os.MkdirAll(filepath.Dir(path), 0o755); e != nil {
		return nil, e
	}
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)", path)
	db, e := sql.Open("sqlite", dsn)
	if e != nil {
		return nil, e
	}
	db.SetMaxOpenConns(1) // 单连接：避免并发写锁竞争
	x := &Index{db: db, Path: path}
	if e := x.migrate(); e != nil {
		_ = db.Close()
		return nil, e
	}
	return x, nil
}

// Close 关闭索引。
func (x *Index) Close() error {
	if x == nil || x.db == nil {
		return nil
	}
	return x.db.Close()
}

// migrate 建表（幂等）；结构版本变化时重建。
func (x *Index) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS meta(k TEXT PRIMARY KEY, v TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS files(
			rel        TEXT PRIMARY KEY,
			category   TEXT NOT NULL DEFAULT '',
			sub_path   TEXT NOT NULL DEFAULT '',
			name       TEXT NOT NULL DEFAULT '',
			tag        TEXT NOT NULL DEFAULT '',
			mtime      INTEGER NOT NULL DEFAULT 0,
			size       INTEGER NOT NULL DEFAULT 0,
			segs       INTEGER NOT NULL DEFAULT 0,
			format     TEXT NOT NULL DEFAULT 'v3'
		)`,
		`CREATE TABLE IF NOT EXISTS commands(
			id         TEXT PRIMARY KEY,
			file_rel   TEXT NOT NULL DEFAULT '',
			seg_idx    INTEGER NOT NULL DEFAULT 0,
			tag        TEXT NOT NULL DEFAULT '',
			label      TEXT NOT NULL DEFAULT '',
			category   TEXT NOT NULL DEFAULT '',
			sub_path   TEXT NOT NULL DEFAULT '',
			descr      TEXT NOT NULL DEFAULT '',
			body       TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE INDEX IF NOT EXISTS idx_cmd_file ON commands(file_rel)`,
		`CREATE INDEX IF NOT EXISTS idx_cmd_sub ON commands(sub_path)`,
		`CREATE TABLE IF NOT EXISTS usage(
			cmd_id   TEXT PRIMARY KEY,
			runs     INTEGER NOT NULL DEFAULT 0,
			last_run INTEGER NOT NULL DEFAULT 0
		)`,
		`CREATE TABLE IF NOT EXISTS favorites(
			kind TEXT NOT NULL,
			key  TEXT NOT NULL,
			ts   INTEGER NOT NULL DEFAULT 0,
			PRIMARY KEY(kind, key)
		)`,
	}
	for _, s := range stmts {
		if _, e := x.db.Exec(s); e != nil {
			return e
		}
	}
	// 兼容升级：usage 表补充 last_code（已存在则忽略）
	_, _ = x.db.Exec(`ALTER TABLE usage ADD COLUMN last_code INTEGER NOT NULL DEFAULT 0`)
	// 版本检查：不一致则清空重建
	var cur string
	_ = x.db.QueryRow(`SELECT v FROM meta WHERE k='schema_version'`).Scan(&cur)
	if cur != fmt.Sprint(SchemaVersion) {
		if e := x.Clear(); e != nil {
			return e
		}
		_, _ = x.db.Exec(`INSERT INTO meta(k,v) VALUES('schema_version',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`, fmt.Sprint(SchemaVersion))
	}
	return nil
}

// Clear 清空索引数据（保留表结构）。
func (x *Index) Clear() error {
	for _, t := range []string{"files", "commands"} {
		if _, e := x.db.Exec("DELETE FROM " + t); e != nil {
			return e
		}
	}
	_, _ = x.db.Exec(`INSERT INTO meta(k,v) VALUES('last_scan','') ON CONFLICT(k) DO UPDATE SET v=excluded.v`)
	return nil
}

// States 返回索引中全部文件状态（rel → FileState）。
func (x *Index) States() (map[string]FileState, error) {
	out := map[string]FileState{}
	rows, e := x.db.Query(`SELECT rel, mtime, size, segs FROM files`)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var st FileState
		if e := rows.Scan(&st.Rel, &st.Mtime, &st.Size, &st.Segs); e != nil {
			return out, e
		}
		out[st.Rel] = st
	}
	return out, rows.Err()
}

// UpsertFile 写入（或更新）一个文件及其全部命令快照。
func (x *Index) UpsertFile(f model.File, cmds []model.Command) error {
	tx, e := x.db.Begin()
	if e != nil {
		return e
	}
	defer func() { _ = tx.Rollback() }()

	if _, e := tx.Exec(`INSERT INTO files(rel,category,sub_path,name,tag,mtime,size,segs,format)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(rel) DO UPDATE SET category=excluded.category, sub_path=excluded.sub_path,
			name=excluded.name, tag=excluded.tag, mtime=excluded.mtime, size=excluded.size,
			segs=excluded.segs, format=excluded.format`,
		f.Rel, f.Category, f.SubPath, f.Name, f.Tag, f.ModTime.Unix(), f.Size, f.Segs, f.Format); e != nil {
		return e
	}
	if _, e := tx.Exec(`DELETE FROM commands WHERE file_rel=?`, f.Rel); e != nil {
		return e
	}
	stmt, e := tx.Prepare(`INSERT INTO commands(id,file_rel,seg_idx,tag,label,category,sub_path,descr,body)
		VALUES(?,?,?,?,?,?,?,?,?)`)
	if e != nil {
		return e
	}
	defer stmt.Close()
	for _, c := range cmds {
		if _, e := stmt.Exec(c.ID, c.FileRel, c.SegIdx, c.Tag, c.Label, c.Category, c.SubPath, c.Desc, c.Body); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// RemoveFile 从索引删除一个文件及其命令。
func (x *Index) RemoveFile(rel string) error {
	tx, e := x.db.Begin()
	if e != nil {
		return e
	}
	defer func() { _ = tx.Rollback() }()
	if _, e := tx.Exec(`DELETE FROM commands WHERE file_rel=?`, rel); e != nil {
		return e
	}
	if _, e := tx.Exec(`DELETE FROM files WHERE rel=?`, rel); e != nil {
		return e
	}
	return tx.Commit()
}

// SetLastScan 记录最近一次同步时间。
func (x *Index) SetLastScan(t time.Time) {
	_, _ = x.db.Exec(`INSERT INTO meta(k,v) VALUES('last_scan',?) ON CONFLICT(k) DO UPDATE SET v=excluded.v`,
		t.Format(time.RFC3339))
}

// Counts 返回索引中的文件数与命令数。
func (x *Index) Counts() (files, cmds int, err error) {
	if e := x.db.QueryRow(`SELECT COUNT(*) FROM files`).Scan(&files); e != nil {
		return 0, 0, e
	}
	if e := x.db.QueryRow(`SELECT COUNT(*) FROM commands`).Scan(&cmds); e != nil {
		return files, 0, e
	}
	return files, cmds, nil
}

// BumpUsage 记录一次执行（次数 +1、更新时间、记录退出码）。仅索引侧数据，不影响文件。
func (x *Index) BumpUsage(cmdID string, exitCode int) error {
	_, e := x.db.Exec(`INSERT INTO usage(cmd_id,runs,last_run,last_code) VALUES(?,1,?,?)
		ON CONFLICT(cmd_id) DO UPDATE SET runs=runs+1, last_run=excluded.last_run, last_code=excluded.last_code`,
		cmdID, time.Now().Unix(), exitCode)
	return e
}

// LastRun 查询某条命令：运行次数 / 最近运行时间 / 上次退出码。
func (x *Index) LastRun(cmdID string) (runs int, lastRun int64, lastCode int, err error) {
	e := x.db.QueryRow(`SELECT runs,last_run,last_code FROM usage WHERE cmd_id=?`, cmdID).
		Scan(&runs, &lastRun, &lastCode)
	if e == sql.ErrNoRows {
		return 0, 0, 0, nil
	}
	return runs, lastRun, lastCode, e
}

// SetFavorite 设置 / 取消收藏。
func (x *Index) SetFavorite(kind, key string, on bool) error {
	if on {
		_, e := x.db.Exec(`INSERT INTO favorites(kind,key,ts) VALUES(?,?,?)
			ON CONFLICT(kind,key) DO UPDATE SET ts=excluded.ts`, kind, key, time.Now().Unix())
		return e
	}
	_, e := x.db.Exec(`DELETE FROM favorites WHERE kind=? AND key=?`, kind, key)
	return e
}

// Favorites 返回某类的收藏集合。
func (x *Index) Favorites(kind string) (map[string]bool, error) {
	out := map[string]bool{}
	rows, e := x.db.Query(`SELECT key FROM favorites WHERE kind=?`, kind)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var k string
		if e := rows.Scan(&k); e != nil {
			return out, e
		}
		out[k] = true
	}
	return out, rows.Err()
}

// UsageOf 查询某条命令的运行次数与最近运行时间。
func (x *Index) UsageOf(cmdID string) (runs int, lastRun int64, err error) {
	e := x.db.QueryRow(`SELECT runs,last_run FROM usage WHERE cmd_id=?`, cmdID).Scan(&runs, &lastRun)
	if e == sql.ErrNoRows {
		return 0, 0, nil
	}
	return runs, lastRun, e
}

// UsageMap 返回全部使用统计（cmd_id → UsageStat），供 UI 排序与展示。
func (x *Index) UsageMap() (map[string]UsageStat, error) {
	out := map[string]UsageStat{}
	rows, e := x.db.Query(`SELECT cmd_id,runs,last_run,last_code FROM usage`)
	if e != nil {
		return out, e
	}
	defer rows.Close()
	for rows.Next() {
		var u UsageStat
		if e := rows.Scan(&u.CmdID, &u.Runs, &u.LastRun, &u.LastCode); e != nil {
			return out, e
		}
		out[u.CmdID] = u
	}
	return out, rows.Err()
}

// TopUsage 返回使用次数最高的前 n 条命令 ID。
func (x *Index) TopUsage(n int) ([]UsageStat, error) {
	if n <= 0 {
		n = 20
	}
	rows, e := x.db.Query(`SELECT cmd_id,runs,last_run FROM usage WHERE runs>0 ORDER BY runs DESC, last_run DESC LIMIT ?`, n)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []UsageStat
	for rows.Next() {
		var u UsageStat
		if e := rows.Scan(&u.CmdID, &u.Runs, &u.LastRun); e != nil {
			return out, e
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SearchCommands 用 SQL 做关键词检索（多关键词 AND，忽略大小写）。
func (x *Index) SearchCommands(keywords []string, limit int) ([]model.Command, error) {
	where := []string{}
	args := []any{}
	for _, kw := range keywords {
		kw = strings.TrimSpace(kw)
		if kw == "" {
			continue
		}
		where = append(where, `(lower(category) LIKE ? OR lower(sub_path) LIKE ? OR lower(tag) LIKE ? OR lower(label) LIKE ? OR lower(descr) LIKE ? OR lower(body) LIKE ?)`)
		p := "%" + strings.ToLower(kw) + "%"
		args = append(args, p, p, p, p, p, p)
	}
	q := `SELECT id,file_rel,seg_idx,tag,label,category,sub_path,descr,body FROM commands`
	if len(where) > 0 {
		q += " WHERE " + strings.Join(where, " AND ")
	}
	q += " ORDER BY sub_path, tag, seg_idx"
	if limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", limit)
	}
	return x.queryCommands(q, args...)
}

// AllCommands 返回索引中全部命令快照。
func (x *Index) AllCommands() ([]model.Command, error) {
	return x.queryCommands(`SELECT id,file_rel,seg_idx,tag,label,category,sub_path,descr,body FROM commands ORDER BY sub_path, tag, seg_idx`)
}

// SnapshotFiles 返回索引中的文件清单（用于从 db 还原目录树）。
func (x *Index) SnapshotFiles() ([]model.File, error) {
	rows, e := x.db.Query(`SELECT rel,category,sub_path,name,tag,mtime,size,segs,format FROM files ORDER BY rel`)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []model.File
	for rows.Next() {
		var f model.File
		var mtime int64
		if e := rows.Scan(&f.Rel, &f.Category, &f.SubPath, &f.Name, &f.Tag, &mtime, &f.Size, &f.Segs, &f.Format); e != nil {
			return out, e
		}
		f.ModTime = time.Unix(mtime, 0)
		out = append(out, f)
	}
	return out, rows.Err()
}

func (x *Index) queryCommands(q string, args ...any) ([]model.Command, error) {
	rows, e := x.db.Query(q, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []model.Command
	for rows.Next() {
		var c model.Command
		if e := rows.Scan(&c.ID, &c.FileRel, &c.SegIdx, &c.Tag, &c.Label, &c.Category, &c.SubPath, &c.Desc, &c.Body); e != nil {
			return out, e
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DefaultPath 返回库根下的索引文件默认路径（.np/np.db）。
func DefaultPath(root string) string {
	return filepath.Join(root, ".np", "np.db")
}
