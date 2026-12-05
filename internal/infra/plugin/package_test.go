package plugin

import (
	"archive/zip"
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestPluginPackageLifecycle 在临时目录中验证「上传包解析 → 1:1 复制 → .runtime → 删除 → 快照回滚」闭环，
// 不依赖数据库，也不在项目中留下任何文件。
func TestPluginPackageLifecycle(t *testing.T) {
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(orig) }()

	// 构造插件 zip：包结构固定，info.yaml 位于第一层（无 {uid}/ 包裹目录）
	files := map[string]string{
		"info.yaml":                     "uid: demo_news\ntitle: 资讯管理\nauthor: tester\nversion: 1.0.0\nstate: 2\n",
		"config.yaml":                   "go_dependencies: []\nrouter:\n  imports: []\nprotected_files: []\n",
		"internal/handler/demo_news.go": "package handler\n",
		"web/src/views/admin/demo_news/index.vue": "<template><div>hi</div></template>\n",
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, content := range files {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(tmp, "demo_news.zip")
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. 包内 uid 探测
	uid, err := PeekUID(zipPath)
	if err != nil {
		t.Fatalf("PeekUID: %v", err)
	}
	if uid != "demo_news" {
		t.Fatalf("PeekUID 期望 demo_news，实际 %s", uid)
	}
	// PeekInfo 在解压前就能拿到归一化版本，更新流程据此先校验再解压
	if pi, err := PeekInfo(zipPath); err != nil || pi.Version != "v1.0.0" {
		t.Fatalf("PeekInfo: %v / %+v", err, pi)
	}

	// 2. 解压 + 包校验
	info, err := ExtractZip(zipPath, uid)
	if err != nil {
		t.Fatalf("ExtractZip: %v", err)
	}
	// 包内 version 写的是 1.0.0（无 v 前缀），应被提前归一化为 v1.0.0
	if info.Version != "v1.0.0" {
		t.Fatalf("version 归一化错误: %s", info.Version)
	}

	// 3. 待复制文件清单：info.yaml / config.yaml / .package 应被排除
	pkgFiles, err := PackageFiles(uid)
	if err != nil {
		t.Fatalf("PackageFiles: %v", err)
	}
	if len(pkgFiles) != 2 {
		t.Fatalf("期望 2 个待复制文件，实际 %d: %+v", len(pkgFiles), pkgFiles)
	}

	// 4. 冲突检测（临时目录中没有同名文件）
	conflicts, err := DetectConflicts(uid)
	if err != nil {
		t.Fatalf("DetectConflicts: %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("不应有冲突: %+v", conflicts)
	}

	// 5. 安装窗口：1:1 复制，并验证「预编译失败回滚」会删除本次新建的文件
	installSnap := NewSnapshot()
	_ = installSnap.Capture("go.mod") // 模拟工具链文件（窗口开始时不存在）
	installed, err := ApplyFiles(uid, nil, installSnap, false)
	if err != nil {
		t.Fatalf("ApplyFiles: %v", err)
	}
	if len(installed) != 2 {
		t.Fatalf("期望落位 2 个文件，实际 %d", len(installed))
	}
	for _, f := range installed {
		exists, sum, err := StatMD5(f.Path)
		if err != nil || !exists {
			t.Fatalf("文件 %s 未落位: %v", f.Path, err)
		}
		if sum != f.MD5 {
			t.Fatalf("文件 %s md5 不一致", f.Path)
		}
	}
	if err := installSnap.Restore(); err != nil {
		t.Fatalf("安装窗口回滚: %v", err)
	}
	if exists, _, _ := StatMD5(installed[0].Path); exists {
		t.Fatal("安装窗口回滚后，本次新建的文件应被删除")
	}

	// 5b. 重新复制（模拟安装成功落位），后续测试以此为基础
	written, err := ApplyFiles(uid, nil, NewSnapshot(), false)
	if err != nil {
		t.Fatalf("重新 ApplyFiles: %v", err)
	}

	// 6. .runtime 读写
	if err := SaveRuntime(uid, &Runtime{Version: info.Version, Files: written}); err != nil {
		t.Fatalf("SaveRuntime: %v", err)
	}
	rt, err := LoadRuntime(uid)
	if err != nil || len(rt.Files) != 2 {
		t.Fatalf("LoadRuntime 失败: %v, %+v", err, rt)
	}

	// 7. 用户改动识别
	target := written[0].Path
	if err := os.WriteFile(filepath.FromSlash(target), []byte("user changed"), 0o644); err != nil {
		t.Fatal(err)
	}
	modified, err := ModifiedFiles(uid)
	if err != nil || len(modified) != 1 || modified[0] != target {
		t.Fatalf("ModifiedFiles 未正确识别: %v, %+v", err, modified)
	}

	// 8. 卸载窗口使用独立快照：按 .runtime 还原（原本不存在的文件即删除）后回滚，应恢复删除前的内容
	uninstallSnap := NewSnapshot()
	if _, err := RestoreInstalledFiles(uid, nil, uninstallSnap, nil); err != nil {
		t.Fatalf("RestoreInstalledFiles: %v", err)
	}
	if exists, _, _ := StatMD5(target); exists {
		t.Fatal("删除后文件仍然存在")
	}
	if err := uninstallSnap.Restore(); err != nil {
		t.Fatalf("卸载窗口回滚: %v", err)
	}
	data, err := os.ReadFile(filepath.FromSlash(target))
	if err != nil || string(data) != "user changed" {
		t.Fatalf("卸载窗口回滚后内容不正确: %q, %v", string(data), err)
	}
}

// TestStageZipKeepsExistingPluginUntilCommit 暂存解压不覆盖现有插件目录，提交后才整体替换并保留 .runtime
func TestStageZipKeepsExistingPluginUntilCommit(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_stage"
	const target = "internal/demo_stage.go"

	// 旧版本插件目录与运行记录
	oldDir := PluginDir(uid)
	if err := os.MkdirAll(oldDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, InfoFileName), []byte("uid: "+uid+"\ntitle: 旧版本\nversion: 1.0.0\nstate: 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(oldDir, RuntimeName), []byte(`{"uid":"demo_stage","version":"v1.0.0","files":[]}`), 0o644); err != nil {
		t.Fatal(err)
	}

	zipPath := filepath.Join(t.TempDir(), "v2.zip")
	writeTestZip(t, zipPath, []string{InfoFileName, target}, map[string]string{
		InfoFileName: "uid: " + uid + "\ntitle: 新版本\nversion: 2.0.0\nstate: 2\n",
		target:       "package demo\n",
	})

	staged, err := StageZip(zipPath, uid)
	if err != nil {
		t.Fatalf("StageZip: %v", err)
	}
	if staged.Info.Version != "v2.0.0" {
		t.Fatalf("暂存包版本 = %s，期望 v2.0.0", staged.Info.Version)
	}
	// 未提交前旧目录必须完好，新文件不能出现在 plugin/{uid} 中
	oldInfo, err := LoadInfo(uid)
	if err != nil || oldInfo.Version != "v1.0.0" || oldInfo.Title != "旧版本" {
		t.Fatalf("暂存阶段不应修改旧插件: %+v, %v", oldInfo, err)
	}
	if _, err := os.Stat(filepath.Join(oldDir, filepath.FromSlash(target))); !os.IsNotExist(err) {
		t.Fatalf("暂存阶段不应将新文件写入插件目录: %v", err)
	}

	// 清理暂存后旧插件保持原样，暂存目录不残留
	staged.Cleanup()
	if _, err := os.Stat(filepath.Join(oldDir, InfoFileName)); err != nil {
		t.Fatalf("清理暂存不应影响旧插件: %v", err)
	}
	entries, err := os.ReadDir(BackupsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".staging-") {
			t.Fatalf("清理后不应残留暂存目录: %s", e.Name())
		}
	}

	// 重新暂存并提交：替换旧包且把旧 .runtime 带到新目录
	staged, err = StageZip(zipPath, uid)
	if err != nil {
		t.Fatalf("StageZip(第二次): %v", err)
	}
	defer staged.Cleanup()
	if err := staged.Commit(); err != nil {
		t.Fatalf("Commit: %v", err)
	}
	newInfo, err := LoadInfo(uid)
	if err != nil || newInfo.Version != "v2.0.0" || newInfo.Title != "新版本" {
		t.Fatalf("提交后应为新版本: %+v, %v", newInfo, err)
	}
	if data, err := os.ReadFile(filepath.Join(oldDir, RuntimeName)); err != nil || !strings.Contains(string(data), "v1.0.0") {
		t.Fatalf("提交后应保留旧 .runtime: %q, %v", string(data), err)
	}
}

// writeTestZip 把 name→content 写入 zipPath（按传入顺序写入，便于验证顺序相关逻辑）
func writeTestZip(t *testing.T, zipPath string, names []string, contents map[string]string) {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, name := range names {
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(contents[name])); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(zipPath, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestValidateUIDReserved 插件标识除字符合法性外，还要挡住保留名与超长值
func TestValidateUIDReserved(t *testing.T) {
	for _, uid := range []string{"demo_news", "a", "abc123", strings.Repeat("a", maxUIDLen)} {
		if err := ValidateUID(uid); err != nil {
			t.Fatalf("%q 应通过校验，实际: %v", uid, err)
		}
	}
	invalid := []string{"main", "backups", strings.Repeat("a", maxUIDLen+1), "../evil", "Demo", "1abc"}
	for _, uid := range invalid {
		if err := ValidateUID(uid); err == nil {
			t.Fatalf("%q 应被拒绝", uid)
		}
	}
}

// TestExtractZipIgnoresHostFiles 包内伪造的 .runtime / .package 不得落盘
func TestExtractZipIgnoresHostFiles(t *testing.T) {
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(orig) }()

	names := []string{"info.yaml", ".runtime", ".package", "web/src/views/admin/x.vue"}
	contents := map[string]string{
		"info.yaml":                 "uid: demo_pkg\ntitle: 测试\nversion: 1.0.0\nstate: 2\n",
		".runtime":                  `{"uid":"demo_pkg","files":[{"path":"web/src/main.ts"}]}`,
		".package":                  `["internal/handler/evil.go"]`,
		"web/src/views/admin/x.vue": "<template><div /></template>\n",
	}

	zipPath := filepath.Join(tmp, "pkg.zip")
	writeTestZip(t, zipPath, names, contents)

	if _, err := ExtractZip(zipPath, "demo_pkg"); err != nil {
		t.Fatalf("ExtractZip: %v", err)
	}
	if _, err := os.Stat(filepath.Join("plugin", "demo_pkg", RuntimeName)); !os.IsNotExist(err) {
		t.Fatalf("包内 .runtime 不应落盘（期望不存在，实际 err=%v）", err)
	}
	// .package 由宿主生成，内容必须是本次解压的真实清单，而不是包内伪造值
	rels, err := readPackageList(filepath.Join("plugin", "demo_pkg"))
	if err != nil {
		t.Fatalf("readPackageList: %v", err)
	}
	for _, rel := range rels {
		if rel == "internal/handler/evil.go" {
			t.Fatalf(".package 不应采信包内内容: %v", rels)
		}
	}
}

// TestExtractZipRejectsOversizeFile 单文件超过 5MB 直接拒绝
func TestExtractZipRejectsOversizeFile(t *testing.T) {
	t.Chdir(t.TempDir())
	zipPath := filepath.Join(t.TempDir(), "big.zip")
	writeTestZip(t, zipPath, []string{"info.yaml", "internal/big.bin"}, map[string]string{
		"info.yaml":        "uid: demo_big\nversion: 1.0.0\n",
		"internal/big.bin": strings.Repeat("a", 5<<20+1),
	})

	if _, err := ExtractZip(zipPath, "demo_big"); err == nil || !strings.Contains(err.Error(), "单文件大小上限") {
		t.Fatalf("超 5MB 的单文件应被拒绝，实际 %v", err)
	}
	if _, err := os.Stat(PluginDir("demo_big")); !os.IsNotExist(err) {
		t.Fatalf("校验失败不应留下插件目录，实际 err=%v", err)
	}
}

// TestExtractZipRejectsOversizeTotal 解压总量超过 30MB 直接拒绝（单文件均未超限）
func TestExtractZipRejectsOversizeTotal(t *testing.T) {
	t.Chdir(t.TempDir())
	oneMB := strings.Repeat("b", 1<<20)
	names := []string{"info.yaml"}
	contents := map[string]string{"info.yaml": "uid: demo_total\nversion: 1.0.0\n"}
	for i := 0; i < 31; i++ {
		name := fmt.Sprintf("internal/f%02d.bin", i)
		names = append(names, name)
		contents[name] = oneMB
	}
	zipPath := filepath.Join(t.TempDir(), "total.zip")
	writeTestZip(t, zipPath, names, contents)

	if _, err := ExtractZip(zipPath, "demo_total"); err == nil || !strings.Contains(err.Error(), "解压总量") {
		t.Fatalf("解压总量超 30MB 应被拒绝，实际 %v", err)
	}
}

// TestCleanTempDirs 崩溃残留的清理规则：陈旧 staging 删、新建 staging 留、
// plugin/{uid} 缺失时 .old-{uid}-* 必须保留（它可能是唯一副本）
func TestCleanTempDirs(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll(BackupsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(BackupsDir, ".staging-old-1")
	fresh := filepath.Join(BackupsDir, ".staging-new-1")
	keepOld := filepath.Join(BackupsDir, ".old-demo-1")
	for _, d := range []string{stale, fresh, keepOld} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	oldTime := time.Now().Add(-2 * time.Hour)
	if err := os.Chtimes(stale, oldTime, oldTime); err != nil {
		t.Fatal(err)
	}

	cleanTempDirs("demo")
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatalf("超过保留时长的 staging 应被清理，实际 err=%v", err)
	}
	if _, err := os.Stat(fresh); err != nil {
		t.Fatalf("新建的 staging 可能是并发上传，不应被清理: %v", err)
	}
	if _, err := os.Stat(keepOld); err != nil {
		t.Fatalf("plugin/demo 不存在时 .old 必须保留: %v", err)
	}

	// 插件目录已就位后，同 uid 的 .old 才是冗余副本
	if err := os.MkdirAll(PluginDir("demo"), 0o755); err != nil {
		t.Fatal(err)
	}
	cleanTempDirs("demo")
	if _, err := os.Stat(keepOld); !os.IsNotExist(err) {
		t.Fatalf("目录已存在时 .old 应被清理，实际 err=%v", err)
	}
}

// TestExtractZipCleansStaging 成功解压后不得在 backups 留下 .staging-*
func TestExtractZipCleansStaging(t *testing.T) {
	t.Chdir(t.TempDir())
	zipPath := filepath.Join(t.TempDir(), "ok.zip")
	writeTestZip(t, zipPath, []string{"info.yaml"}, map[string]string{
		"info.yaml": "uid: demo_clean\nversion: 1.0.0\n",
	})
	if _, err := ExtractZip(zipPath, "demo_clean"); err != nil {
		t.Fatalf("ExtractZip: %v", err)
	}
	entries, err := os.ReadDir(BackupsDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".staging-") {
			t.Fatalf("解压成功后不应残留暂存目录: %s", e.Name())
		}
	}
}

// TestPeekInfoRequiresRootInfo 包结构固定：info.yaml 必须在第一层。
// 只有 {uid}/info.yaml 的包裹式打包直接拒绝，不凭嵌套目录决定安装目标。
func TestPeekInfoRequiresRootInfo(t *testing.T) {
	tmp := t.TempDir()
	zipPath := filepath.Join(tmp, "wrapped.zip")
	writeTestZip(t, zipPath, []string{"demo_news/info.yaml"}, map[string]string{
		"demo_news/info.yaml": "uid: demo_news\nversion: 1.0.0\n",
	})

	if _, err := PeekInfo(zipPath); err == nil || !strings.Contains(err.Error(), "根目录缺少") {
		t.Fatalf("包裹式打包应被拒绝，实际 %v", err)
	}
}

// TestExtractZipRejectsWrappedPackage 已知 uid 也不能解压包裹式包：
// 否则 plugin/{uid}/ 下会多出一层 {uid}/ 目录，被当成业务文件复制进项目
func TestExtractZipRejectsWrappedPackage(t *testing.T) {
	t.Chdir(t.TempDir())
	zipPath := filepath.Join(t.TempDir(), "wrapped.zip")
	writeTestZip(t, zipPath, []string{"demo_wrap/info.yaml", "demo_wrap/internal/a.go"}, map[string]string{
		"demo_wrap/info.yaml":     "uid: demo_wrap\nversion: 1.0.0\n",
		"demo_wrap/internal/a.go": "package internal\n",
	})

	if _, err := ExtractZip(zipPath, "demo_wrap"); err == nil || !strings.Contains(err.Error(), "包裹目录") {
		t.Fatalf("应拒绝包裹式打包，实际 %v", err)
	}
	if _, err := os.Stat(PluginDir("demo_wrap")); !os.IsNotExist(err) {
		t.Fatalf("校验失败不应留下插件目录，实际 err=%v", err)
	}
}

// TestOriginalsRestore 覆盖项目文件 → 归档原件 → 卸载还原；更新时 Origin 必须沿用首次记录
func TestOriginalsRestore(t *testing.T) {
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(orig) }()

	const target = "web/src/main.ts"
	const original = "// original project file\n"
	const pluginV1 = "// plugin v1\n"
	const pluginV2 = "// plugin v2\n"

	// 项目侧原文件
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.FromSlash(target), []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	// 插件包：覆盖上面这个文件，并新增一个独立文件
	pdir := filepath.Join(RootDir, "demo_cover")
	if err := os.MkdirAll(filepath.Join(pdir, "web", "src"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pdir, "web", "src", "main.ts"), []byte(pluginV1), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(pdir, InfoFileName), []byte("uid: demo_cover\nversion: 1.0.0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	list := "[" + quoteList(target) + "]"
	if err := os.WriteFile(filepath.Join(pdir, PackageListName), []byte(list), 0o644); err != nil {
		t.Fatal(err)
	}

	snap := NewSnapshot()
	written, err := ApplyFiles("demo_cover", map[string]string{target: "cover"}, snap, false)
	if err != nil {
		t.Fatalf("ApplyFiles: %v", err)
	}
	if err := ArchiveOriginals("demo_cover", written, snap); err != nil {
		t.Fatalf("ArchiveOriginals: %v", err)
	}
	if err := SaveRuntime("demo_cover", &Runtime{Files: written}); err != nil {
		t.Fatal(err)
	}

	originMD5 := md5Hex([]byte(original))
	if len(written) != 1 || written[0].Origin != originMD5 {
		t.Fatalf("Origin 应为项目原文件 md5 %s，实际 %+v", originMD5, written)
	}

	// 更新：改成 v2 再落位，Origin 仍必须是项目原文件（不能变成 v1）
	if err := os.WriteFile(filepath.Join(pdir, "web", "src", "main.ts"), []byte(pluginV2), 0o644); err != nil {
		t.Fatal(err)
	}
	upSnap := NewSnapshot()
	written2, err := ApplyFiles("demo_cover", map[string]string{target: "cover"}, upSnap, false)
	if err != nil {
		t.Fatalf("ApplyFiles(更新): %v", err)
	}
	if written2[0].Origin != originMD5 {
		t.Fatalf("更新后 Origin 应沿用 %s，实际 %+v", originMD5, written2[0])
	}
	if err := SaveRuntime("demo_cover", &Runtime{Files: written2}); err != nil {
		t.Fatal(err)
	}

	// 卸载：还原原文件、删除插件新增文件
	rmSnap := NewSnapshot()
	if _, err := RestoreInstalledFiles("demo_cover", nil, rmSnap, nil); err != nil {
		t.Fatalf("RestoreInstalledFiles: %v", err)
	}
	got, err := os.ReadFile(filepath.FromSlash(target))
	if err != nil {
		t.Fatalf("读取还原后的文件: %v", err)
	}
	if string(got) != original {
		t.Fatalf("应还原为项目原文件，实际 %q", string(got))
	}
}

// quoteList 生成 .package 清单里的 JSON 字符串
func quoteList(s string) string {
	return `"` + s + `"`
}

// quoteAll 批量把路径包成 JSON 字符串数组元素
func quoteAll(items []string) []string {
	out := make([]string, 0, len(items))
	for _, item := range items {
		out = append(out, quoteList(item))
	}
	return out
}

// TestHasPackageSQL 包内是否自带迁移 SQL，按包文件清单判断（与源码树目录无关）
func TestHasPackageSQL(t *testing.T) {
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(orig) }()

	// 清单里的每个路径都要真实存在：PackageFiles 会按清单逐项算 md5，缺文件即跳过
	writePkg := func(uid string, rels []string) {
		dir := filepath.Join(RootDir, uid)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, InfoFileName), []byte("uid: "+uid+"\nversion: 1.0.0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		for _, rel := range rels {
			full := filepath.Join(dir, filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte("-- test\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		data := "[" + strings.Join(quoteAll(rels), ",") + "]"
		if err := os.WriteFile(filepath.Join(dir, PackageListName), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writePkg("demo_sql", []string{"cmd/migrate/migration/demo_sql/000001_init.up.sql", "web/src/views/admin/demo_sql/index.vue"})
	if !packageHasFile("demo_sql", ".up.sql", ".down.sql") {
		t.Fatal("包内含 .up.sql 时应判定有迁移")
	}

	writePkg("demo_front", []string{"web/src/views/admin/demo_front/index.vue"})
	if packageHasFile("demo_front", ".up.sql", ".down.sql") {
		t.Fatal("包内无 SQL 时应判定无迁移")
	}
}

// TestDetectConflictsSkipsOwnFiles 更新场景：目标文件仍是上一版插件内容（md5 与 .runtime 一致）
// 时应自动覆盖、不视为冲突；用户改动过的文件仍必须上报冲突。移动/复制两种安装方式都覆盖，
// 并走真实链路 ExtractZip → ApplyFiles → SaveRuntime，而不是手写归档目录。
func TestDetectConflictsSkipsOwnFiles(t *testing.T) {
	for _, move := range []bool{true, false} {
		name := "copy"
		if move {
			name = "move"
		}
		t.Run(name, func(t *testing.T) {
			t.Chdir(t.TempDir())
			testDetectConflicts(t, move)
		})
	}
}

func testDetectConflicts(t *testing.T, move bool) {
	t.Helper()
	const target = "web/src/views/admin/demo_x/index.vue"
	const uid = "demo_x"
	writeV := func(version, content string) string {
		path := filepath.Join(t.TempDir(), "v"+version+".zip")
		writeTestZip(t, path,
			[]string{InfoFileName, ConfigFileName, target},
			map[string]string{
				InfoFileName:   "uid: " + uid + "\nversion: " + version + "\n",
				ConfigFileName: "go_dependencies: []\nweb_dependencies: []\n",
				target:         content,
			})
		return path
	}

	// v1：真实链路解压 → 落位 → 记录 .runtime
	info, err := ExtractZip(writeV("1.0.0", "plugin v1"), uid)
	if err != nil {
		t.Fatalf("ExtractZip(v1): %v", err)
	}
	if info.Version != "v1.0.0" {
		t.Fatalf("version 归一化错误: %s", info.Version)
	}
	written, err := ApplyFiles(uid, nil, NewSnapshot(), move)
	if err != nil {
		t.Fatalf("ApplyFiles(v1): %v", err)
	}
	if err := SaveRuntime(uid, &Runtime{Version: info.Version, Files: written}); err != nil {
		t.Fatal(err)
	}

	// v2：同路径换内容；换目录后 .runtime 必须被带到新归档目录，否则冲突豁免与卸载清单都会失效
	if _, err := ExtractZip(writeV("2.0.0", "plugin v2"), uid); err != nil {
		t.Fatalf("ExtractZip(v2): %v", err)
	}
	rt, err := LoadRuntime(uid)
	if err != nil {
		t.Fatalf("LoadRuntime: %v", err)
	}
	if len(rt.Files) != 1 || rt.Files[0].Path != target {
		t.Fatalf("换目录后 .runtime 未保留: %+v", rt)
	}

	conflicts, err := DetectConflicts(uid)
	if err != nil {
		t.Fatalf("DetectConflicts: %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("上一版插件文件不应视为冲突，实际 %+v", conflicts)
	}

	// 用户改动了目标文件：md5 与 .runtime 不一致，必须上报冲突
	if err := os.WriteFile(filepath.FromSlash(target), []byte("user modified"), 0o644); err != nil {
		t.Fatal(err)
	}
	conflicts, err = DetectConflicts(uid)
	if err != nil {
		t.Fatalf("DetectConflicts(用户改动): %v", err)
	}
	if len(conflicts) != 1 || conflicts[0].NewFile != target {
		t.Fatalf("用户改动应上报 1 个冲突，实际 %+v", conflicts)
	}

	// 用户把文件改回与上一版完全相同的字节：按 md5 豁免，会被静默覆盖（已记录的取舍）
	if err := os.WriteFile(filepath.FromSlash(target), []byte("plugin v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	conflicts, err = DetectConflicts(uid)
	if err != nil {
		t.Fatalf("DetectConflicts(回改旧内容): %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("与上一版字节相同时也应豁免，实际 %+v", conflicts)
	}
}
