package migrate

import (
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	"github.com/ai-go-hub/ai-go-admin/pkg/util"

	"github.com/golang-migrate/migrate/v4"
	"github.com/spf13/cobra"
)

// validateSetKey 校验集合名：它既是 migration 下的目录名，也会写入版本表 set_name（varchar(64)）。
// 规则与集合发现保持一致：不是 . / _ 开头、不含路径分隔符、长度不超过 64 字节。
func validateSetKey(key string) error {
	switch {
	case key == "" || key == "." || key == "..":
		return fmt.Errorf("集合名 %q 不合法", key)
	case strings.ContainsAny(key, `/\`):
		return fmt.Errorf("集合名 %q 不能包含路径分隔符", key)
	case strings.HasPrefix(key, ".") || strings.HasPrefix(key, "_"):
		return fmt.Errorf("集合名 %q 不能以 . 或 _ 开头", key)
	case len(key) > 64:
		return fmt.Errorf("集合名过长（最多 64 字节）：%s", key)
	}
	return nil
}

// migrationNamePattern 迁移文件名（{版本号}_{名称}.up.sql）中「名称」部分的安全字符集：
// 只允许字母、数字、下划线和短横线，避免 ../ 之类的路径穿越把文件写到集合目录之外
var migrationNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// errSetRequired 危险操作必须显式指明集合
var errSetRequired = errors.New("必须通过 --set 参数指定集合（main 或 dir_name）")

// migEntry 单个迁移文件的信息
type migEntry struct {
	version int
	name    string
}

// currentVersion 返回集合当前版本；没有任何版本记录时返回 0
func currentVersion(m *migrate.Migrate) (int, error) {
	v, _, err := m.Version()
	if err != nil {
		if errors.Is(err, migrate.ErrNilVersion) {
			return 0, nil
		}
		return 0, err
	}
	return int(v), nil
}

// pendingCount 统计从 current 出发可应用（up=true）或可回滚（up=false）的迁移数量，
// 用于把 -n 的步数收敛到实际可用数量，避免 golang-migrate 的 ErrShortLimit（limit N short）
func pendingCount(set Set, current int, up bool) (int, error) {
	migs, err := parseMigrationsInFS(set)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, mg := range migs {
		if (up && mg.version > current) || (!up && mg.version <= current) {
			n++
		}
	}
	return n, nil
}

// setState 版本表中某个集合的记录状态（没有记录时为零值：0 / 未脏）
type setState struct {
	version int
	dirty   bool
}

// loadSetStates 读取版本表中全部集合的状态。
// 直接查版本表（而不是走 golang-migrate 的 Version()），是为了拿到真实的 dirty 标记：
// 首个迁移回滚失败时版本被记为 -1，m.Version() 会把它归一成 ErrNilVersion 并丢掉 dirty。
func loadSetStates(db *sql.DB, prefix string) (map[string]setState, error) {
	if err := EnsureVersionSchema(db, prefix); err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT ` + setNameColumn + `, version, dirty FROM ` + quoteIdent(versionTableName(prefix)))
	if err != nil {
		return nil, fmt.Errorf("读取迁移版本表失败: %w", err)
	}
	defer rows.Close()

	states := make(map[string]setState, 4)
	for rows.Next() {
		var name string
		var st setState
		if err := rows.Scan(&name, &st.version, &st.dirty); err != nil {
			return nil, fmt.Errorf("读取迁移版本记录失败: %w", err)
		}
		states[name] = st
	}
	return states, rows.Err()
}

// printSetState 打印集合当前状态（版本 -1 表示首个迁移回滚失败，同样属于脏状态）
func printSetState(set Set, st setState) {
	shown := st.version
	state := "干净（无迁移失败）"
	switch {
	case st.version < 0:
		shown = 0
		state = "存在脏数据（首个迁移回滚失败，版本记录为 -1）"
	case st.dirty:
		state = "存在脏数据（有迁移失败）"
	}
	fmt.Printf("[%s] 当前版本: %d - %s\n", set.Key, shown, state)
}

// resolveSets 解析本次要处理的集合：
// all=true 或 setKey 为空时返回全部集合（main 优先、其余按名字排序），否则只返回 --set 指定的集合。
func resolveSets(all bool, setKey string) ([]Set, error) {
	if all || setKey == "" {
		return DiscoverSets()
	}
	set, err := FindSet(setKey)
	if err != nil {
		return nil, err
	}
	return []Set{set}, nil
}

// wrapMigrateErr 为「数据库版本高于当前可用迁移文件」这类错误补充可操作提示。
// 触发场景：某个已执行过的迁移文件被删除/移动（例如从 main 移到其它集合），
// 此时 golang-migrate 会返回 os.ErrNotExist（no migration found for version N）。
func wrapMigrateErr(set Set, action string, err error) error {
	if dirtyErr, ok := errors.AsType[migrate.ErrDirty](err); ok {
		// 只说明状态、不给具体版本号：脏状态下数据库实际停在哪个版本，必须人工核对结构后判断。
		// up 失败时失败迁移的 body 通常已被整体回滚，库仍停在上一个成功版本；
		// down 失败时同理仍停在原版本；但迁移若未原子执行（如 CREATE INDEX CONCURRENTLY），
		// 也可能部分生效。此处任何自动推断的版本号都有把迁移跳过或重复执行的风险。
		detail := fmt.Sprintf("版本 %d 处于脏状态（dirty）", int(dirtyErr.Version))
		if dirtyErr.Version < 0 {
			detail = "版本记录为 -1（首个迁移回滚失败），处于脏状态（dirty）"
		}
		return fmt.Errorf("[%s] %s失败：上一次迁移中断，%s。"+
			"请先核对数据库实际结构，再用 aigo migrate force <版本> --set=%s 填入手工确认的版本后重试: %w",
			set.Key, action, detail, set.Key, err)
	}
	if errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("[%s] %s失败：数据库记录的版本高于当前迁移文件，可能某个已执行的迁移文件被移动或删除。"+
			"请用 aigo migrate status --set=%s 核对，必要时用 aigo migrate force <版本> --set=%s 对齐: %w",
			set.Key, action, set.Key, set.Key, err)
	}
	return fmt.Errorf("[%s] %s失败: %w", set.Key, action, err)
}

// parseMigrations 从目录条目解析迁移文件并按版本排序
func parseMigrations(entries []fs.DirEntry) []migEntry {
	var migs []migEntry
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		if !strings.HasSuffix(name, ".up.sql") {
			continue
		}
		parts := strings.SplitN(name, "_", 2)
		n, err := strconv.Atoi(parts[0])
		if err != nil {
			continue
		}
		label := strings.TrimSuffix(strings.TrimPrefix(name, parts[0]+"_"), ".up.sql")
		migs = append(migs, migEntry{version: n, name: label})
	}
	sort.Slice(migs, func(i, j int) bool { return migs[i].version < migs[j].version })
	return migs
}

// parseMigrationsInFS 从内嵌文件系统读取指定集合的迁移列表
func parseMigrationsInFS(set Set) ([]migEntry, error) {
	entries, err := fs.ReadDir(migrationFS, set.dir())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return parseMigrations(entries), nil
}

// parseMigrationsOnDisk 从磁盘目录读取迁移列表
func parseMigrationsOnDisk(dir string) ([]migEntry, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	return parseMigrations(entries), nil
}

// upCmd 应用迁移
// 默认全部集合，传 --set 时只应用指定集合
func upCmd() *cobra.Command {
	var steps int
	var setKey string
	cmd := &cobra.Command{
		Use:   "up",
		Short: "应用迁移（默认全部集合，可用 --set 指定单个集合）",
		RunE: func(cmd *cobra.Command, args []string) error {
			sets, err := resolveSets(false, setKey)
			if err != nil {
				return err
			}
			fmt.Printf("发现 %d 个迁移集合\n", len(sets))
			for _, set := range sets {
				m, err := NewForSet(set, config.Get().Database.Prefix)
				if err != nil {
					if errors.Is(err, ErrNoMigrations) {
						fmt.Printf("[%s] 无迁移文件，跳过\n", set.Key)
						continue
					}
					return fmt.Errorf("[%s] %w", set.Key, err)
				}
				if steps > 0 {
					cur, cErr := currentVersion(m)
					if cErr != nil {
						m.Close()
						return wrapMigrateErr(set, "迁移", cErr)
					}
					n, nErr := pendingCount(set, cur, true)
					if nErr != nil {
						m.Close()
						return wrapMigrateErr(set, "迁移", nErr)
					}
					if steps >= n {
						err = m.Up() // 剩余迁移不足 N 个，直接全部应用
					} else {
						err = m.Steps(steps)
					}
				} else {
					err = m.Up()
				}
				if err != nil && !errors.Is(err, migrate.ErrNoChange) {
					m.Close()
					return wrapMigrateErr(set, "迁移", err)
				}
				if errors.Is(err, migrate.ErrNoChange) {
					fmt.Printf("[%s] 无待执行迁移\n", set.Key)
				} else {
					fmt.Printf("[%s] 迁移完成\n", set.Key)
				}
				if _, err := printSetVersion(set, m); err != nil {
					m.Close()
					return err
				}
				m.Close()
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&setKey, "set", "", "仅应用指定集合，如：main 或 dir_name（默认全部）")
	cmd.Flags().IntVarP(&steps, "steps", "n", 0, "每个集合仅应用 N 个迁移（默认全部）")
	return cmd
}

// downCmd 回滚迁移（必须用 --set 指定集合；--all 回滚全部集合）
func downCmd() *cobra.Command {
	var all bool
	var steps int
	var setKey string
	cmd := &cobra.Command{
		Use:   "down",
		Short: "回滚迁移（必须用 --set 指定集合）",
		RunE: func(cmd *cobra.Command, args []string) error {
			if !all && setKey == "" {
				return errSetRequired
			}
			if all && setKey != "" {
				return errors.New("--all 与 --set 不能同时使用：要么指定某个集合，要么回滚全部集合")
			}
			sets, err := resolveSets(all, setKey)
			if err != nil {
				return err
			}
			for _, set := range sets {
				m, err := NewForSet(set, config.Get().Database.Prefix)
				if err != nil {
					if errors.Is(err, ErrNoMigrations) {
						fmt.Printf("[%s] 无迁移文件，跳过\n", set.Key)
						continue
					}
					return fmt.Errorf("[%s] %w", set.Key, err)
				}
				if all {
					err = m.Down()
				} else {
					n := steps
					if n <= 0 {
						n = 1
					}
					cur, cErr := currentVersion(m)
					if cErr != nil {
						m.Close()
						return wrapMigrateErr(set, "回滚", cErr)
					}
					applied, nErr := pendingCount(set, cur, false)
					if nErr != nil {
						m.Close()
						return wrapMigrateErr(set, "回滚", nErr)
					}
					if n >= applied {
						err = m.Down() // 可回滚迁移不足 N 个，直接回滚全部
					} else {
						err = m.Steps(-n)
					}
				}
				if err != nil && !errors.Is(err, migrate.ErrNoChange) {
					m.Close()
					return wrapMigrateErr(set, "回滚", err)
				}
				if errors.Is(err, migrate.ErrNoChange) {
					fmt.Printf("[%s] 无待回滚迁移\n", set.Key)
				} else {
					fmt.Printf("[%s] 回滚完成\n", set.Key)
				}
				if _, err := printSetVersion(set, m); err != nil {
					m.Close()
					return err
				}
				m.Close()
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&setKey, "set", "", "目标集合（必填）：main 或 dir_name")
	cmd.Flags().BoolVar(&all, "all", false, "对全部集合执行回滚（危险，与 --set 互斥）")
	cmd.Flags().IntVarP(&steps, "steps", "n", 1, "回滚 N 个（与 --all 互斥）")
	cmd.MarkFlagsMutuallyExclusive("all", "steps")
	return cmd
}

// statusCmd 查看迁移状态（分集合展示）
func statusCmd() *cobra.Command {
	var setKey string
	cmd := &cobra.Command{
		Use:   "status",
		Short: "查看迁移状态（分集合展示当前版本与已迁移/待迁移列表）",
		RunE: func(cmd *cobra.Command, args []string) error {
			sets, err := resolveSets(false, setKey)
			if err != nil {
				return err
			}

			db, err := sql.Open("postgres", dsn())
			if err != nil {
				return fmt.Errorf("连接数据库失败: %w", err)
			}
			defer db.Close()

			states, err := loadSetStates(db, config.Get().Database.Prefix)
			if err != nil {
				return err
			}

			for idx, set := range sets {
				if idx > 0 {
					fmt.Println()
				}
				fmt.Printf("== 集合 %s ==\n", set.Key)

				st := states[set.Key]
				printSetState(set, st)

				migs, err := parseMigrationsInFS(set)
				if err != nil {
					return fmt.Errorf("[%s] %w", set.Key, err)
				}
				if len(migs) == 0 {
					fmt.Println("无迁移文件")
					continue
				}

				current := max(st.version, 0)
				fmt.Printf("%-8s  %-9s  %s\n", "版本", "状态", "名称")
				for i, mg := range migs {
					// 版本号重复（同目录出现两个相同版本号的迁移文件）时给出警告：
					// 此类文件无法通过 iofs 构造，up/down 会直接报错，应尽早删除或改号
					if i > 0 && migs[i-1].version == mg.version {
						fmt.Printf("警告: 版本 %d 存在重复的迁移文件（%s 与 %s），up 将无法执行，请删除或改名\n",
							mg.version, migs[i-1].name, mg.name)
					}
					state := "待迁移"
					if current > 0 && mg.version <= current {
						state = "已迁移"
					}
					fmt.Printf("%-8d  %-9s  %s\n", mg.version, state, mg.name)
				}
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&setKey, "set", "", "仅查看指定集合（main 或 dir_name，默认全部）")
	return cmd
}

// versionCmd 查看当前迁移版本（分集合输出）
func versionCmd() *cobra.Command {
	var setKey string
	cmd := &cobra.Command{
		Use:   "version",
		Short: "查看当前迁移版本（分集合输出）",
		RunE: func(cmd *cobra.Command, args []string) error {
			sets, err := resolveSets(false, setKey)
			if err != nil {
				return err
			}

			db, err := sql.Open("postgres", dsn())
			if err != nil {
				return fmt.Errorf("连接数据库失败: %w", err)
			}
			defer db.Close()

			states, err := loadSetStates(db, config.Get().Database.Prefix)
			if err != nil {
				return err
			}
			for _, set := range sets {
				printSetState(set, states[set.Key])
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&setKey, "set", "", "仅查看指定集合（main 或 dir_name，默认全部）")
	return cmd
}

// forceCmd 强制设置迁移版本，用于修复脏数据状态
func forceCmd() *cobra.Command {
	var setKey string
	cmd := &cobra.Command{
		Use:   "force <version>",
		Short: "强制设置指定集合的迁移版本；0 或 -1 表示清空版本记录",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if setKey == "" {
				return errSetRequired
			}
			version, err := strconv.Atoi(args[0])
			if err != nil {
				return fmt.Errorf("无效的版本号: %s", args[0])
			}
			// 0 等价于 -1（清空该集合的版本记录）：负数会被 cobra 当成 flag，
			// 用 0 作为别名避免用户必须写 `force --set=x -- -1`
			if version == 0 {
				version = -1
			}
			set, err := FindSet(setKey)
			if err != nil {
				return err
			}
			m, err := NewForSet(set, config.Get().Database.Prefix)
			if err != nil {
				if errors.Is(err, ErrNoMigrations) {
					return fmt.Errorf("集合 %s 没有迁移文件", set.Key)
				}
				return err
			}
			defer m.Close()

			if err := m.Force(version); err != nil {
				return err
			}
			fmt.Printf("[%s] 已强制设置迁移版本为 %d。\n", set.Key, version)
			return nil
		},
	}
	cmd.Flags().StringVar(&setKey, "set", "", "目标集合（必填）：main 或 dir_name")
	return cmd
}

// createCmd 在指定集合目录创建一对新的 up/down 迁移 SQL 文件
func createCmd() *cobra.Command {
	var setKey string
	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "创建一对新的迁移 SQL 文件（版本号按目标目录自动递增）",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			// create 会往源码树写文件，必须确认当前目录是源码根，
			// 否则会在编译后的部署目录里凭空建出 cmd/migrate/migration 假目录树
			if !util.InSourceTree() {
				return errors.New("create 需要在源码树根目录执行（当前非源码根，因为未找到源码根目录中标志性的 go.mod 文件）")
			}
			name := args[0]
			if !migrationNamePattern.MatchString(name) {
				return fmt.Errorf("迁移名称 %q 不合法：只能包含字母、数字、下划线和短横线，且以字母或数字开头", name)
			}

			// 空值等价于 main
			if setKey == "" {
				setKey = MainSetKey
			}
			if setKey != MainSetKey {
				if err := validateSetKey(setKey); err != nil {
					return err
				}
			}

			// 目录按集合名直接拼接，不依赖内嵌发现，便于给尚未编译进二进制的新集合建迁移
			dir := filepath.Join("cmd", "migrate", "migration", setKey)

			migs, err := parseMigrationsOnDisk(dir)
			if err != nil {
				return err
			}
			next := 1
			if len(migs) > 0 {
				next = migs[len(migs)-1].version + 1
			}
			ver := fmt.Sprintf("%06d", next)

			upFile := filepath.Join(dir, fmt.Sprintf("%s_%s.up.sql", ver, name))
			downFile := filepath.Join(dir, fmt.Sprintf("%s_%s.down.sql", ver, name))

			upContent := fmt.Sprintf("-- 创建 %s 相关表\n", name)
			downContent := fmt.Sprintf("-- 回滚: 删除 %s 相关表\n", name)

			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(upFile, []byte(upContent), 0o644); err != nil {
				return fmt.Errorf("创建 %s: %w", upFile, err)
			}
			if err := os.WriteFile(downFile, []byte(downContent), 0o644); err != nil {
				return fmt.Errorf("创建 %s: %w", downFile, err)
			}

			fmt.Printf("已在集合 %s 创建迁移文件:\n  %s\n  %s\n", setKey, upFile, downFile)
			fmt.Println("提示: 迁移文件需重新编译（air 会自动触发）后，aigo migrate up 才会看到它。")
			return nil
		},
	}
	cmd.Flags().StringVar(&setKey, "set", MainSetKey, "目标集合：main 或 dir_name")
	return cmd
}

// dropCmd 删除数据库中所有表（危险操作，需谨慎）
func dropCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "drop",
		Short: "删除当前 schema 下的所有表（危险操作，含各集合的版本记录）",
		RunE: func(cmd *cobra.Command, args []string) error {
			m, err := NewForSet(MainSet(), config.Get().Database.Prefix)
			if err != nil {
				return err
			}
			defer m.Close()

			if err := m.Drop(); err != nil {
				return err
			}
			fmt.Println("已删除当前 schema 下的所有表（含各集合的版本记录）。")
			return nil
		},
	}
}
