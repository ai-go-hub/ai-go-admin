package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

// writeMigrationSQL 在插件包内写入一份迁移 SQL（项目路径 = cmd/migrate/migration/{uid}/）
func writeMigrationSQL(t *testing.T, uid, version, direction, body string) string {
	t.Helper()
	rel := "cmd/migrate/migration/" + uid + "/" + version + "_demo." + direction + ".sql"
	writeRelFile(t, filepath.ToSlash(filepath.Join(PluginDir(uid), rel)), body)
	return rel
}

// TestHasMigrationSQL 包内、磁盘、两处都没有三种情况都要判断正确
func TestHasMigrationSQL(t *testing.T) {
	t.Run("包内有 SQL（安装窗口内还没落位）", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeMigrationSQL(t, "demo_sql", "000001", "up", "CREATE TABLE t (id int);\n")

		if !HasMigrationSQL("demo_sql") {
			t.Fatal("包内有 .up.sql 时应判定为有迁移")
		}
	})

	t.Run("只有项目里落位后的 SQL（移动安装后归档已被清空）", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeRelFile(t, "cmd/migrate/migration/demo_sql/000001_demo.down.sql", "DROP TABLE t;\n")

		if !HasMigrationSQL("demo_sql") {
			t.Fatal("磁盘迁移目录有 .down.sql 时应判定为有迁移")
		}
	})

	t.Run("两处都没有", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeRelFile(t, "internal/router/admin/demo/route.go", "package demo\n")

		if HasMigrationSQL("demo") {
			t.Fatal("没有 SQL 时不应判定为有迁移")
		}
	})

	t.Run("只有非 SQL 文件不算迁移", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeRelFile(t, "cmd/migrate/migration/demo/README.md", "说明\n")

		if HasMigrationSQL("demo") {
			t.Fatal("迁移目录里没有 .up.sql/.down.sql 时不应判定为有迁移")
		}
	})
}

// TestApplyFilesKeepsAllMigrationSQL 迁移 SQL 必须全部按 1:1 落位（不能漏 up/down 或文件名被过滤）
func TestApplyFilesKeepsAllMigrationSQL(t *testing.T) {
	const uid = "demo_sql"

	want := map[string]string{
		"cmd/migrate/migration/demo_sql/000001_demo.up.sql":   "CREATE TABLE a (id int);\n",
		"cmd/migrate/migration/demo_sql/000001_demo.down.sql": "DROP TABLE a;\n",
		"cmd/migrate/migration/demo_sql/000002_demo.up.sql":   "ALTER TABLE a ADD COLUMN b int;\n",
		"cmd/migrate/migration/demo_sql/000002_demo.down.sql": "ALTER TABLE a DROP COLUMN b;\n",
	}

	for _, move := range []bool{false, true} {
		name := "复制方式"
		if move {
			name = "移动方式"
		}
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())

			for rel, body := range want {
				writeRelFile(t, filepath.ToSlash(filepath.Join(PluginDir(uid), rel)), body)
			}
			if !HasMigrationSQL(uid) {
				t.Fatal("安装窗口内应能从包内识别到迁移 SQL")
			}

			snap := NewSnapshot()
			written, err := ApplyFiles(uid, nil, snap, move)
			if err != nil {
				t.Fatalf("ApplyFiles: %v", err)
			}
			if len(written) != len(want) {
				t.Fatalf("应落位 %d 个文件，实际 %d: %+v", len(want), len(written), written)
			}

			for rel, body := range want {
				got, err := os.ReadFile(filepath.FromSlash(rel))
				if err != nil {
					t.Fatalf("迁移 SQL 未落位 %s: %v", rel, err)
				}
				if string(got) != body {
					t.Fatalf("%s 内容不一致: %q", rel, got)
				}
				if move {
					// 移动方式：归档里的源文件应被移走，只剩项目里的那一份
					if _, err := os.Stat(filepath.FromSlash(filepath.Join(PluginDir(uid), rel))); !os.IsNotExist(err) {
						t.Fatalf("移动方式下归档源文件应被移除: %s", rel)
					}
				}
			}
			if !HasMigrationSQL(uid) {
				t.Fatal("落位后（含移动方式源文件已移走）仍应能识别到迁移 SQL")
			}
		})
	}
}
