package migrate

import (
	"database/sql"
	"errors"
	"fmt"
)

// 本文件是「读取迁移状态」的唯一入口：命令行（up/down/status/version）与插件初始化
// 都只经由 SetState / ReadState / ReadStates 获取版本与脏标记。
//
// 为什么不直接用 golang-migrate 的 Migrate.Version()：
//  1. 该函数在 version == NilVersion(-1) 时固定返回 (0, false, ErrNilVersion)，
//     把 dirty 标记直接丢掉了（依赖源码 migrate.go:383-394）。
//  2. 而「首个迁移回滚失败」恰好会把版本写成 -1 + dirty=true：驱动的 SetVersion 专门保留
//     这一行（issue #330），目的就是让后续命令拒绝在脏库上继续执行。
//  3. 于是任何用 Version() 做展示或判断的地方，都会把「半回滚、脏」误报成「无版本、干净」；
//     而 Up()/Down()/Steps() 走的是驱动层 Version()，仍然能看到 dirty 并拒绝执行——
//     两套读法结论不一致，正是这个 bug 最难排查的地方。
//
// 结论：状态一律直读版本表（{prefix}schema_migrations 中 set_name 对应的一行），
// 原始值原样返回；需要「展示用版本号」时用 SetState.Summary / VersionOrZero 归一。

// SetState 版本表中某个集合的原始记录。没有记录时为零值（Version=0、Dirty=false）。
type SetState struct {
	Version int  // 版本表原值：-1 表示首个迁移回滚失败（此时必为脏）
	Dirty   bool // 迁移中断标记（脏标记），为真时 up/down 会被 golang-migrate 拒绝
}

// ReadStates 读取版本表中全部集合的状态
func ReadStates(prefix string) (map[string]SetState, error) {
	db, err := openStateDB()
	if err != nil {
		return nil, err
	}
	defer db.Close()
	return readStates(db, prefix)
}

// ReadState 读取单个集合的状态；该集合没有任何版本记录时返回零值。
func ReadState(set Set, prefix string) (SetState, error) {
	db, err := openStateDB()
	if err != nil {
		return SetState{}, err
	}
	defer db.Close()
	return readState(db, set, prefix)
}

// ReadStateWith 用调用方已有的连接池读取单个集合状态，不会新建也不会关闭连接。
func ReadStateWith(db *sql.DB, set Set, prefix string) (SetState, error) {
	return readState(db, set, prefix)
}

// readStates 读取全部集合，供 status / version 一次拿齐。
func readStates(db *sql.DB, prefix string) (map[string]SetState, error) {
	if err := EnsureVersionSchema(db, prefix); err != nil {
		return nil, err
	}
	query := `SELECT ` + setNameColumn + `, version, dirty FROM ` + quoteIdent(versionTableName(prefix))
	rows, err := db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("读取迁移版本表失败: %w", err)
	}
	defer rows.Close()

	states := make(map[string]SetState, 4)
	for rows.Next() {
		var name string
		var st SetState
		if err := rows.Scan(&name, &st.Version, &st.Dirty); err != nil {
			return nil, fmt.Errorf("读取迁移版本记录失败: %w", err)
		}
		states[name] = st
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("读取迁移版本记录失败: %w", err)
	}
	return states, nil
}

// readState 读取单个集合。
func readState(db *sql.DB, set Set, prefix string) (SetState, error) {
	if err := EnsureVersionSchema(db, prefix); err != nil {
		return SetState{}, err
	}
	query := `SELECT version, dirty FROM ` + quoteIdent(versionTableName(prefix)) +
		` WHERE ` + setNameColumn + ` = $1`
	var st SetState
	err := db.QueryRow(query, set.Key).Scan(&st.Version, &st.Dirty)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return SetState{}, nil
	case err != nil:
		return SetState{}, fmt.Errorf("读取集合 %s 的迁移版本失败: %w", set.Key, err)
	}
	return st, nil
}

// VersionOrZero 返回可直接比较或展示的版本号：把 -1 归一成 0。
// 仅用于「数迁移文件/展示」这类算术场景，判断是否脏以 Dirty 为准。
func (s SetState) VersionOrZero() int {
	if s.Version < 0 {
		return 0
	}
	return s.Version
}

// Summary 返回展示用的版本号与状态描述，把「-1 + dirty」这类原始记录翻译成人能看懂的话。
func (s SetState) Summary() (version int, desc string) {
	switch {
	case s.Version < 0:
		return 0, "存在脏数据（首个迁移回滚失败，版本记录为 -1）"
	case s.Dirty:
		return s.Version, "存在脏数据（有迁移失败）"
	default:
		return s.Version, "干净（无迁移失败）"
	}
}

// openStateDB 打开一条仅用于读取状态的连接池，由调用方（ReadState / ReadStates）负责 Close。
//
// 与迁移实例分开是有意为之：golang-migrate 的 postgres 驱动在 NewForSet 场景下会连带关闭
// 传入的连接池，把状态读取挂在迁移实例上会让两者生命周期互相牵连；而命令行多开一条空闲连接
// 的代价可以忽略。
func openStateDB() (*sql.DB, error) {
	db, err := sql.Open("postgres", dsn())
	if err != nil {
		return nil, fmt.Errorf("连接数据库失败: %w", err)
	}
	return db, nil
}
