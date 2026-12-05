package migrate

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strings"

	"github.com/golang-migrate/migrate/v4"
	"github.com/golang-migrate/migrate/v4/source"
	"github.com/golang-migrate/migrate/v4/source/iofs"
)

// 迁移集合约定：
//   - migration/main/*.sql    → 主框架集合 main（固定存在）
//   - migration/{name}/*.sql  → 独立集合，目录名即集合名（name 任意，如 crm、cms）
//
// 迁移**只以目录为单位**存储：migration 根目录下的 *.sql 不参与执行。
// 所有集合共用一张版本表 schema_migrations，一行一个集合（set_name 列），
// 集合的发现、构造、执行共用同一套逻辑。
const migrationsRoot = "migration"

// MainSetKey 主框架集合的标识（同时也是主框架迁移目录名），也是 CLI 的默认集合
const MainSetKey = "main"

// ErrNoMigrations 集合目录不存在或目录内没有任何 SQL 文件
var ErrNoMigrations = errors.New("no migrations in set")

// Set 迁移集合：一个集合名，对应 migration/{Key}/ 目录与版本表中的一行
type Set struct {
	Key string // 集合名：main 或一级子目录名（同时作为版本表 set_name 列的值）
}

// dir 返回集合目录在内嵌迁移根目录下的相对路径
func (s Set) dir() string {
	return path.Join(migrationsRoot, s.Key)
}

// MainSet 主框架迁移集合（migration/main/*.sql）
func MainSet() Set {
	return Set{Key: MainSetKey}
}

// DiscoverSets 发现全部迁移集合：main 恒在首位，其余按 key 字典序。
// 根目录下每个一级子目录都是一个集合；main 目录已由 MainSet 占位，不再重复加入。
func DiscoverSets() ([]Set, error) {
	entries, err := fs.ReadDir(migrationFS, migrationsRoot)
	if err != nil {
		return nil, fmt.Errorf("读取内嵌迁移目录失败: %w", err)
	}
	sets := []Set{MainSet()}
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || strings.HasPrefix(e.Name(), "_") {
			continue
		}
		if e.Name() == MainSetKey {
			continue
		}
		sets = append(sets, Set{Key: e.Name()})
	}
	rest := sets[1:]
	sort.Slice(rest, func(i, j int) bool { return rest[i].Key < rest[j].Key })
	return sets, nil
}

// FindSet 按 key 查找集合；key 为空或 main 时返回主框架集合
func FindSet(key string) (Set, error) {
	if key == "" || key == MainSetKey {
		return MainSet(), nil
	}
	sets, err := DiscoverSets()
	if err != nil {
		return Set{}, err
	}
	for _, s := range sets {
		if s.Key == key {
			return s, nil
		}
	}
	return Set{}, fmt.Errorf("迁移集合 %s 不存在，请执行 aigo migrate status 查看可用集合", key)
}

// newSource 构造集合的迁移源，并复用 prefixDriver 完成 __PREFIX__ 替换
func newSource(set Set, prefix string) (source.Driver, error) {
	entries, err := fs.ReadDir(migrationFS, set.dir())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, ErrNoMigrations
		}
		return nil, fmt.Errorf("读取集合 %s 的迁移目录失败: %w", set.Key, err)
	}
	hasSQL := false
	for _, e := range entries {
		if !e.IsDir() && (strings.HasSuffix(e.Name(), ".up.sql") || strings.HasSuffix(e.Name(), ".down.sql")) {
			hasSQL = true
			break
		}
	}
	if !hasSQL {
		return nil, ErrNoMigrations
	}
	src, err := iofs.New(migrationFS, set.dir())
	if err != nil {
		return nil, fmt.Errorf("加载集合 %s 的内嵌迁移文件失败: %w", set.Key, err)
	}
	return &prefixDriver{Driver: src, prefix: prefix}, nil
}

// HasMigrations 判断集合在内嵌文件系统中是否存在可执行的迁移 SQL
func HasMigrations(set Set) bool {
	_, err := newSource(set, "")
	return err == nil
}

// NewForSet 用配置中的 DSN 新建连接池，为集合构造迁移实例（CLI 使用）。
// 每个集合各自持有连接池：m.Close() 会随驱动关闭连接（含连接池），逐集合建池、
// 逐集合关闭，避免前一个集合的关闭动作影响后续集合。
func NewForSet(set Set, prefix string) (*migrate.Migrate, error) {
	src, err := newSource(set, prefix)
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("postgres", dsn())
	if err != nil {
		return nil, fmt.Errorf("连接数据库失败: %w", err)
	}
	drv, err := newSetDriver(db, set.Key, prefix, true)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	m, err := migrate.NewWithInstance("iofs", src, "postgres", drv)
	if err != nil {
		_ = drv.Close()
		return nil, fmt.Errorf("构造集合 %s 的迁移实例失败: %w", set.Key, err)
	}
	return m, nil
}

// NewMigrateForSet 用已有 *sql.DB 为集合构造迁移实例（运行时使用）。
// 连接池由调用方持有：驱动内部只从池中借用一条专用连接（postgres.WithConnection），
// m.Close() 仅归还该连接，不会关闭连接池，可与 GORM 等共用。
func NewMigrateForSet(set Set, sqlDB *sql.DB, prefix string) (*migrate.Migrate, error) {
	src, err := newSource(set, prefix)
	if err != nil {
		return nil, err
	}
	drv, err := newSetDriver(sqlDB, set.Key, prefix, false)
	if err != nil {
		return nil, fmt.Errorf("连接集合 %s 的迁移数据库失败: %w", set.Key, err)
	}
	m, err := migrate.NewWithInstance("iofs", src, "postgres", drv)
	if err != nil {
		return nil, fmt.Errorf("构造集合 %s 的迁移实例失败: %w", set.Key, err)
	}
	return m, nil
}
