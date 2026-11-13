package migrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/database/postgres"
)

// versionTableBase 迁移版本表的基础名（一行 = 一个集合，由 set_name 列区分）。
// 实际表名会带上数据库表前缀，见 versionTableName。
const versionTableBase = "schema_migrations"

// setNameColumn 集合名所在的列，与 CLI 的 --set 参数同名
const setNameColumn = "set_name"

// quoteIdent 给 SQL 标识符加双引号。
// PostgreSQL 会把未加引号的标识符折叠成小写，而 information_schema 与官方驱动都用原样名称比较，
// 因此版本表名（可能含大写前缀）必须始终带引号，避免建出两张不同的表。
func quoteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// versionTableName 返回带前缀的版本表名，与业务表前缀保持一致。
func versionTableName(prefix string) string {
	return prefix + versionTableBase
}

// validatePrefix 表前缀会被拼接进 SQL 标识符，只允许字母、数字、下划线
func validatePrefix(prefix string) error {
	for _, r := range prefix {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
		default:
			return fmt.Errorf("数据库表前缀 %q 不合法：只能包含字母、数字和下划线", prefix)
		}
	}
	// 标识符上限 63 字节，给版本的临时表后缀 _rebuild 留出余量
	if len(prefix)+len(versionTableBase)+len("_rebuild") > 63 {
		return fmt.Errorf("数据库表前缀 %q 过长：加前缀后的版本表名（含临时表后缀）超过 PostgreSQL 63 字节标识符上限", prefix)
	}
	return nil
}

// EnsureVersionSchema 确保版本表为「一行一个集合」的共享结构，幂等可重复执行。
//   - 新库：直接创建 {prefix}schema_migrations（set_name / version / dirty / updated_at）
//   - 历史库（版本表尚未带前缀）：把 schema_migrations 直接改名加上前缀，保留已完成记录，
//     避免升级后已执行的迁移被判定为未执行而重跑
//   - 已是 set_name 结构：直接返回（完成的迁移记录原样保留，不会重复执行）
//   - 更早的结构（golang-migrate 默认的 version 单列主键）：整表重建为新结构，原记录归入 set_name='main'
//
// 之所以需要覆盖版本读写：官方 postgres 驱动的 SetVersion 实现是 `TRUNCATE 整表 + INSERT`，
// 多个集合共用一张表时会让彼此互相清空，因此必须用本包的 setDriver 覆盖。
func EnsureVersionSchema(db *sql.DB, prefix string) error {
	if err := validatePrefix(prefix); err != nil {
		return err
	}
	table := versionTableName(prefix)

	exists, err := tableExists(db, table)
	if err != nil {
		return err
	}

	// 历史库兼容：版本表此前不带前缀，改名即可，记录不丢
	if !exists && prefix != "" {
		legacyExists, err := tableExists(db, versionTableBase)
		if err != nil {
			return err
		}
		if legacyExists {
			if err := renameLegacyVersionTable(db, versionTableBase, table); err != nil {
				return err
			}
			exists = true
		}
	}

	if !exists {
		if _, err := db.Exec(createVersionTableSQL(table)); err != nil {
			return fmt.Errorf("创建迁移版本表失败: %w", err)
		}
		return nil
	}

	hasSetName, err := columnExists(db, table, setNameColumn)
	if err != nil {
		return err
	}
	if hasSetName {
		return nil
	}

	// 更早的结构（只有 version / dirty）：重建为 set_name 结构，原记录作为 main 行带入
	return rebuildVersionTable(db, table)
}

// createVersionTableSQL 生成版本表建表语句
func createVersionTableSQL(table string) string {
	return `CREATE TABLE IF NOT EXISTS ` + quoteIdent(table) + ` (
	` + setNameColumn + ` varchar(64) NOT NULL PRIMARY KEY,
	version       bigint      NOT NULL DEFAULT 0,
	dirty         boolean     NOT NULL DEFAULT false,
	updated_at    timestamptz NOT NULL DEFAULT now()
)`
}

// renameLegacyVersionTable 把不带前缀的历史版本表改名为带前缀表，事务内先锁旧表，
// 并发进程同时升级时只会有一个真正执行改名，其余在锁与幂等检查后直接返回成功。
func renameLegacyVersionTable(db *sql.DB, from, to string) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	if _, err := tx.Exec(`LOCK TABLE ` + quoteIdent(from) + ` IN ACCESS EXCLUSIVE MODE`); err != nil {
		// 锁不上时可能并发进程已把旧表改名走：目标表存在则视为已完成（幂等）
		targetExists, existsErr := tableExists(db, to)
		if existsErr == nil && targetExists {
			return nil
		}
		return fmt.Errorf("锁定迁移版本表失败: %w", err)
	}

	// 拿到锁后再查一次目标表：可能等锁期间已被并发进程改完名
	var targetExists bool
	if err := tx.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_name = $1
	)`, to).Scan(&targetExists); err != nil {
		return fmt.Errorf("检查迁移版本表失败: %w", err)
	}
	if targetExists {
		return nil
	}

	if _, err := tx.Exec(`ALTER TABLE ` + quoteIdent(from) + ` RENAME TO ` + quoteIdent(to)); err != nil {
		return fmt.Errorf("迁移版本表加前缀失败: %w", err)
	}
	return tx.Commit()
}

// rebuildVersionTable 把旧结构（version / dirty）整表重建为 set_name 结构：
// 建新表 → 把原记录作为 set_name='main' 复制过去 → 删除旧表 → 新表改名复用原表名。
// 全部在一个事务内完成，失败则整体回滚，不会留下半成品表，也不会丢失版本记录。
// 事务开头先锁旧表并重新检查结构：两个进程并发触发升级时，后到者在锁上排队，
// 等锁期间先到者已提交重建，后到者双重检查发现 set_name 列已存在即幂等返回，
// 避免对已升级的新结构表再次重建而挤掉其它集合的版本记录。
func rebuildVersionTable(db *sql.DB, table string) error {
	tmpTable := table + "_rebuild"

	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	// 锁旧表，串行化并发重建
	if _, err := tx.Exec(`LOCK TABLE ` + quoteIdent(table) + ` IN ACCESS EXCLUSIVE MODE`); err != nil {
		return fmt.Errorf("锁定迁移版本表失败: %w", err)
	}

	// 双重检查：等锁期间表可能已被并发进程重建为 set_name 结构
	var hasSetName bool
	if err := tx.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2
	)`, table, setNameColumn).Scan(&hasSetName); err != nil {
		return fmt.Errorf("检查迁移版本表结构失败: %w", err)
	}
	if hasSetName {
		return nil
	}

	stmts := []string{
		// 上次中断可能残留临时表，先清掉（只涉及本函数自建的表名）
		`DROP TABLE IF EXISTS ` + quoteIdent(tmpTable),
		createVersionTableSQL(tmpTable),
		// 旧表最多一行（version 为主键）；取版本最大的那行，原样归入 main
		`INSERT INTO ` + quoteIdent(tmpTable) + ` (` + setNameColumn + `, version, dirty, updated_at)
	SELECT 'main', version, dirty, now() FROM ` + quoteIdent(table) + ` ORDER BY version DESC LIMIT 1`,
		`DROP TABLE ` + quoteIdent(table),
		`ALTER TABLE ` + quoteIdent(tmpTable) + ` RENAME TO ` + quoteIdent(table),
		// 把临时表的主键索引改回正式名，避免残留 *_rebuild_pkey
		`ALTER INDEX IF EXISTS ` + quoteIdent(tmpTable+"_pkey") + ` RENAME TO ` + quoteIdent(table+"_pkey"),
	}
	for _, s := range stmts {
		if _, err := tx.Exec(s); err != nil {
			return fmt.Errorf("升级迁移版本表失败: %w", err)
		}
	}
	return tx.Commit()
}

// tableExists 判断当前 schema 下是否存在指定表
func tableExists(db *sql.DB, table string) (bool, error) {
	var exists bool
	if err := db.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM information_schema.tables
		WHERE table_schema = current_schema() AND table_name = $1
	)`, table).Scan(&exists); err != nil {
		return false, fmt.Errorf("检查迁移版本表失败: %w", err)
	}
	return exists, nil
}

// columnExists 判断指定表是否存在某个列
func columnExists(db *sql.DB, table string, column string) (bool, error) {
	var exists bool
	if err := db.QueryRow(`SELECT EXISTS (
		SELECT 1 FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND column_name = $2
	)`, table, column).Scan(&exists); err != nil {
		return false, fmt.Errorf("检查迁移版本表结构失败: %w", err)
	}
	return exists, nil
}

// setDriver 把「一集合一张版本表」改为「共享一张表、按 set_name 行区分」。
// 仅覆盖 Version / SetVersion 两个方法；Run / Lock / Unlock / Drop 复用官方 postgres 驱动，
// 从而保留多语句执行、advisory lock、异常换行提示等既有行为。
type setDriver struct {
	database.Driver
	db    *sql.DB
	conn  *sql.Conn // 与官方驱动共用的专用连接：Version/SetVersion 也走它，避免另占池连接导致小池自锁
	table string    // 带前缀的版本表名
	set   string    // 当前集合名（对应 set_name 列的值）
	ownDB bool      // 连接池是否由本驱动独占（CLI 场景为 true，Close 时一并关闭）；运行时共用池传 false
}

func newSetDriver(db *sql.DB, set string, prefix string, ownDB bool) (database.Driver, error) {
	if err := EnsureVersionSchema(db, prefix); err != nil {
		return nil, err
	}
	table := versionTableName(prefix)
	// 表已确保存在，WithConnection 内的 ensureVersionTable 会直接返回，不会建出旧结构。
	// 必须用 WithConnection 而非 WithInstance：WithInstance 会把传入的 *sql.DB 挂到内部
	// p.db 字段，其 Close() 会连带关闭整个连接池——运行时共用 GORM 池（ownDB=false）时
	// 关闭迁移实例就会报废应用数据库。WithConnection 只持有专用连接，Close() 仅关闭它。
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("连接迁移数据库失败: %w", err)
	}
	inner, err := postgres.WithConnection(ctx, conn, &postgres.Config{MigrationsTable: table})
	if err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("连接迁移数据库失败: %w", err)
	}
	return &setDriver{Driver: inner, db: db, conn: conn, table: table, set: set, ownDB: ownDB}, nil
}

// Version 读取当前集合的版本
func (d *setDriver) Version() (int, bool, error) {
	var version int
	var dirty bool
	// 用专用连接而非连接池：驱动已独占该连接，再向池申请会在 MaxOpenConns=1
	// 或池被占满时永久等待（自锁）；且与官方驱动共用连接语义更一致
	err := d.conn.QueryRowContext(context.Background(),
		`SELECT version, dirty FROM `+quoteIdent(d.table)+` WHERE `+setNameColumn+` = $1`, d.set).
		Scan(&version, &dirty)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return database.NilVersion, false, nil
	case err != nil:
		return 0, false, &database.Error{OrigErr: err, Err: "读取迁移版本失败"}
	default:
		return version, dirty, nil
	}
}

// SetVersion 写入当前集合的版本（upsert），不再 TRUNCATE 整表
func (d *setDriver) SetVersion(version int, dirty bool) error {
	// 对齐官方语义：无版本且非 dirty 时视为清空该集合的记录
	if version == database.NilVersion && !dirty {
		if _, err := d.conn.ExecContext(context.Background(),
			`DELETE FROM `+quoteIdent(d.table)+` WHERE `+setNameColumn+` = $1`, d.set); err != nil {
			return &database.Error{OrigErr: err, Err: "清除迁移版本失败"}
		}
		return nil
	}
	_, err := d.conn.ExecContext(context.Background(),
		`INSERT INTO `+quoteIdent(d.table)+` (`+setNameColumn+`, version, dirty, updated_at)
		VALUES ($1, $2, $3, now())
		ON CONFLICT (`+setNameColumn+`) DO UPDATE
		SET version = EXCLUDED.version, dirty = EXCLUDED.dirty, updated_at = now()`,
		d.set, version, dirty)
	if err != nil {
		return &database.Error{OrigErr: err, Err: "写入迁移版本失败"}
	}
	return nil
}

// Close 关闭官方驱动的专用连接；仅当连接池由本驱动创建时才一并关闭
func (d *setDriver) Close() error {
	var errs []error
	if d.Driver != nil {
		errs = append(errs, d.Driver.Close())
	}
	if d.ownDB {
		errs = append(errs, d.db.Close())
	}
	return errors.Join(errs...)
}
