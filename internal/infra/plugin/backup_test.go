package plugin

import (
	"archive/zip"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// writeRelFile 在测试根目录（cwd）下按斜杠路径写文件，自动创建父目录
func writeRelFile(t *testing.T, rel, content string) {
	t.Helper()
	p := filepath.FromSlash(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatalf("创建目录 %s 失败: %v", filepath.Dir(p), err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatalf("写入 %s 失败: %v", rel, err)
	}
}

// readRelFile 读取测试根目录（cwd）下的文件内容
func readRelFile(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatalf("读取 %s 失败: %v", rel, err)
	}
	return string(data)
}

// relExists 判断测试根目录（cwd）下的路径是否存在
func relExists(rel string) bool {
	_, err := os.Stat(filepath.FromSlash(rel))
	return err == nil
}

// readZipEntries 读取 zip 条目内容，并返回写入顺序
func readZipEntries(t *testing.T, zipPath string) (map[string]string, []string) {
	t.Helper()
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("打开 zip %s 失败: %v", zipPath, err)
	}
	defer func() { _ = r.Close() }()

	files := make(map[string]string, len(r.File))
	order := make([]string, 0, len(r.File))
	for _, f := range r.File {
		rc, err := f.Open()
		if err != nil {
			t.Fatalf("打开 zip 条目 %s 失败: %v", f.Name, err)
		}
		data, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil {
			t.Fatalf("读取 zip 条目 %s 失败: %v", f.Name, err)
		}
		files[f.Name] = string(data)
		order = append(order, f.Name)
	}
	return files, order
}

// TestSnapshotCaptureMissingFile 窗口开始时文件不存在时记录 nil，Captured 返回 false
func TestSnapshotCaptureMissingFile(t *testing.T) {
	t.Chdir(t.TempDir())

	s := NewSnapshot()
	const rel = "web/src/views/admin/demo/new.vue"
	if err := s.Capture(rel); err != nil {
		t.Fatalf("Capture(不存在的文件) 不应报错: %v", err)
	}
	data, ok := s.Files[rel]
	if !ok {
		t.Fatalf("不存在的文件也必须登记到快照中（值为 nil），实际 %v", s.Files)
	}
	if data != nil {
		t.Fatalf("不存在的文件内容应为 nil，实际 %q", data)
	}
	if got, ok := s.Captured(rel); ok || got != nil {
		t.Fatalf("Captured 对不存在的文件应返回 (nil,false)，实际 (%q,%v)", got, ok)
	}
	if !slices.Equal(s.order, []string{rel}) {
		t.Fatalf("order 应恰好记录一次 %q，实际 %v", rel, s.order)
	}
}

// TestSnapshotCaptureKeepsFirst 同一路径重复捕获只保留第一次内容（回滚基准是窗口开始时的状态）
func TestSnapshotCaptureKeepsFirst(t *testing.T) {
	t.Chdir(t.TempDir())

	const rel = "web/src/main.ts"
	writeRelFile(t, rel, "// 窗口开始时\n")

	s := NewSnapshot()
	if err := s.Capture(rel); err != nil {
		t.Fatalf("首次 Capture: %v", err)
	}
	// 窗口内文件被改写后再捕获，不应污染基准
	writeRelFile(t, rel, "// 插件写入的内容\n")
	if err := s.Capture(rel); err != nil {
		t.Fatalf("重复 Capture 不应报错: %v", err)
	}

	if got, ok := s.Captured(rel); !ok || string(got) != "// 窗口开始时\n" {
		t.Fatalf("应保留第一次捕获的内容，实际 (%q,%v)", got, ok)
	}
	if len(s.order) != 1 {
		t.Fatalf("重复捕获同一路径不应追加 order，实际 %v", s.order)
	}
}

// TestSnapshotCaptureNormalizesPath 反斜杠写法与斜杠写法归一化为同一个 key
func TestSnapshotCaptureNormalizesPath(t *testing.T) {
	t.Chdir(t.TempDir())

	const rel = "web/src/main.ts"
	writeRelFile(t, rel, "content\n")

	s := NewSnapshot()
	// filepath.Join 在 Windows 上给出反斜杠写法，在类 Unix 上仍是斜杠
	platformStyle := filepath.Join("web", "src", "main.ts")
	if err := s.Capture(platformStyle); err != nil {
		t.Fatalf("Capture(%q): %v", platformStyle, err)
	}
	if _, ok := s.Files[rel]; !ok {
		t.Fatalf("快照 key 应归一化为斜杠路径 %q，实际 %v", rel, s.Files)
	}
	if got, ok := s.Captured(rel); !ok || string(got) != "content\n" {
		t.Fatalf("两种写法应指向同一份内容，实际 (%q,%v)", got, ok)
	}

	// 换一种写法再捕获，属于同一路径，不应重复登记
	if err := s.Capture(rel); err != nil {
		t.Fatalf("Capture(%q): %v", rel, err)
	}
	if len(s.order) != 1 {
		t.Fatalf("同一路径的不同写法只应登记一次，实际 %v", s.order)
	}
}

// TestSnapshotCaptureReadError 读取失败且不是「不存在」（如目标是目录）时必须原样返回错误
func TestSnapshotCaptureReadError(t *testing.T) {
	t.Chdir(t.TempDir())

	const dir = "web/src/not_a_file"
	if err := os.MkdirAll(filepath.FromSlash(dir), 0o755); err != nil {
		t.Fatal(err)
	}

	s := NewSnapshot()
	if err := s.Capture(dir); err == nil {
		t.Fatal("对目录调用 Capture 应返回错误")
	}
	if _, ok := s.Files[dir]; ok {
		t.Fatalf("读取失败时不应登记该路径，实际 %v", s.Files)
	}
	if len(s.order) != 0 {
		t.Fatalf("读取失败时不应追加 order，实际 %v", s.order)
	}
}

// TestSnapshotCapturedUncaptured 未捕获过的路径即使磁盘上存在，也返回 false
func TestSnapshotCapturedUncaptured(t *testing.T) {
	t.Chdir(t.TempDir())

	writeRelFile(t, "web/src/main.ts", "content\n")

	s := NewSnapshot()
	if got, ok := s.Captured("web/src/main.ts"); ok || got != nil {
		t.Fatalf("未捕获的路径应返回 (nil,false)，实际 (%q,%v)", got, ok)
	}
}

// TestSnapshotRestore 逆序回滚覆盖四种情形：改写还原、删除重建、嵌套目录重建、新建文件删除并清理空目录
func TestSnapshotRestore(t *testing.T) {
	t.Chdir(t.TempDir())

	// 窗口开始时的项目状态
	writeRelFile(t, "web/src/keep.ts", "keep-orig")
	writeRelFile(t, "web/src/gone.ts", "gone-orig")
	writeRelFile(t, "web/src/nested/deep/config.go", "deep-orig")

	s := NewSnapshot()
	for _, rel := range []string{
		"web/src/keep.ts",
		"web/src/gone.ts",
		"web/src/nested/deep/config.go",
		"web/src/new.ts",                // 窗口开始时不存在
		"web/src/tmpdir/sub/created.ts", // 窗口开始时不存在（目录也不存在）
	} {
		if err := s.Capture(rel); err != nil {
			t.Fatalf("Capture(%s): %v", rel, err)
		}
	}

	// 模拟插件窗口内的改动
	writeRelFile(t, "web/src/keep.ts", "plugin-edit")
	if err := os.Remove(filepath.FromSlash("web/src/gone.ts")); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(filepath.FromSlash("web/src/nested")); err != nil {
		t.Fatal(err)
	}
	writeRelFile(t, "web/src/new.ts", "plugin-new")
	writeRelFile(t, "web/src/tmpdir/sub/created.ts", "plugin-created")

	if err := s.Restore(); err != nil {
		t.Fatalf("Restore: %v", err)
	}

	if got := readRelFile(t, "web/src/keep.ts"); got != "keep-orig" {
		t.Fatalf("被改写的文件应还原，实际 %q", got)
	}
	if got := readRelFile(t, "web/src/gone.ts"); got != "gone-orig" {
		t.Fatalf("被删除的文件应重建，实际 %q", got)
	}
	if got := readRelFile(t, "web/src/nested/deep/config.go"); got != "deep-orig" {
		t.Fatalf("被删目录内的文件应连同目录一起重建，实际 %q", got)
	}
	if relExists("web/src/new.ts") {
		t.Fatal("窗口内新建的文件应被删除")
	}
	if relExists("web/src/tmpdir") {
		t.Fatal("删除新建文件后，因此变空的目录链应被清理")
	}
	if !relExists("web/src") {
		t.Fatal("仍有其它文件的目录不应被清理")
	}
}

// TestSnapshotRestoreEmpty 空快照回滚不报错，也不影响磁盘上已有的文件
func TestSnapshotRestoreEmpty(t *testing.T) {
	t.Chdir(t.TempDir())

	writeRelFile(t, "web/src/main.ts", "keep")

	s := NewSnapshot()
	if err := s.Restore(); err != nil {
		t.Fatalf("空快照 Restore 不应报错: %v", err)
	}
	if got := readRelFile(t, "web/src/main.ts"); got != "keep" {
		t.Fatalf("空快照不应改动磁盘文件，实际 %q", got)
	}
}

// TestSnapshotArchive 备份只收录窗口开始时存在的文件，缺失文件跳过；父目录自动创建
func TestSnapshotArchive(t *testing.T) {
	t.Chdir(t.TempDir())

	writeRelFile(t, "web/src/main.ts", "main-orig")
	writeRelFile(t, "web/src/b.ts", "b-orig")

	s := NewSnapshot()
	for _, rel := range []string{"web/src/main.ts", "web/src/b.ts", "web/src/missing.ts"} {
		if err := s.Capture(rel); err != nil {
			t.Fatalf("Capture(%s): %v", rel, err)
		}
	}
	// 窗口内改动不应影响备份内容（备份取自快照）
	writeRelFile(t, "web/src/main.ts", "plugin-edit")

	zipPath := filepath.Join(BackupsDir, "nested", "demo.zip")
	if err := s.Archive(zipPath); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	if !relExists(zipPath) {
		t.Fatalf("备份文件未生成: %s", zipPath)
	}

	files, order := readZipEntries(t, zipPath)
	if _, ok := files["web/src/missing.ts"]; ok {
		t.Fatalf("窗口开始时不存在（值为 nil）的文件不应写入备份，实际条目 %v", order)
	}
	if want := []string{"web/src/main.ts", "web/src/b.ts"}; !slices.Equal(order, want) {
		t.Fatalf("备份条目应按捕获顺序排列 %v，实际 %v", want, order)
	}
	if files["web/src/main.ts"] != "main-orig" {
		t.Fatalf("备份应为快照内容而非窗口内改动，实际 %q", files["web/src/main.ts"])
	}
	if files["web/src/b.ts"] != "b-orig" {
		t.Fatalf("第二条备份内容错误，实际 %q", files["web/src/b.ts"])
	}
}

// TestSnapshotArchiveOverwrite 重复备份到同一路径时整体覆盖，不出现重复条目
func TestSnapshotArchiveOverwrite(t *testing.T) {
	t.Chdir(t.TempDir())

	writeRelFile(t, "web/src/main.ts", "v1")
	zipPath := filepath.Join(BackupsDir, "demo.zip")

	first := NewSnapshot()
	if err := first.Capture("web/src/main.ts"); err != nil {
		t.Fatal(err)
	}
	if err := first.Archive(zipPath); err != nil {
		t.Fatalf("首次 Archive: %v", err)
	}

	writeRelFile(t, "web/src/main.ts", "v2")
	second := NewSnapshot()
	if err := second.Capture("web/src/main.ts"); err != nil {
		t.Fatal(err)
	}
	if err := second.Archive(zipPath); err != nil {
		t.Fatalf("二次 Archive: %v", err)
	}

	files, order := readZipEntries(t, zipPath)
	if len(order) != 1 {
		t.Fatalf("覆盖后应只有 1 个条目，实际 %v", order)
	}
	if files["web/src/main.ts"] != "v2" {
		t.Fatalf("覆盖后应为最新快照内容，实际 %q", files["web/src/main.ts"])
	}
}

// TestSnapshotArchiveEmpty 无任何可备份文件时仍生成可解析的空 zip
func TestSnapshotArchiveEmpty(t *testing.T) {
	t.Chdir(t.TempDir())

	s := NewSnapshot()
	if err := s.Capture("web/src/missing.ts"); err != nil {
		t.Fatal(err)
	}

	zipPath := filepath.Join(BackupsDir, "empty.zip")
	if err := s.Archive(zipPath); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	files, order := readZipEntries(t, zipPath)
	if len(files) != 0 || len(order) != 0 {
		t.Fatalf("快照无可备份文件时应生成空备份，实际 %v", order)
	}
}

// TestSnapshotArchiveCreateError 备份路径不可用时须返回错误，而不是静默成功
func TestSnapshotArchiveCreateError(t *testing.T) {
	t.Chdir(t.TempDir())
	writeRelFile(t, "web/src/main.ts", "content")

	tests := []struct {
		name    string
		zipPath string
		setup   func(t *testing.T)
	}{
		{
			name:    "父路径被普通文件占用",
			zipPath: filepath.Join("blocked", "demo.zip"),
			setup:   func(t *testing.T) { writeRelFile(t, "blocked", "not a dir") },
		},
		{
			name:    "目标路径是已存在的目录",
			zipPath: filepath.Join("backup_dir.zip"),
			setup: func(t *testing.T) {
				if err := os.MkdirAll("backup_dir.zip", 0o755); err != nil {
					t.Fatal(err)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tc.setup(t)
			s := NewSnapshot()
			if err := s.Capture("web/src/main.ts"); err != nil {
				t.Fatal(err)
			}
			if err := s.Archive(tc.zipPath); err == nil {
				t.Fatalf("Archive(%s) 应返回错误", tc.zipPath)
			}
		})
	}
}

// TestSnapshotRestoreError 回滚写入失败时须返回错误（调用方据此记录失败原因）
func TestSnapshotRestoreError(t *testing.T) {
	t.Run("目标位置被目录占用", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeRelFile(t, "web/src/main.ts", "orig")

		s := NewSnapshot()
		if err := s.Capture("web/src/main.ts"); err != nil {
			t.Fatal(err)
		}
		// 窗口内把文件替换成同名目录，回滚时 WriteFile 必然失败
		if err := os.Remove(filepath.FromSlash("web/src/main.ts")); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.FromSlash("web/src/main.ts"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := s.Restore(); err == nil {
			t.Fatal("写入目标被目录占用时 Restore 应返回错误")
		}
	})

	t.Run("父目录被普通文件占用", func(t *testing.T) {
		t.Chdir(t.TempDir())
		writeRelFile(t, "web/a/b/c.txt", "orig")

		s := NewSnapshot()
		if err := s.Capture("web/a/b/c.txt"); err != nil {
			t.Fatal(err)
		}
		// 窗口内把 web/a/b 目录换成同名文件，回滚时 MkdirAll 必然失败
		if err := os.RemoveAll(filepath.FromSlash("web/a/b")); err != nil {
			t.Fatal(err)
		}
		writeRelFile(t, "web/a/b", "not a dir")
		if err := s.Restore(); err == nil {
			t.Fatal("父目录被文件占用时 Restore 应返回错误")
		}
	})
}

// TestBackupName 备份文件名形如 {BackupsDir}/{uid}-{action}-{yyyyMMddHHmmss}-{8 位数字+大写字母}.zip
func TestBackupName(t *testing.T) {
	name := BackupName("demo_plugin", "install")

	if dir := filepath.Dir(name); filepath.ToSlash(dir) != BackupsDir {
		t.Fatalf("备份应位于 %s，实际 %s", BackupsDir, dir)
	}

	re := regexp.MustCompile(`^demo_plugin-install-(\d{14})-([0-9A-Z]{8})\.zip$`)
	m := re.FindStringSubmatch(filepath.Base(name))
	if m == nil {
		t.Fatalf("备份文件名格式不符: %s", filepath.Base(name))
	}

	ts, err := time.ParseInLocation("20060102150405", m[1], time.Local)
	if err != nil {
		t.Fatalf("时间戳段无法解析: %q", m[1])
	}
	if diff := time.Since(ts); diff < 0 || diff > 10*time.Second {
		t.Fatalf("时间戳应接近当前时间，偏差 %v", diff)
	}

	for _, r := range m[2] {
		if r >= 'a' && r <= 'z' {
			t.Fatalf("后缀不应包含小写字母（Windows 文件名大小写不敏感）: %q", m[2])
		}
	}
}

// TestBackupNameUnique 同一秒内的多次备份必须靠随机后缀区分，不能互相覆盖
func TestBackupNameUnique(t *testing.T) {
	const n = 500
	seen := make(map[string]struct{}, n)
	for range n {
		name := BackupName("demo_plugin", "uninstall")
		if _, ok := seen[name]; ok {
			t.Fatalf("备份文件名重复: %s", name)
		}
		seen[name] = struct{}{}
	}
	if len(seen) != n {
		t.Fatalf("应有 %d 个唯一文件名，实际 %d", n, len(seen))
	}
}

// TestBackupModifiedOutsideArchive 用户修改文件备份必须落在 plugin/backups/ 下，
// 不能放在 plugin/{uid}/ 内，避免更新替换归档目录时被一并删除。
func TestBackupModifiedOutsideArchive(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_backup_modified"
	const rel = "internal/handler/demo_backup_modified/a.go"
	copyHostWrite(t, rel, "user modified")

	dir, err := BackupModified(uid, []string{rel})
	if err != nil {
		t.Fatalf("BackupModified: %v", err)
	}
	if dir == "" {
		t.Fatal("有改动文件时应返回备份目录")
	}
	slashDir := filepath.ToSlash(dir)
	prefix := filepath.ToSlash(BackupsDir) + "/" + uid + "-modified-"
	if !strings.HasPrefix(slashDir, prefix) {
		t.Fatalf("备份目录应位于 %s 下，实际 %s", prefix, slashDir)
	}
	if strings.HasPrefix(slashDir, filepath.ToSlash(PluginDir(uid))+"/") {
		t.Fatalf("备份目录不能放在插件归档目录内: %s", slashDir)
	}
	if got := copyHostRead(t, filepath.Join(dir, filepath.FromSlash(rel))); got != "user modified" {
		t.Fatalf("备份内容不符: %q", got)
	}
}

// TestBackupPluginDir 更新前备份应生成 zip，并完整包含旧归档中的文件与用户修改版本。
func TestBackupPluginDir(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_backup_archive"
	infoPath := filepath.Join(PluginDir(uid), InfoFileName)
	if err := os.MkdirAll(filepath.Dir(infoPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(infoPath, []byte("uid: demo_backup_archive\nversion: v1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	const rel = "internal/handler/demo_backup_archive/a.go"
	copyPkgFile(t, uid, rel, "user modified archive")

	zipPath, err := BackupPluginDir(uid, "pre-update")
	if err != nil {
		t.Fatalf("BackupPluginDir: %v", err)
	}
	if !strings.Contains(filepath.ToSlash(zipPath), "/"+uid+"-pre-update-") {
		t.Fatalf("备份文件名应包含插件与动作标识: %s", zipPath)
	}
	files, _ := readZipEntries(t, zipPath)
	if files[InfoFileName] == "" {
		t.Fatalf("备份 zip 缺少 %s: %v", InfoFileName, files)
	}
	if files[rel] != "user modified archive" {
		t.Fatalf("备份 zip 应包含用户修改后的归档文件，实际 %q", files[rel])
	}
}

// TestBackupPluginDirMissingArchive 归档不存在时必须报错，调用方据此中止更新。
func TestBackupPluginDirMissingArchive(t *testing.T) {
	t.Chdir(t.TempDir())
	if _, err := BackupPluginDir("demo_not_exists", "pre-update"); err == nil {
		t.Fatal("归档目录不存在时应返回错误")
	}
}
