package plugin

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ai-go-hub/ai-go-admin/cmd/migrate"
	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	"github.com/ai-go-hub/ai-go-admin/internal/infra/database"
	"github.com/ai-go-hub/ai-go-admin/pkg/filesystem"

	gmigrate "github.com/golang-migrate/migrate/v4"
)

// MigrationDir 插件迁移 SQL 的项目目录；uid 即集合名，目录内放 {版本}_{名称}.{up|down}.sql
const MigrationDir = "cmd/migrate/migration"

// pluginSet 插件即一个迁移集合：uid 就是集合名，迁移目录为 cmd/migrate/migration/{uid}/
func pluginSet(uid string) migrate.Set {
	return migrate.Set{Key: uid}
}

// newPluginMigrate 复用 GORM 的连接池构造插件集合的迁移实例（不会关闭连接池）
func newPluginMigrate(uid string) (*gmigrate.Migrate, error) {
	sqlDB, err := database.DB().DB()
	if err != nil {
		return nil, fmt.Errorf("获取底层 *sql.DB 失败: %w", err)
	}
	return migrate.NewMigrateForSet(pluginSet(uid), sqlDB, config.Get().Database.Prefix)
}

// RunMigrations 应用插件迁移（Up）。插件没有迁移目录时直接跳过。
// 迁移处于 dirty 状态时直接失败：脏版本意味着上一次迁移中途失败、数据库结构处于
// 未知状态，自动修复（Force 回拨版本表）可能掩盖真实问题，交由人工用
// aigo migrate force <版本> --set={uid} 核对后处理。
func RunMigrations(uid string) error {
	m, err := newPluginMigrate(uid)
	if err != nil {
		if errors.Is(err, migrate.ErrNoMigrations) {
			// 内嵌里没有该集合，但磁盘上有 SQL：说明还没重新编译，不能当作「无迁移」静默跳过
			if HasMigrationSQL(uid) {
				return fmt.Errorf("插件 %s 的迁移文件尚未编译进当前二进制，请先重新编译并重启服务后再初始化", uid)
			}
			return nil
		}
		return fmt.Errorf("构造插件 %s 迁移实例失败: %w", uid, err)
	}
	defer m.Close()

	err = m.Up()
	if err == nil || errors.Is(err, gmigrate.ErrNoChange) {
		return nil
	}

	// 脏状态一律以 Up 返回的 ErrDirty 为准：它带着驱动从版本表读到的真实版本。
	// 不要改用 m.Version() 判断（它在 version=-1 时会丢掉 dirty），原因统一记录在 cmd/migrate/state.go。
	var dirty gmigrate.ErrDirty
	if !errors.As(err, &dirty) {
		return fmt.Errorf("执行插件 %s 迁移失败: %w", uid, err)
	}
	return fmt.Errorf("插件 %s 的迁移处于 dirty 状态（版本 %d），已中止。请核对数据库结构后"+
		"人工执行 aigo migrate force <版本> --set=%s，再重试初始化", uid, dirty.Version, uid)
}

// HasMigrationSQL 判断插件是否带迁移 SQL（.up.sql / .down.sql 任一），不触碰数据库。
//
// 两处都要看：安装窗口内 SQL 还在归档里（第⑤步才落位）；移动方式安装（pure install）
// 会把源文件移走，此后只剩项目里的 cmd/migrate/migration/{uid}/。
func HasMigrationSQL(uid string) bool {
	if packageHasFile(uid, ".up.sql", ".down.sql") {
		return true
	}
	entries, err := os.ReadDir(filepath.Join(MigrationDir, uid))
	if err != nil {
		return false
	}
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() && (strings.HasSuffix(name, ".up.sql") || strings.HasSuffix(name, ".down.sql")) {
			return true
		}
	}
	return false
}

// RollbackMigrations 回滚插件全部迁移（卸载且未勾选「保留插件数据表」时调用）。
func RollbackMigrations(uid string) error {
	m, err := newPluginMigrate(uid)
	if err != nil {
		if errors.Is(err, migrate.ErrNoMigrations) {
			return nil
		}
		return err
	}
	defer m.Close()
	if err := m.Down(); err != nil && !errors.Is(err, gmigrate.ErrNoChange) {
		return fmt.Errorf("回滚插件 %s 迁移失败: %w", uid, err)
	}
	return nil
}

// ClearMigrationSQL 删除项目树里上一版遗留的迁移 SQL（更新前调用）。
// 新包若减少了迁移文件，残留的旧 SQL 仍会被 go:embed 编进二进制、也仍会被 --set 应用，
// 导致版本表与磁盘内容对不上；逐个文件先写入 snap，失败时能原样回滚。
func ClearMigrationSQL(uid string, snap *Snapshot) error {
	dir := filepath.Join(MigrationDir, uid)
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		rel := filepath.ToSlash(filepath.Join(dir, e.Name()))
		if snap != nil {
			if err := snap.Capture(rel); err != nil {
				return err
			}
		}
		p, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, rel)
		if err != nil {
			return err
		}
		filesystem.RemoveFileWithCleanup(p)
	}
	return nil
}

// MigrationStatus 返回插件当前迁移版本、是否 dirty、是否存在迁移文件。
// 版本与脏标记直接读版本表：Migrate.Version() 在 version=-1（首个迁移回滚失败）时会丢掉 dirty，
// 弹窗据此展示会误报「干净」，从而不提供「强制修复」入口。
func MigrationStatus(uid string) (version uint, dirty bool, exists bool, err error) {
	set := pluginSet(uid)
	if !migrate.HasMigrations(set) {
		return 0, false, false, nil
	}
	sqlDB, err := database.DB().DB()
	if err != nil {
		return 0, false, true, fmt.Errorf("获取底层 *sql.DB 失败: %w", err)
	}
	// 复用 GORM 的长连接池：State 会被初始化弹窗轮询，每次新建连接不划算
	st, err := migrate.ReadStateWith(sqlDB, set, config.Get().Database.Prefix)
	if err != nil {
		return 0, false, true, err
	}
	return uint(st.VersionOrZero()), st.Dirty, true, nil
}
