package plugin

import (
	"os"
	"reflect"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

// TestWebDepArgs 验证前端依赖 map → pnpm 参数（空版本不锁定、排序稳定）
func TestWebDepArgs(t *testing.T) {
	got := WebDepArgs(map[string]string{
		"md-editor-v3": "6.4.2",
		"lodash":       "",
	})
	want := []string{"lodash", "md-editor-v3@6.4.2"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("WebDepArgs = %v, want %v", got, want)
	}
}

// TestLoadConfigWebDeps 验证 config.yaml 能解析 web_dependencies / web_dev_dependencies
func TestLoadConfigWebDeps(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte(`
go_dependencies:
  - github.com/redis/go-redis/v9@v9.7.3
web_dependencies:
  md-editor-v3: "6.4.2"
web_dev_dependencies:
  vite-plugin-mock: "2.9.6"
`), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.WebDependencies["md-editor-v3"] != "6.4.2" {
		t.Errorf("web_dependencies 解析错误: %v", cfg.WebDependencies)
	}
	if cfg.WebDevDependencies["vite-plugin-mock"] != "2.9.6" {
		t.Errorf("web_dev_dependencies 解析错误: %v", cfg.WebDevDependencies)
	}
}

// TestLoadConfigMissingFileReturnsEmpty 验证 config.yaml 缺失时按空配置处理（含前端依赖字段）
func TestLoadConfigMissingFileReturnsEmpty(t *testing.T) {
	cfg, err := LoadConfig("nonexistent_uid_for_test")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.WebDependencies) != 0 || len(cfg.WebDevDependencies) != 0 {
		t.Errorf("config.yaml 缺失应返回空配置: %+v", cfg)
	}
}

// TestWebRemoveKeepsHostDeps 宿主前端自身在用的依赖必须跳过，不能被 pnpm remove 卸掉
// （插件依赖会被写进宿主 package.json，禁用时若不区分来源就会误删 lodash-es 这类系统依赖）。
// 这里只声明被保护的包，参数集为空 -> 不会真的执行 pnpm，避免污染本机 web/ 依赖。
func TestWebRemoveKeepsHostDeps(t *testing.T) {
	var lines []string
	out, err := WebRemove(
		"nonexistent_uid_for_test",
		map[string]string{"lodash-es": "4.18.1"},
		nil,
		[]string{"lodash-es"},
		func(line string) { lines = append(lines, line) },
	)
	if err != nil {
		t.Fatalf("全部跳过时不应报错: %v", err)
	}
	if out != "" {
		t.Fatalf("全部跳过时不应执行 pnpm，实际输出 %q", out)
	}
	var kept bool
	for _, line := range lines {
		if strings.Contains(line, "lodash-es") && strings.Contains(line, "宿主") {
			kept = true
		}
	}
	if !kept {
		t.Fatalf("宿主依赖 lodash-es 应被跳过并记日志，实际日志 %v", lines)
	}
}

// TestWebRemoveSkipsMissingDeps package.json 中已不存在的依赖（安装失败被回滚、或用户手动删过）
// 不能交给 pnpm remove，否则 pnpm 以 ERR_PNPM_CANNOT_REMOVE_MISSING_DEPS 整体失败、禁用会卡死
func TestWebRemoveSkipsMissingDeps(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("web", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("web/package.json", []byte(`{"dependencies":{"lodash-es":"4.17.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var lines []string
	out, err := WebRemove("nonexistent_uid_for_test", map[string]string{"dayjs": "1.11.0"}, nil, nil, func(line string) {
		lines = append(lines, line)
	})
	if err != nil {
		t.Fatalf("依赖不存在时应跳过而不是报错: %v", err)
	}
	if out != "" {
		t.Fatalf("全部跳过时不应执行 pnpm，实际输出 %q", out)
	}
	var skipped bool
	for _, line := range lines {
		if strings.Contains(line, "dayjs") && strings.Contains(line, "不存在") {
			skipped = true
		}
	}
	if !skipped {
		t.Fatalf("应记录跳过日志，实际 %v", lines)
	}
}
