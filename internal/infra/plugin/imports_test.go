package plugin

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	routerreg "github.com/ai-go-hub/ai-go-admin/internal/router/registry"
)

// TestRouterImportPaths router.imports 规范化：去空白、去重、排序
func TestRouterImportPaths(t *testing.T) {
	cfg := &Config{Router: RouterConfig{Imports: []string{"  b  ", "a", "", "b", "a", " "}}}
	got := cfg.RouterImportPaths()
	want := []string{"a", "b"}
	if len(got) != len(want) {
		t.Fatalf("期望 %v，实际 %v", want, got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("期望 %v，实际 %v", want, got)
		}
	}
}

// TestStaleRouterImports 更新时只清理新版本不再声明的导入
func TestStaleRouterImports(t *testing.T) {
	got := StaleRouterImports([]string{"a", "b", "c"}, []string{"b", "c", "d"})
	if len(got) != 1 || got[0] != "a" {
		t.Fatalf("期望只清理 a，实际 %v", got)
	}
	if len(StaleRouterImports(nil, []string{"a"})) != 0 {
		t.Fatal("旧记录为空时不应有需要清理的路径")
	}
}

// TestAddRemoveRouterImport 空白导入的写入与移除走 registry 的公共方法，
// 且 router.go 始终保持 gofmt 后的形状
func TestAddRemoveRouterImport(t *testing.T) {
	dir := t.TempDir()
	writeRouterFile(t, dir)

	importPath := "example.com/plugin/demo_news"
	if err := AddRouterImports([]string{importPath}); err != nil {
		t.Fatalf("AddRouterImports: %v", err)
	}
	// 重复调用必须幂等（安装失败重试、更新时补声明都会走到这里）
	if err := AddRouterImports([]string{importPath}); err != nil {
		t.Fatalf("AddRouterImports(重复): %v", err)
	}
	content := readRouterFile(t, dir)
	if strings.Count(content, `_ "`+importPath+`"`) != 1 {
		t.Fatalf("应恰好写入一行空白导入，实际:\n%s", content)
	}

	if err := RemoveRouterImports("demo_news", []string{importPath}); err != nil {
		t.Fatalf("RemoveRouterImports: %v", err)
	}
	content = readRouterFile(t, dir)
	if strings.Contains(content, importPath) {
		t.Fatalf("移除后不应残留，实际:\n%s", content)
	}
	// 只删自己的行，宿主原有导入必须原样保留
	for _, host := range []string{`_ "example.com/host/router/admin"`, `_ "example.com/host/router/common"`} {
		if !strings.Contains(content, host) {
			t.Fatalf("宿主原有空白导入 %s 被误删:\n%s", host, content)
		}
	}
}

// TestRemoveRouterImportKeepsShared 多个插件声明同一个包时，先卸载的那个不能把入口删掉
func TestRemoveRouterImportKeepsShared(t *testing.T) {
	dir := t.TempDir()
	writeRouterFile(t, dir)
	const shared = "example.com/plugin/shared"

	writePlugin(t, "demo_a", StateInstalled, shared)
	writePlugin(t, "demo_b", StateInstalled, shared)

	if err := AddRouterImports([]string{shared}); err != nil {
		t.Fatalf("AddRouterImports: %v", err)
	}
	if err := RemoveRouterImports("demo_a", []string{shared}); err != nil {
		t.Fatalf("RemoveRouterImports(demo_a): %v", err)
	}
	if !strings.Contains(readRouterFile(t, dir), shared) {
		t.Fatal("demo_b 仍声明该包，空白导入不应被移除")
	}

	// demo_a 变为已卸载后，demo_b 卸载时才真正摘掉
	writePlugin(t, "demo_a", StateUninstalled, shared)
	if err := RemoveRouterImports("demo_b", []string{shared}); err != nil {
		t.Fatalf("RemoveRouterImports(demo_b): %v", err)
	}
	if strings.Contains(readRouterFile(t, dir), shared) {
		t.Fatal("所有插件都不再声明，空白导入应被移除")
	}
}

// writeRouterFile 在 dir 下创建最小的路由注册入口并切到该目录
func writeRouterFile(t *testing.T, dir string) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	content := "package router\n\nimport (\n\t_ \"example.com/host/router/admin\"\n\t_ \"example.com/host/router/common\"\n)\n"
	p := filepath.FromSlash(routerreg.RouterFile)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// readRouterFile 读取当前目录下的路由注册入口
func readRouterFile(t *testing.T, dir string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(routerreg.RouterFile)))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

// writePlugin 造一个只含 info.yaml / config.yaml 的插件目录（List 与 LoadConfig 的最小输入）
func writePlugin(t *testing.T, uid string, state int, importPath string) {
	t.Helper()
	dir := filepath.Join(RootDir, uid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	ini := "uid: " + uid + "\nversion: 1.0.0\nstate: " + strconv.Itoa(state) + "\n"
	if err := os.WriteFile(filepath.Join(dir, InfoFileName), []byte(ini), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg := "router:\n  imports:\n    - " + importPath + "\n"
	if err := os.WriteFile(filepath.Join(dir, ConfigFileName), []byte(cfg), 0o644); err != nil {
		t.Fatal(err)
	}
}
