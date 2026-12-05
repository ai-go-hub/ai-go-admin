package plugin

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// readPackageListForTest 读取归档 .package 清单，校验合法 JSON。
func readPackageListForTest(t *testing.T, uid string) []string {
	t.Helper()
	rels, err := readPackageList(PluginDir(uid))
	if err != nil {
		t.Fatalf("读取 .package 失败: %v", err)
	}
	return rels
}

// TestArchiveInstalledFilesPureDisableReenable 纯净安装下：
// 未修改文件回写归档、用户修改版本按修改后内容回写、用户删除文件清理归档源与清单；
// 禁用移除项目文件后重新启用能恢复正确的文件集合。
func TestArchiveInstalledFilesPureDisableReenable(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_pure_cycle"
	const relA = "internal/handler/demo_pure_cycle/a.go"
	const relB = "internal/handler/demo_pure_cycle/b.go"
	const relDel = "web/src/views/admin/demo_pure_cycle/index.vue"

	copyPkg(t, uid, map[string]string{
		relA:   "plugin a",
		relB:   "plugin b",
		relDel: "<template/>\n",
	})
	written, err := ApplyFiles(uid, nil, NewSnapshot(), true)
	if err != nil {
		t.Fatalf("ApplyFiles(初次纯净安装): %v", err)
	}
	if err := SaveRuntime(uid, &Runtime{Files: written}); err != nil {
		t.Fatalf("SaveRuntime: %v", err)
	}

	// 用户修改 relA，删除 relDel。
	copyHostWrite(t, relA, "user a v2")
	if err := os.Remove(filepath.FromSlash(relDel)); err != nil {
		t.Fatal(err)
	}

	snap := NewSnapshot()
	archived, removed, err := ArchiveInstalledFiles(uid, true, snap)
	if err != nil {
		t.Fatalf("ArchiveInstalledFiles: %v", err)
	}
	if archived != 2 || removed != 0 {
		t.Fatalf("应回写 2 个文件、归档中本来无删除项，实际 archived=%d removed=%d", archived, removed)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(uid), filepath.FromSlash(relA))); got != "user a v2" {
		t.Fatalf("归档应保留用户修改后的内容，实际 %q", got)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(uid), filepath.FromSlash(relB))); got != "plugin b" {
		t.Fatalf("归档应恢复未修改文件，实际 %q", got)
	}
	rels := readPackageListForTest(t, uid)
	for _, rel := range rels {
		if rel == relDel {
			t.Fatalf("用户删除的 %s 不应继续留在 .package 中: %v", relDel, rels)
		}
	}
	if len(rels) != 2 {
		t.Fatalf(".package 应保留 2 个未删除文件，实际 %v", rels)
	}

	// 模拟禁用后续步骤：移除项目文件、重写 .runtime。
	kept, err := RestoreInstalledFiles(uid, nil, snap, nil)
	if err != nil {
		t.Fatalf("RestoreInstalledFiles: %v", err)
	}
	if err := SaveRuntime(uid, &Runtime{Files: kept}); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{relA, relB, relDel} {
		if exists, _, _ := StatMD5(rel); exists {
			t.Fatalf("禁用后 %s 应从项目移除", rel)
		}
	}

	// 重新启用：删除文件不恢复，修改文件按修改后版本恢复。
	conflicts, err := DetectConflicts(uid)
	if err != nil {
		t.Fatalf("DetectConflicts: %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("重新启用不应再有冲突: %+v", conflicts)
	}
	reenabled, err := ApplyFiles(uid, nil, NewSnapshot(), true)
	if err != nil {
		t.Fatalf("ApplyFiles(重新启用): %v", err)
	}
	if len(reenabled) != 2 {
		t.Fatalf("重新启用应落位 2 个文件，实际 %+v", reenabled)
	}
	if got := copyHostRead(t, relA); got != "user a v2" {
		t.Fatalf("重新启用应恢复用户修改后的版本，实际 %q", got)
	}
	if got := copyHostRead(t, relB); got != "plugin b" {
		t.Fatalf("重新启用应恢复未修改文件，实际 %q", got)
	}
	if exists, _, _ := StatMD5(relDel); exists {
		t.Fatalf("用户删除的文件 %s 不应被重新启用恢复", relDel)
	}
}

// TestArchiveInstalledFilesDeletionAndRollback 删除文件对应归档源文件被移除、清单被裁剪；
// 快照回滚能恢复归档源文件与 .package 清单。
func TestArchiveInstalledFilesDeletionAndRollback(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_pure_del"
	const relA = "internal/handler/demo_pure_del/a.go"
	const relB = "internal/handler/demo_pure_del/b.go"
	copyPkg(t, uid, map[string]string{relA: "a v1", relB: "b v1"})
	copyHostWrite(t, relA, "a user")
	if err := SaveRuntime(uid, &Runtime{Files: []RuntimeEntry{
		{Path: relA, MD5: md5Hex([]byte("a v1"))},
		{Path: relB, MD5: md5Hex([]byte("b v1"))},
	}}); err != nil {
		t.Fatal(err)
	}

	snap := NewSnapshot()
	archived, removed, err := ArchiveInstalledFiles(uid, true, snap)
	if err != nil {
		t.Fatalf("ArchiveInstalledFiles: %v", err)
	}
	if archived != 1 || removed != 1 {
		t.Fatalf("应回写 1 个并移除 1 个归档副本，实际 archived=%d removed=%d", archived, removed)
	}
	if _, err := os.Stat(filepath.Join(PluginDir(uid), filepath.FromSlash(relB))); !os.IsNotExist(err) {
		t.Fatalf("已删除文件的归档副本应被移除，实际 err=%v", err)
	}
	rels := readPackageListForTest(t, uid)
	if len(rels) != 1 || rels[0] != relA {
		t.Fatalf(".package 应只剩 %s，实际 %v", relA, rels)
	}

	// 快照回滚：归档源文件与 .package 清单都应恢复。
	if err := snap.Restore(); err != nil {
		t.Fatalf("snap.Restore: %v", err)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(uid), filepath.FromSlash(relB))); got != "b v1" {
		t.Fatalf("回滚应恢复被删除的归档副本，实际 %q", got)
	}
	rels = readPackageListForTest(t, uid)
	if len(rels) != 2 {
		t.Fatalf("回滚应恢复 .package 清单，实际 %v", rels)
	}
}

// TestArchiveInstalledFilesIdempotentOrigin 项目文件已还原成宿主原件（MD5=Origin）时，
// 重试不得把宿主原件写回归档，归档中的用户修改版本必须保留。
func TestArchiveInstalledFilesIdempotentOrigin(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_pure_idem"
	const rel = "internal/handler/demo_pure_idem/a.go"
	const origin = "host original"
	const userModified = "user modified"
	copyPkg(t, uid, map[string]string{rel: userModified})
	copyHostWrite(t, rel, origin)
	if err := SaveRuntime(uid, &Runtime{Files: []RuntimeEntry{
		{Path: rel, MD5: md5Hex([]byte("plugin v1")), Origin: md5Hex([]byte(origin))},
	}}); err != nil {
		t.Fatal(err)
	}

	archived, removed, err := ArchiveInstalledFiles(uid, true, NewSnapshot())
	if err != nil {
		t.Fatalf("ArchiveInstalledFiles: %v", err)
	}
	if archived != 0 || removed != 0 {
		t.Fatalf("已还原为 Origin 的文件应跳过，实际 archived=%d removed=%d", archived, removed)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(uid), filepath.FromSlash(rel))); got != userModified {
		t.Fatalf("归档不应被宿主原件覆盖，实际 %q", got)
	}
}

// TestArchiveInstalledFilesRollbackOverwrite 归档原本已有内容时，回写失败回滚需恢复原内容。
func TestArchiveInstalledFilesRollbackOverwrite(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_pure_rollback"
	const rel = "internal/handler/demo_pure_rollback/a.go"
	copyPkg(t, uid, map[string]string{rel: "old archive"})
	copyHostWrite(t, rel, "new user content")
	if err := SaveRuntime(uid, &Runtime{Files: []RuntimeEntry{
		{Path: rel, MD5: md5Hex([]byte("old archive"))},
	}}); err != nil {
		t.Fatal(err)
	}

	snap := NewSnapshot()
	if _, _, err := ArchiveInstalledFiles(uid, true, snap); err != nil {
		t.Fatalf("ArchiveInstalledFiles: %v", err)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(uid), filepath.FromSlash(rel))); got != "new user content" {
		t.Fatalf("回写后应为用户内容，实际 %q", got)
	}
	if err := snap.Restore(); err != nil {
		t.Fatalf("snap.Restore: %v", err)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(uid), filepath.FromSlash(rel))); got != "old archive" {
		t.Fatalf("回滚后应恢复归档原内容，实际 %q", got)
	}
}

// TestArchiveInstalledFilesCopyModeUnchanged 复制模式（move=false）归档源文件齐全时不改动归档。
func TestArchiveInstalledFilesCopyModeUnchanged(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_copy_keep"
	const rel = "internal/handler/demo_copy_keep/a.go"
	copyPkg(t, uid, map[string]string{rel: "archive v1"})
	copyHostWrite(t, rel, "user modified")
	if err := SaveRuntime(uid, &Runtime{Files: []RuntimeEntry{
		{Path: rel, MD5: md5Hex([]byte("archive v1"))},
	}}); err != nil {
		t.Fatal(err)
	}

	archived, removed, err := ArchiveInstalledFiles(uid, false, NewSnapshot())
	if err != nil {
		t.Fatalf("ArchiveInstalledFiles: %v", err)
	}
	if archived != 0 || removed != 0 {
		t.Fatalf("复制模式不应改动归档，实际 archived=%d removed=%d", archived, removed)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(uid), filepath.FromSlash(rel))); got != "archive v1" {
		t.Fatalf("复制模式归档应保持原样，实际 %q", got)
	}
}

// TestArchiveInstalledFilesBackfillWhenSourceMissing 复制模式下归档源文件缺失时（如纯净安装后切换配置），
// 仍应回填归档，避免禁用后业务文件丢失。
func TestArchiveInstalledFilesBackfillWhenSourceMissing(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_copy_backfill"
	const relA = "internal/handler/demo_copy_backfill/a.go"
	const relB = "internal/handler/demo_copy_backfill/b.go"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	// 只保留清单和 relB 的归档源文件，模拟 relA 已被纯净安装移走。
	if err := os.WriteFile(filepath.Join(PluginDir(uid), PackageListName), []byte(`["`+relA+`","`+relB+`"]`), 0o644); err != nil {
		t.Fatal(err)
	}
	copyPkgFile(t, uid, relB, "archive b")
	copyHostWrite(t, relA, "project a")
	copyHostWrite(t, relB, "project b")
	if err := SaveRuntime(uid, &Runtime{Files: []RuntimeEntry{
		{Path: relA, MD5: md5Hex([]byte("project a"))},
		{Path: relB, MD5: md5Hex([]byte("archive b"))},
	}}); err != nil {
		t.Fatal(err)
	}

	archived, removed, err := ArchiveInstalledFiles(uid, false, NewSnapshot())
	if err != nil {
		t.Fatalf("ArchiveInstalledFiles: %v", err)
	}
	if archived != 2 || removed != 0 {
		t.Fatalf("源文件缺失时应回填全部文件，实际 archived=%d removed=%d", archived, removed)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(uid), filepath.FromSlash(relA))); got != "project a" {
		t.Fatalf("缺失归档源应回填，实际 %q", got)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(uid), filepath.FromSlash(relB))); got != "project b" {
		t.Fatalf("同步模式下应回写当前项目内容，实际 %q", got)
	}
}

// TestApplyFilesMoveDeletesArchiveSourceWhenIdentical 纯净安装重新启用时，项目里已存在且内容一致的文件
// （钩子实现、迁移 SQL、钩子依赖包等禁用后保留下来的文件）应删除归档源文件并清理空目录；
// 删除前纳入快照，启用失败回滚时归档源文件能恢复；复制模式则保留归档源文件。
func TestApplyFilesMoveDeletesArchiveSourceWhenIdentical(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_move_same"
	files := map[string]string{
		"internal/plugin/demo_move_same.go":                       "package plugin\n",
		"internal/service/demo_move_same/service.go":              "package service\n",
		"cmd/migrate/migration/demo_move_same/000001_init.up.sql": "-- init\n",
	}
	copyPkg(t, uid, files)
	for rel, content := range files {
		copyHostWrite(t, rel, content)
	}

	snap := NewSnapshot()
	written, err := ApplyFiles(uid, nil, snap, true)
	if err != nil {
		t.Fatalf("ApplyFiles(重新启用): %v", err)
	}
	if len(written) != len(files) {
		t.Fatalf("应登记 %d 个文件，实际 %+v", len(files), written)
	}
	for rel, content := range files {
		if got := copyHostRead(t, rel); got != content {
			t.Fatalf("项目文件 %s 应保持原内容，实际 %q", rel, got)
		}
		archiveFile := filepath.Join(PluginDir(uid), filepath.FromSlash(rel))
		if _, err := os.Stat(archiveFile); !os.IsNotExist(err) {
			t.Fatalf("纯净模式启用后归档源文件 %s 应被删除，实际 err=%v", rel, err)
		}
	}

	// 启用失败回滚：快照应恢复被删除的归档源文件，项目文件仍在。
	if err := snap.Restore(); err != nil {
		t.Fatalf("snap.Restore: %v", err)
	}
	for rel, content := range files {
		archiveFile := filepath.Join(PluginDir(uid), filepath.FromSlash(rel))
		if got := copyHostRead(t, archiveFile); got != content {
			t.Fatalf("回滚后归档源文件 %s 应恢复原内容，实际 %q", rel, got)
		}
		if got := copyHostRead(t, rel); got != content {
			t.Fatalf("回滚后项目文件 %s 应保持原内容，实际 %q", rel, got)
		}
	}

	// 复制模式：项目内已有同内容文件时仍保留归档源文件。
	const copyUID = "demo_copy_same"
	copyRel := "internal/plugin/demo_copy_same.go"
	copyPkg(t, copyUID, map[string]string{copyRel: "package plugin\n"})
	copyHostWrite(t, copyRel, "package plugin\n")
	if _, err := ApplyFiles(copyUID, nil, NewSnapshot(), false); err != nil {
		t.Fatalf("ApplyFiles(复制模式): %v", err)
	}
	if got := copyHostRead(t, filepath.Join(PluginDir(copyUID), filepath.FromSlash(copyRel))); got != "package plugin\n" {
		t.Fatalf("复制模式归档源文件应保留，实际 %q", got)
	}
}

// TestPureReenableArchiveCleanupAndHookDeps 纯净安装完整周期：首次安装归档不保留业务文件；
// 禁用回写归档并保留钩子实现、钩子依赖包与迁移 SQL；重新启用后归档再次只剩元数据；
// 归档源文件已被删除的情况下，后续禁用前的钩子依赖分析仍能基于 .runtime 找到依赖包。
func TestPureReenableArchiveCleanupAndHookDeps(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_pure_hook_cycle"
	writeRelFile(t, "go.mod", "module example.com/demo\n\ngo 1.25\n")

	hookRel := "internal/plugin/" + uid + ".go"
	svcRel := "internal/service/" + uid + "/service.go"
	modelRel := "internal/model/" + uid + "/model.go"
	handlerRel := "internal/handler/" + uid + "/handler.go"
	migrationRel := "cmd/migrate/migration/" + uid + "/000001_init.up.sql"
	hookSrc := "package plugin\n\nimport _ \"example.com/demo/internal/service/" + uid + "\"\n"
	svcSrc := "package service\n\nimport _ \"example.com/demo/internal/model/" + uid + "\"\n"
	modelSrc := "package model\n\nimport \"context\"\n"
	handlerSrc := "package handler\n"
	migrationSrc := "-- init\n"
	copyPkg(t, uid, map[string]string{
		hookRel:      hookSrc,
		svcRel:       svcSrc,
		modelRel:     modelSrc,
		handlerRel:   handlerSrc,
		migrationRel: migrationSrc,
	})
	allRels := []string{hookRel, svcRel, modelRel, handlerRel, migrationRel}
	assertArchiveSources := func(t *testing.T, want bool) {
		t.Helper()
		for _, rel := range allRels {
			_, err := os.Stat(filepath.Join(PluginDir(uid), filepath.FromSlash(rel)))
			if want && err != nil {
				t.Fatalf("归档源文件 %s 应存在: %v", rel, err)
			}
			if !want && !os.IsNotExist(err) {
				t.Fatalf("归档源文件 %s 应不存在，实际 err=%v", rel, err)
			}
		}
	}

	// 首次纯模式安装：业务文件全部移入项目，归档无副本。
	written, err := ApplyFiles(uid, nil, NewSnapshot(), true)
	if err != nil {
		t.Fatalf("ApplyFiles(首次安装): %v", err)
	}
	if err := SaveRuntime(uid, &Runtime{Files: written}); err != nil {
		t.Fatal(err)
	}
	assertArchiveSources(t, false)

	// 禁用：回写归档，钩子实现、依赖包、迁移 SQL 留在项目，普通业务文件移除。
	disableSnap := NewSnapshot()
	if _, _, err := ArchiveInstalledFiles(uid, true, disableSnap); err != nil {
		t.Fatalf("ArchiveInstalledFiles: %v", err)
	}
	assertArchiveSources(t, true)
	hookDirs, err := HookDependencyDirs(uid)
	if err != nil {
		t.Fatalf("HookDependencyDirs(禁用前): %v", err)
	}
	wantHookDirs := []string{
		"internal/model/" + uid,
		"internal/plugin",
		"internal/service/" + uid,
	}
	if !slices.Equal(hookDirs, wantHookDirs) {
		t.Fatalf("HookDependencyDirs = %v, want %v", hookDirs, wantHookDirs)
	}
	kept, err := RestoreInstalledFiles(uid, nil, disableSnap, RetainedOnDisable(uid, hookDirs))
	if err != nil {
		t.Fatalf("RestoreInstalledFiles: %v", err)
	}
	if err := SaveRuntime(uid, &Runtime{Files: kept}); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{hookRel, svcRel, modelRel, migrationRel} {
		if exists, _, _ := StatMD5(rel); !exists {
			t.Fatalf("禁用后 %s 应保留在项目树", rel)
		}
	}
	if exists, _, _ := StatMD5(handlerRel); exists {
		t.Fatalf("禁用后普通业务文件 %s 应被移除", handlerRel)
	}

	// 重新启用：项目里已保留的钩子实现、依赖包、迁移 SQL 无需再落位，归档源文件应删除。
	conflicts, err := DetectConflicts(uid)
	if err != nil {
		t.Fatalf("DetectConflicts: %v", err)
	}
	if len(conflicts) != 0 {
		t.Fatalf("重新启用不应有冲突: %+v", conflicts)
	}
	reenabled, err := ApplyFiles(uid, nil, NewSnapshot(), true)
	if err != nil {
		t.Fatalf("ApplyFiles(重新启用): %v", err)
	}
	if len(reenabled) != len(allRels) {
		t.Fatalf("重新启用应登记 %d 个文件，实际 %+v", len(allRels), reenabled)
	}
	if err := SaveRuntime(uid, &Runtime{Files: reenabled}); err != nil {
		t.Fatal(err)
	}
	assertArchiveSources(t, false)
	for _, rel := range allRels {
		if exists, _, _ := StatMD5(rel); !exists {
			t.Fatalf("重新启用后 %s 应位于项目树", rel)
		}
	}

	// 归档源文件已被清除后，下次禁用前仍能基于 .runtime 正确算出钩子依赖目录。
	hookDirs, err = HookDependencyDirs(uid)
	if err != nil {
		t.Fatalf("HookDependencyDirs(再次禁用): %v", err)
	}
	if !slices.Equal(hookDirs, wantHookDirs) {
		t.Fatalf("归档源文件删除后 HookDependencyDirs = %v, want %v", hookDirs, wantHookDirs)
	}
}

// TestArchiveInstalledFilesWebPath 前端文件按规范 web/... 路径回写归档，
// 重新启用时再经 app.web_dir 映射回项目目录。
func TestArchiveInstalledFilesWebPath(t *testing.T) {
	t.Chdir(t.TempDir())
	const uid = "demo_pure_webdir"
	const rel = "web/src/views/admin/demo_pure_webdir/index.vue"
	copyPkg(t, uid, map[string]string{rel: "v1"})
	copyHostWrite(t, rel, "user v2")
	if err := SaveRuntime(uid, &Runtime{Files: []RuntimeEntry{
		{Path: rel, MD5: md5Hex([]byte("v1"))},
	}}); err != nil {
		t.Fatal(err)
	}

	if _, _, err := ArchiveInstalledFiles(uid, true, NewSnapshot()); err != nil {
		t.Fatalf("ArchiveInstalledFiles: %v", err)
	}
	archiveFile := filepath.Join(PluginDir(uid), filepath.FromSlash(rel))
	if got := copyHostRead(t, archiveFile); got != "user v2" {
		t.Fatalf("web 文件应按规范 web/... 路径回写归档，实际 %q", got)
	}
}
