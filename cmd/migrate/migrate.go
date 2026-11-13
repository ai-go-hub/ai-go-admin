package migrate

import (
	"embed"
	"errors"
	"fmt"
	"net/url"
	"time"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/spf13/cobra"
)

// migrationFS 迁移嵌入变量：migration/main/（主框架）与 migration/{name}/（其它集合）
// 共用同一份目录树。集合的发现与版本记录隔离统一由 set.go 处理。
//
//go:embed all:migration
var migrationFS embed.FS

// NewCommand 返回数据库迁移命令组
func NewCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "migrate",
		Short:         "数据库迁移工具，基于 golang-migrate",
		Long:          "基于 golang-migrate 的迁移工具：cmd/migrate/migration 的每个目录为一个集合，所有集合在共享版本表 schema_migrations 中拥有独立的版本记录。默认 migrate up 应用全部集合，可用 --set 只处理指定集合。",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if err := config.Init(); err != nil {
				return fmt.Errorf("初始化配置: %w", err)
			}
			loc, err := time.LoadLocation(config.Get().App.Timezone)
			if err != nil {
				return fmt.Errorf("加载时区: %w", err)
			}
			time.Local = loc
			return nil
		},
	}
	root.AddCommand(upCmd(), downCmd(), statusCmd(), versionCmd(), dropCmd(), forceCmd(), createCmd())
	return root
}

// dsn 依据项目数据库写库配置生成 PostgreSQL 连接 URL
func dsn() string {
	c := config.Get().Database.Write
	u := &url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(c.User, c.Password),
		Host:   fmt.Sprintf("%s:%d", c.Host, c.Port),
		Path:   c.DBName,
	}
	q := u.Query()
	q.Set("sslmode", c.SSLMode)
	if tz := config.Get().App.Timezone; tz != "" {
		q.Set("TimeZone", tz)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// printSetVersion 打印指定集合的当前迁移版本，并返回数字版本（没有任何版本记录时返回 0）
func printSetVersion(set Set, m *migrate.Migrate) (int, error) {
	v, dirty, err := m.Version()
	if err != nil {
		if errors.Is(err, migrate.ErrNilVersion) {
			fmt.Printf("[%s] 当前版本: 0\n", set.Key)
			return 0, nil
		}
		return 0, err
	}
	state := "干净（无迁移失败）"
	if dirty {
		state = "存在脏数据（有迁移失败）"
	}
	fmt.Printf("[%s] 当前版本: %d - %s\n", set.Key, v, state)
	return int(v), nil
}
