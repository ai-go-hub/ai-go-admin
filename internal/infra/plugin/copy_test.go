package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// copyPkgFile 在插件包目录下写一个待落位文件
func copyPkgFile(t *testing.T, uid, rel, content string) {
	t.Helper()
	p := filepath.Join(RootDir, uid, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// copyPkg 建一个最小插件包：待落位文件 + .package 清单（不写 info.yaml，PackageFiles 不依赖它）
func copyPkg(t *testing.T, uid string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(RootDir, uid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	rels := make([]string, 0, len(files))
	for rel, content := range files {
		rels = append(rels, rel)
		copyPkgFile(t, uid, rel, content)
	}
	data := "[" + strings.Join(quoteAll(rels), ",") + "]"
	if err := os.WriteFile(filepath.Join(dir, PackageListName), []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// copyHostWrite 写入宿主文件（相对项目根，斜杠分隔）
func copyHostWrite(t *testing.T, rel, content string) {
	t.Helper()
	p := filepath.FromSlash(rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// copyHostRead 读取宿主文件内容
func copyHostRead(t *testing.T, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.FromSlash(rel))
	if err != nil {
		t.Fatalf("读取宿主文件 %s: %v", rel, err)
	}
	return string(data)
}

// TestStatMD5 目标文件不存在 / 存在两种返回
func TestStatMD5(t *testing.T) {
	t.Chdir(t.TempDir())

	exists, sum, err := StatMD5("internal/handler/none.go")
	if err != nil {
		t.Fatalf("StatMD5(不存在): %v", err)
	}
	if exists || sum != "" {
		t.Fatalf("不存在时应返回 false/空串，实际 %v %q", exists, sum)
	}

	const content = "package handler\n"
	copyHostWrite(t, "internal/handler/demo.go", content)
	exists, sum, err = StatMD5("internal/handler/demo.go")
	if err != nil {
		t.Fatalf("StatMD5(存在): %v", err)
	}
	if !exists || sum != md5Hex([]byte(content)) {
		t.Fatalf("存在时应返回 true 与 md5，实际 %v %q", exists, sum)
	}
}

// TestStatMD5Directory 目标路径是目录：md5 读取失败必须报错，
// 不能当成「不存在」（会被当新文件覆盖）或「内容一致」（会静默跳过）
func TestStatMD5Directory(t *testing.T) {
	t.Chdir(t.TempDir())
	const rel = "internal/handler/demo_dir.go"
	if err := os.MkdirAll(filepath.FromSlash(rel), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, _, err := StatMD5(rel); err == nil {
		t.Fatal("目录作为目标文件时应返回错误")
	}

	copyPkg(t, "demo_dir", map[string]string{rel: "package handler\n"})
	if _, err := ApplyFiles("demo_dir", nil, nil, false); err == nil {
		t.Fatal("目标是目录时 ApplyFiles 应报错")
	}
}

// TestApplyFilesNewFile 新文件直接落位：Origin 为空、快照无记录（安装前不存在）
func TestApplyFilesNewFile(t *testing.T) {
	t.Chdir(t.TempDir())
	const rel = "internal/handler/demo_new.go"
	copyPkg(t, "demo_new", map[string]string{rel: "package handler\n"})

	// snap 传 nil 覆盖默认分支
	written, err := ApplyFiles("demo_new", nil, nil, false)
	if err != nil {
		t.Fatalf("ApplyFiles: %v", err)
	}
	if len(written) != 1 || written[0].Path != rel {
		t.Fatalf("应落位 1 个文件，实际 %+v", written)
	}
	if written[0].Origin != "" {
		t.Fatalf("安装前不存在时 Origin 应为空，实际 %q", written[0].Origin)
	}
	if got := copyHostRead(t, rel); got != "package handler\n" {
		t.Fatalf("文件内容不符: %q", got)
	}
}

// TestApplyFilesConflictDecisions 已存在且内容不同的目标：
// 未决策必须报错，discard 保留原样，cover 覆盖并记录 Origin/快照
func TestApplyFilesConflictDecisions(t *testing.T) {
	t.Chdir(t.TempDir())
	const rel = "internal/handler/demo_c.go"
	const host = "host v1"
	const pluginV1 = "plugin v1"
	copyHostWrite(t, rel, host)
	copyPkg(t, "demo_c", map[string]string{rel: pluginV1})

	if _, err := ApplyFiles("demo_c", nil, NewSnapshot(), false); err == nil ||
		!strings.Contains(err.Error(), "未处理的冲突") {
		t.Fatalf("未决策时应报冲突错误，实际 %v", err)
	}
	if got := copyHostRead(t, rel); got != host {
		t.Fatalf("报错后不应改动文件，实际 %q", got)
	}

	// discard：跳过该文件，既不落位也不登记
	written, err := ApplyFiles("demo_c", map[string]string{rel: "discard"}, NewSnapshot(), false)
	if err != nil {
		t.Fatalf("ApplyFiles(discard): %v", err)
	}
	if len(written) != 0 {
		t.Fatalf("discard 不应登记落位文件，实际 %+v", written)
	}
	if got := copyHostRead(t, rel); got != host {
		t.Fatalf("discard 不应改动文件，实际 %q", got)
	}

	// cover：覆盖并记录项目原文件 md5
	snap := NewSnapshot()
	written, err = ApplyFiles("demo_c", map[string]string{rel: "cover"}, snap, false)
	if err != nil {
		t.Fatalf("ApplyFiles(cover): %v", err)
	}
	if len(written) != 1 || written[0].Origin != md5Hex([]byte(host)) {
		t.Fatalf("Origin 应为项目原文件 md5，实际 %+v", written)
	}
	if got := copyHostRead(t, rel); got != pluginV1 {
		t.Fatalf("cover 后应为插件内容，实际 %q", got)
	}
	if data, ok := snap.Captured(rel); !ok || string(data) != host {
		t.Fatalf("覆盖前应把项目原文件收进快照，实际 %q %v", data, ok)
	}
}

// TestApplyFilesIdenticalContent 目标文件与插件文件字节一致：
// 视为已就位不复制，但仍登记并纳入快照，供后续原件归档
func TestApplyFilesIdenticalContent(t *testing.T) {
	t.Chdir(t.TempDir())
	const rel = "internal/handler/demo_same.go"
	const same = "same content\n"
	copyHostWrite(t, rel, same)
	copyPkg(t, "demo_same", map[string]string{rel: same})

	snap := NewSnapshot()
	written, err := ApplyFiles("demo_same", nil, snap, false)
	if err != nil {
		t.Fatalf("ApplyFiles: %v", err)
	}
	if len(written) != 1 || written[0].MD5 != written[0].Origin {
		t.Fatalf("内容一致时应登记且 Origin 等于文件 md5，实际 %+v", written)
	}
	if data, ok := snap.Captured(rel); !ok || string(data) != same {
		t.Fatalf("内容一致也应进快照（卸载要按 Origin 从原件库还原），实际 %q %v", data, ok)
	}
	if got := copyHostRead(t, rel); got != same {
		t.Fatalf("文件不应被改写，实际 %q", got)
	}
}

// TestIdenticalContentUninstallable 回归：内容一致分支归档原件后，卸载不再报「缺少原始内容」。
// 修复前该分支不捕获快照，originals.zip 里没有条目，这类插件永远卸不掉。
func TestIdenticalContentUninstallable(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_same_uninstall"
	const rel = "internal/handler/demo_same_uninstall.go"
	const same = "same content\n"
	copyHostWrite(t, rel, same)
	copyPkg(t, uid, map[string]string{rel: same})

	snap := NewSnapshot()
	written, err := ApplyFiles(uid, nil, snap, false)
	if err != nil {
		t.Fatalf("ApplyFiles: %v", err)
	}
	if err := SaveRuntime(uid, &Runtime{Files: written}); err != nil {
		t.Fatalf("SaveRuntime: %v", err)
	}
	if err := ArchiveOriginals(uid, written, snap); err != nil {
		t.Fatalf("ArchiveOriginals: %v", err)
	}

	if _, err := RestoreInstalledFiles(uid, nil, NewSnapshot(), nil); err != nil {
		t.Fatalf("内容一致的插件应能正常卸载，实际 %v", err)
	}
	if got := copyHostRead(t, rel); got != same {
		t.Fatalf("卸载后文件应保持原内容，实际 %q", got)
	}
}

// TestApplyFilesMoveRemovesSource 移动方式：复制成功后删除插件包内的源文件
func TestApplyFilesMoveRemovesSource(t *testing.T) {
	t.Chdir(t.TempDir())
	const rel = "web/src/views/admin/demo_move/index.vue"
	copyPkg(t, "demo_move", map[string]string{rel: "<template/>\n"})

	if _, err := ApplyFiles("demo_move", nil, NewSnapshot(), true); err != nil {
		t.Fatalf("ApplyFiles(move): %v", err)
	}
	if got := copyHostRead(t, rel); got != "<template/>\n" {
		t.Fatalf("移动方式也要落到宿主，实际 %q", got)
	}
	src := filepath.Join(RootDir, "demo_move", filepath.FromSlash(rel))
	if _, err := os.Stat(src); !os.IsNotExist(err) {
		t.Fatalf("移动方式应删除包内源文件，实际 err=%v", err)
	}
	// 移动后清理归档中变空的父目录（保留含 .package 等元数据的插件归档根目录）
	if _, err := os.Stat(filepath.Join(RootDir, "demo_move", "web")); !os.IsNotExist(err) {
		t.Fatalf("移动后归档空目录应被清理，实际 err=%v", err)
	}
	if _, err := os.Stat(filepath.Join(RootDir, "demo_move", PackageListName)); err != nil {
		t.Fatalf("归档根目录的 .package 不应被清理: %v", err)
	}
}

// TestApplyFilesBrokenPackageList .package 清单损坏时，冲突检测与落位都返回解析错误
func TestApplyFilesBrokenPackageList(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := filepath.Join(RootDir, "demo_bad")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, PackageListName), []byte("{not-json"), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := DetectConflicts("demo_bad"); err == nil || !strings.Contains(err.Error(), PackageListName) {
		t.Fatalf("DetectConflicts 应返回清单解析错误，实际 %v", err)
	}
	if _, err := ApplyFiles("demo_bad", nil, nil, false); err == nil {
		t.Fatal("ApplyFiles 应返回清单解析错误")
	}
}

// TestModifiedFiles 按 .runtime 的 md5 识别用户改动：未改动为空、改动列出、文件已删不算改动
func TestModifiedFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_mod"
	const rel = "internal/handler/demo_mod.go"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	copyHostWrite(t, rel, "v1")

	rt := &Runtime{Files: []RuntimeEntry{{Path: rel, MD5: md5Hex([]byte("v1"))}}}
	if err := SaveRuntime(uid, rt); err != nil {
		t.Fatal(err)
	}

	modified, err := ModifiedFiles(uid)
	if err != nil {
		t.Fatalf("ModifiedFiles: %v", err)
	}
	if len(modified) != 0 {
		t.Fatalf("未改动时不应有记录，实际 %v", modified)
	}

	copyHostWrite(t, rel, "v2")
	modified, err = ModifiedFiles(uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(modified) != 1 || modified[0] != rel {
		t.Fatalf("改动后应列出该路径，实际 %v", modified)
	}

	// 文件被删：exists=false，不算用户改动（卸载会按 Origin 处理）
	if err := os.Remove(filepath.FromSlash(rel)); err != nil {
		t.Fatal(err)
	}
	modified, err = ModifiedFiles(uid)
	if err != nil {
		t.Fatal(err)
	}
	if len(modified) != 0 {
		t.Fatalf("文件不存在时不应报改动，实际 %v", modified)
	}

	// .runtime 损坏应报错，而不是当作「无改动」
	if err := os.WriteFile(runtimePath(uid), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ModifiedFiles(uid); err == nil {
		t.Fatal(".runtime 损坏时应返回错误")
	}
}

// TestRestoreInstalledFilesDeleteNew 新装文件卸载时删除并清理空目录；protected 保留
func TestRestoreInstalledFilesDeleteNew(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_del"
	const rel = "internal/handler/demo_del/only.go"
	const keep = "internal/handler/demo_del/keep.go"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	copyHostWrite(t, rel, "plugin")
	copyHostWrite(t, keep, "user data")

	rt := &Runtime{Files: []RuntimeEntry{
		{Path: rel, MD5: md5Hex([]byte("plugin"))},
		{Path: keep, MD5: md5Hex([]byte("user data"))},
	}}
	if err := SaveRuntime(uid, rt); err != nil {
		t.Fatal(err)
	}

	// snap 传 nil 覆盖默认分支；keep 声明为 protected
	kept, err := RestoreInstalledFiles(uid, []string{keep}, nil, nil)
	if err != nil {
		t.Fatalf("RestoreInstalledFiles: %v", err)
	}
	if _, err := os.Stat(filepath.FromSlash(rel)); !os.IsNotExist(err) {
		t.Fatalf("Origin 为空的新装文件应被删除，实际 err=%v", err)
	}
	if got := copyHostRead(t, keep); got != "user data" {
		t.Fatalf("protected 文件必须保留，实际 %q", got)
	}
	// protected 仍由安装器管理，必须继续登记在 .runtime；丢掉它会让下次启用把插件版本
	// 误记成项目原件，卸载时就还原不回真正的原件
	if len(kept) != 1 || kept[0].Path != keep {
		t.Fatalf("protected 文件应继续登记在 .runtime，实际 %+v", kept)
	}
}

// TestRestoreInstalledFilesKeepResidual 禁用保留的残留（钩子实现、钩子依赖的插件包、迁移 SQL）
// 原样留在磁盘上并继续登记在 .runtime，其余落位文件照常删除
func TestRestoreInstalledFilesKeepResidual(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_keep"
	hook := "internal/plugin/" + uid + ".go"
	dep := "internal/service/" + uid + "/service.go"
	sqlFile := MigrationDir + "/" + uid + "/000001_init.up.sql"
	other := "internal/handler/" + uid + "/only.go"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{hook, dep, sqlFile, other} {
		copyHostWrite(t, rel, rel)
	}
	rt := &Runtime{Version: "v1.0.0", WebBootstrap: []string{"web/src/plugin/" + uid + "/bootstrap.ts"}, Files: []RuntimeEntry{
		{Path: hook, MD5: md5Hex([]byte(hook))},
		{Path: dep, MD5: md5Hex([]byte(dep))},
		{Path: sqlFile, MD5: md5Hex([]byte(sqlFile))},
		{Path: other, MD5: md5Hex([]byte(other))},
	}}
	if err := SaveRuntime(uid, rt); err != nil {
		t.Fatal(err)
	}

	// 钩子 import 了 internal/service/{uid}，该目录随钩子一起保留
	kept, err := RestoreInstalledFiles(uid, nil, NewSnapshot(), RetainedOnDisable(uid, []string{"internal/service/" + uid}))
	if err != nil {
		t.Fatalf("RestoreInstalledFiles: %v", err)
	}
	if len(kept) != 3 {
		t.Fatalf("应保留钩子实现、钩子依赖包与迁移 SQL 三个条目，实际 %+v", kept)
	}
	for _, rel := range []string{hook, dep, sqlFile} {
		if got := copyHostRead(t, rel); got != rel {
			t.Fatalf("%s 应原样保留，实际 %q", rel, got)
		}
	}
	if _, err := os.Stat(filepath.FromSlash(other)); !os.IsNotExist(err) {
		t.Fatalf("其余落位文件应被删除，实际 err=%v", err)
	}
}

// TestRestoreInstalledFilesRestoreAndRollback 覆盖过的项目文件按 originals 还原，
// 且还原前的内容进快照，可整体回滚
func TestRestoreInstalledFilesRestoreAndRollback(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_ori"
	const rel = "internal/handler/demo_ori.go"
	const host = "host original"
	const pluginV1 = "plugin v1"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	copyHostWrite(t, rel, pluginV1)
	if err := saveOriginals(uid, map[string][]byte{rel: []byte(host)}); err != nil {
		t.Fatalf("saveOriginals: %v", err)
	}
	rt := &Runtime{Files: []RuntimeEntry{
		{Path: rel, MD5: md5Hex([]byte(pluginV1)), Origin: md5Hex([]byte(host))},
	}}
	if err := SaveRuntime(uid, rt); err != nil {
		t.Fatal(err)
	}

	snap := NewSnapshot()
	if _, err := RestoreInstalledFiles(uid, nil, snap, nil); err != nil {
		t.Fatalf("RestoreInstalledFiles: %v", err)
	}
	if got := copyHostRead(t, rel); got != host {
		t.Fatalf("应还原为项目原文件，实际 %q", got)
	}
	if data, ok := snap.Captured(rel); !ok || string(data) != pluginV1 {
		t.Fatalf("还原前应把插件内容收进快照，实际 %q %v", data, ok)
	}

	// 快照回滚：恢复到卸载前的插件内容
	if err := snap.Restore(); err != nil {
		t.Fatalf("快照回滚: %v", err)
	}
	if got := copyHostRead(t, rel); got != pluginV1 {
		t.Fatalf("回滚后应为插件内容，实际 %q", got)
	}
}

// TestRestoreInstalledFilesMissingOriginal Origin 非空但原件备份缺失：必须报错且不动文件
func TestRestoreInstalledFilesMissingOriginal(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_miss"
	const rel = "internal/handler/demo_miss.go"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	copyHostWrite(t, rel, "plugin v1")
	rt := &Runtime{Files: []RuntimeEntry{
		{Path: rel, MD5: md5Hex([]byte("plugin v1")), Origin: md5Hex([]byte("host"))},
	}}
	if err := SaveRuntime(uid, rt); err != nil {
		t.Fatal(err)
	}

	_, err := RestoreInstalledFiles(uid, nil, NewSnapshot(), nil)
	if err == nil || !strings.Contains(err.Error(), "备份中缺少其原始内容") {
		t.Fatalf("缺原件时应报错，实际 %v", err)
	}
	if got := copyHostRead(t, rel); got != "plugin v1" {
		t.Fatalf("报错时不应改动文件，实际 %q", got)
	}
}

// TestRestoreInstalledFilesCorruptRuntime .runtime 损坏时直接报错，不猜测清单
func TestRestoreInstalledFilesCorruptRuntime(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_corrupt"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtimePath(uid), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreInstalledFiles(uid, nil, NewSnapshot(), nil); err == nil {
		t.Fatal(".runtime 损坏时应返回错误")
	}
}

// TestRestoreInstalledFilesCorruptOriginals 原件 zip 损坏时必须报错：
// 若当作空表继续，Origin 非空的文件会被静默跳过或被误删
func TestRestoreInstalledFilesCorruptOriginals(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_badzip"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(BackupsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(originalsPath(uid), []byte("not a zip"), 0o644); err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{Files: []RuntimeEntry{
		{Path: "internal/handler/demo_badzip.go", MD5: "m", Origin: "o"},
	}}
	if err := SaveRuntime(uid, rt); err != nil {
		t.Fatal(err)
	}
	_, err := RestoreInstalledFiles(uid, nil, NewSnapshot(), nil)
	if err == nil || !strings.Contains(err.Error(), "原件备份") {
		t.Fatalf("原件 zip 损坏时应报错，实际 %v", err)
	}
}

// TestRestoreProtectedFiles 有项目原件的受保护文件还原为原件；没有原件的
// （插件带来的运行期数据）必须原样保留——既不能删，也不能换成包内版本
func TestRestoreProtectedFiles(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_protected"
	const overwritten = "web/src/components/shared.vue"
	const added = "web/src/components/added.vue"
	const other = "internal/handler/demo_protected/only.go"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	// 磁盘上此时都是插件版本
	for _, rel := range []string{overwritten, added, other} {
		copyHostWrite(t, rel, "plugin:"+rel)
	}
	// 只有被覆盖的那个有原件
	if err := saveOriginals(uid, map[string][]byte{overwritten: []byte("original")}); err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{Files: []RuntimeEntry{
		{Path: overwritten, MD5: md5Hex([]byte("plugin:" + overwritten)), Origin: md5Hex([]byte("original"))},
		{Path: added, MD5: md5Hex([]byte("plugin:" + added))},
		{Path: other, MD5: md5Hex([]byte("plugin:" + other))},
	}}
	if err := SaveRuntime(uid, rt); err != nil {
		t.Fatal(err)
	}

	restored, err := RestoreProtectedFiles(uid, []string{overwritten, added}, nil)
	if err != nil {
		t.Fatalf("RestoreProtectedFiles: %v", err)
	}
	if len(restored) != 1 || restored[0] != overwritten {
		t.Fatalf("只应还原覆盖过项目原件的那个，实际 %v", restored)
	}
	if got := copyHostRead(t, overwritten); got != "original" {
		t.Fatalf("被覆盖的系统文件应还原为项目原件，实际 %q", got)
	}
	if got := copyHostRead(t, added); got != "plugin:"+added {
		t.Fatalf("插件带来的运行期文件必须原样保留（不能删也不能换），实际 %q", got)
	}
	if got := copyHostRead(t, other); got != "plugin:"+other {
		t.Fatalf("非受保护文件不应被触碰，实际 %q", got)
	}
}

// TestRestoreProtectedFilesKeepsRecoverable snap 必须捕获插件版本，
// 否则禁用失败回滚后受保护文件会停在项目原件上而不是恢复操作前的状态
func TestRestoreProtectedFilesKeepsRecoverable(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_protected_snap"
	const rel = "web/src/components/shared.vue"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	copyHostWrite(t, rel, "plugin:"+rel)
	if err := saveOriginals(uid, map[string][]byte{rel: []byte("original")}); err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{Files: []RuntimeEntry{
		{Path: rel, MD5: md5Hex([]byte("plugin:" + rel)), Origin: md5Hex([]byte("original"))},
	}}
	if err := SaveRuntime(uid, rt); err != nil {
		t.Fatal(err)
	}

	snap := NewSnapshot()
	if _, err := RestoreProtectedFiles(uid, []string{rel}, snap); err != nil {
		t.Fatal(err)
	}
	if got := copyHostRead(t, rel); got != "original" {
		t.Fatalf("应还原为原件，实际 %q", got)
	}
	if err := snap.Restore(); err != nil {
		t.Fatalf("快照回滚失败: %v", err)
	}
	if got := copyHostRead(t, rel); got != "plugin:"+rel {
		t.Fatalf("回滚后应恢复插件版本，实际 %q", got)
	}
}

// TestDetectConflictsListsProtected 受保护文件即使内容等于上一版插件落位内容，
// 也必须列进冲突清单交给用户决定（默认 cover）；普通文件保持豁免
func TestDetectConflictsListsProtected(t *testing.T) {
	t.Chdir(t.TempDir())
	const rel = "web/src/components/shared.vue"

	setup := func(uid string, withConfig bool) {
		t.Helper()
		if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
			t.Fatal(err)
		}
		// 插件包内是新内容
		copyHostWrite(t, filepath.Join(PluginDir(uid), filepath.FromSlash(rel)), "new")
		// 项目里是上一版插件内容，与 .runtime 记录一致
		copyHostWrite(t, rel, "old")
		rt := &Runtime{Files: []RuntimeEntry{{Path: rel, MD5: md5Hex([]byte("old"))}}}
		if err := SaveRuntime(uid, rt); err != nil {
			t.Fatal(err)
		}
		if withConfig {
			cfgData := "protected_files:\n  - " + rel + "\n"
			if err := os.WriteFile(filepath.Join(PluginDir(uid), ConfigFileName), []byte(cfgData), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	// 普通文件：目标内容 = 上一版插件内容 -> 豁免，不打扰用户
	setup("demo_plain", false)
	conflicts, err := DetectConflicts("demo_plain")
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("普通文件应被豁免，实际 %+v", conflicts)
	}

	// protected 文件：同一份内容也要列出来，由用户决定覆盖或保留
	setup("demo_protected_conflict", true)
	conflicts, err = DetectConflicts("demo_protected_conflict")
	if err != nil {
		t.Fatal(err)
	}
	if len(conflicts) != 1 || conflicts[0].NewFile != rel {
		t.Fatalf("protected 文件必须出现在冲突清单里，实际 %+v", conflicts)
	}
}
