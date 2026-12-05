package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestHookFile 钩子实现文件固定在 internal/plugin/{uid}.go
func TestHookFile(t *testing.T) {
	t.Chdir(t.TempDir())

	if got, want := filepath.ToSlash(HookFile("demo_shop")), "internal/plugin/demo_shop.go"; got != want {
		t.Fatalf("HookFile = %q, want %q", got, want)
	}
	if HookFileExists("demo_shop") {
		t.Fatal("文件不存在时 HookFileExists 应为 false")
	}
	writeRelFile(t, HookFile("demo_shop"), "package plugin\n")
	if !HookFileExists("demo_shop") {
		t.Fatal("文件存在时 HookFileExists 应为 true")
	}
}

// TestValidateUIDReservesPlugin stub 文件名为 plugin.go，uid=plugin 会覆盖它
func TestValidateUIDReservesPlugin(t *testing.T) {
	if err := ValidateUID("plugin"); err == nil {
		t.Fatal("uid=plugin 与钩子包 stub 文件同名，应被拒绝")
	}
	// 旧实现的保留字 hookimport 已无意义，不应再限制
	if err := ValidateUID("hookimport"); err != nil {
		t.Fatalf("hookimport 不再是保留目录，不应被拒绝: %v", err)
	}
}

// TestPackageFilesHookAllowlist 钩子包只接受该插件自己的 {uid}.go
func TestPackageFilesHookAllowlist(t *testing.T) {
	t.Chdir(t.TempDir())

	const uid = "demo_shop"
	writeRelFile(t, "plugin/"+uid+"/internal/plugin/"+uid+".go", "package plugin\n")              // 自己的钩子
	writeRelFile(t, "plugin/"+uid+"/internal/plugin/plugin.go", "package plugin\n")               // stub
	writeRelFile(t, "plugin/"+uid+"/internal/plugin/other_plugin.go", "package plugin\n")         // 别人的钩子
	writeRelFile(t, "plugin/"+uid+"/internal/plugin/"+uid+"_extra.go", "package plugin\n")        // 多文件也不允许
	writeRelFile(t, "plugin/"+uid+"/internal/router/admin/"+uid+"/route.go", "package "+uid+"\n") // 普通文件

	files, err := PackageFiles(uid)
	if err != nil {
		t.Fatal(err)
	}
	rels := make([]string, 0, len(files))
	for _, f := range files {
		rels = append(rels, f.Rel)
	}

	want := []string{
		"internal/plugin/" + uid + ".go",
		"internal/router/admin/" + uid + "/route.go",
	}
	if !slices.Equal(rels, want) {
		t.Fatalf("PackageFiles = %v, want %v", rels, want)
	}
}

// TestHookDependencyDirs 禁用前算出钩子 import 的插件包目录（含传递依赖，不含宿主与标准库）
func TestHookDependencyDirs(t *testing.T) {
	t.Chdir(t.TempDir())

	const uid = "demo_shop"
	writeRelFile(t, "go.mod", "module example.com/demo\n\ngo 1.25\n")
	// 钩子直接 import service，service 再 import model：闭包必须把 model 也带出来
	hookSrc := "package plugin\n\nimport _ \"example.com/demo/internal/service/" + uid + "\"\n"
	svcSrc := "package svc\n\nimport _ \"example.com/demo/internal/model/" + uid + "\"\n"
	modelSrc := "package model\n\nimport \"context\"\n"
	writeRelFile(t, "plugin/"+uid+"/internal/plugin/"+uid+".go", hookSrc)
	writeRelFile(t, "plugin/"+uid+"/internal/service/"+uid+"/service.go", svcSrc)
	writeRelFile(t, "plugin/"+uid+"/internal/model/"+uid+"/model.go", modelSrc)
	// 归档里另有一个钩子不依赖的包，不应被留下
	writeRelFile(t, "plugin/"+uid+"/internal/handler/"+uid+"/handler.go", "package h\n")
	// 禁用时文件还在项目树里，闭包解析读的是落位后的内容
	writeRelFile(t, "internal/plugin/"+uid+".go", hookSrc)
	writeRelFile(t, "internal/service/"+uid+"/service.go", svcSrc)
	writeRelFile(t, "internal/model/"+uid+"/model.go", modelSrc)

	dirs, err := HookDependencyDirs(uid)
	if err != nil {
		t.Fatalf("HookDependencyDirs: %v", err)
	}
	want := []string{
		"internal/model/" + uid,
		"internal/plugin",
		"internal/service/" + uid,
	}
	if !slices.Equal(dirs, want) {
		t.Fatalf("HookDependencyDirs = %v, want %v", dirs, want)
	}

	// 钩子只 import 宿主侧代码：只留钩子所在目录
	writeRelFile(t, "internal/plugin/"+uid+".go", "package plugin\n\nimport \"context\"\n")
	dirs, err = HookDependencyDirs(uid)
	if err != nil {
		t.Fatalf("HookDependencyDirs: %v", err)
	}
	if !slices.Equal(dirs, []string{"internal/plugin"}) {
		t.Fatalf("只依赖宿主代码时应只留钩子目录，实际 %v", dirs)
	}

	// 没有钩子实现文件的插件：不额外保留任何目录（钩子文件本身由 RetainedOnDisable 兜住）
	const bare = "demo_bare"
	writeRelFile(t, "plugin/"+bare+"/internal/handler/"+bare+"/handler.go", "package h\n")
	dirs, err = HookDependencyDirs(bare)
	if err != nil {
		t.Fatalf("HookDependencyDirs: %v", err)
	}
	if len(dirs) != 0 {
		t.Fatalf("没有钩子实现时不应保留目录，实际 %v", dirs)
	}
}

// TestHookFileApplyAndRestore 钩子文件按普通文件落位，卸载时被删除且不动 stub
func TestHookFileApplyAndRestore(t *testing.T) {
	t.Chdir(t.TempDir())

	const uid = "demo_shop"
	hookRel := "internal/plugin/" + uid + ".go"
	writeRelFile(t, "plugin/"+uid+"/"+hookRel, "package plugin\n\nfunc init() {}\n")
	// 模拟已经在项目里的 stub，验证卸载不会连带把它删掉
	writeRelFile(t, "internal/plugin/plugin.go", "package plugin\n")

	snap := NewSnapshot()
	written, err := ApplyFiles(uid, nil, snap, false)
	if err != nil {
		t.Fatalf("ApplyFiles: %v", err)
	}
	if len(written) != 1 || written[0].Path != hookRel {
		t.Fatalf("应落位钩子文件，实际 %+v", written)
	}
	if written[0].Origin != "" {
		t.Fatalf("新文件 Origin 应为空，实际 %q", written[0].Origin)
	}
	if !HookFileExists(uid) {
		t.Fatal("安装后钩子文件应存在于 internal/plugin/")
	}
	data, err := os.ReadFile(HookFile(uid))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "func init()") {
		t.Fatalf("落位内容不正确: %q", data)
	}

	if err := SaveRuntime(uid, &Runtime{Version: "v1.0.0", Files: written}); err != nil {
		t.Fatal(err)
	}
	if _, err := RestoreInstalledFiles(uid, nil, snap, nil); err != nil {
		t.Fatalf("RestoreInstalledFiles: %v", err)
	}
	if HookFileExists(uid) {
		t.Fatal("卸载后钩子文件应被删除")
	}
	if !relExists("internal/plugin/plugin.go") {
		t.Fatal("stub 不应被连带删除")
	}
}

// TestSafeCallHookRecoversPanic 钩子 panic 必须转成 HookPanicError（供禁用/卸载流程识别并跳过），
// 钩子正常返回的 error 不能被误判成 panic
func TestSafeCallHookRecoversPanic(t *testing.T) {
	err := safeCallHook(func() error { panic("boom") })
	if err == nil || !IsHookPanic(err) {
		t.Fatalf("panic 应转为 HookPanicError，实际 %v", err)
	}
	if !strings.Contains(err.Error(), "boom") {
		t.Fatalf("错误应包含 panic 信息，实际 %q", err.Error())
	}

	bizErr := errors.New("业务拒绝")
	err = safeCallHook(func() error { return bizErr })
	if err != bizErr {
		t.Fatalf("正常错误应原样返回，实际 %v", err)
	}
	if IsHookPanic(err) {
		t.Fatal("业务错误不应被识别为 panic")
	}

	if err := safeCallHook(func() error { return nil }); err != nil {
		t.Fatalf("无错误应返回 nil，实际 %v", err)
	}
}
