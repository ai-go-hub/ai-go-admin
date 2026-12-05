package plugin

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSplitGoDep 验证 "module@version" 拆分
func TestSplitGoDep(t *testing.T) {
	cases := []struct {
		in       string
		mod, ver string
	}{
		{"github.com/redis/go-redis/v9@v9.7.3", "github.com/redis/go-redis/v9", "v9.7.3"},
		{"github.com/gin-gonic/gin", "github.com/gin-gonic/gin", ""},
		{"", "", ""},
	}
	for _, c := range cases {
		mod, ver := SplitGoDep(c.in)
		if mod != c.mod || ver != c.ver {
			t.Errorf("SplitGoDep(%q) = (%q, %q), want (%q, %q)", c.in, mod, ver, c.mod, c.ver)
		}
	}
}

// TestGoModRequires 验证 go.mod 的 require 块 / 单行写法解析
func TestGoModRequires(t *testing.T) {
	dir := t.TempDir()
	content := `module example.com/demo

go 1.24

require (
	github.com/gin-gonic/gin v1.10.0
	golang.org/x/crypto v0.31.0 // indirect
)

require github.com/spf13/cast v1.7.0
`
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	got, err := GoModRequires()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"github.com/gin-gonic/gin": "v1.10.0",
		"golang.org/x/crypto":      "v0.31.0",
		"github.com/spf13/cast":    "v1.7.0",
	}
	for mod, ver := range want {
		if got[mod] != ver {
			t.Errorf("require[%s] = %q, want %q", mod, got[mod], ver)
		}
	}
	if len(got) != len(want) {
		t.Errorf("require 条目数 = %d, want %d (%v)", len(got), len(want), got)
	}
}

// TestDetectDepConflictsGo 验证 Go 依赖只报「插件锁定版本且与项目不同」的条目
func TestDetectDepConflictsGo(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(`module example.com/demo

go 1.24

require (
	github.com/gin-gonic/gin v1.10.0
)
`), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	cfg := &Config{GoDependencies: []string{
		"github.com/gin-gonic/gin@v1.9.0",  // 版本不同 → 冲突
		"github.com/spf13/cast@v1.7.0",     // 项目没有 → 不算冲突（go get 安装）
		"github.com/redis/go-redis/v9",     // 未锁定版本 → 不算冲突
		"github.com/gin-gonic/gin@v1.10.0", // 与项目一致 → 不算冲突
	}}
	got, err := DetectDepConflicts(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 {
		t.Fatalf("冲突条目 = %d, want 1 (%+v)", len(got), got)
	}
	if got[0].Type != "go" || got[0].Module != "github.com/gin-gonic/gin" || got[0].ProjectVersion != "v1.10.0" || got[0].PluginVersion != "v1.9.0" {
		t.Errorf("冲突内容错误: %+v", got[0])
	}
}

// TestDetectDepConflictsWeb 验证前端依赖（运行 / 开发）同样参与冲突检测，并带上类型标识
func TestDetectDepConflictsWeb(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "web"), 0o755); err != nil {
		t.Fatal(err)
	}
	pkg := `{"dependencies":{"lodash-es":"^4.17.0","dayjs":"1.11.0"},"devDependencies":{"vite":"5.0.0"}}`
	if err := os.WriteFile(filepath.Join(dir, "web", "package.json"), []byte(pkg), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/demo\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)

	cfg := &Config{
		WebDependencies: map[string]string{
			"lodash-es": "4.18.1", // 版本不同 → 冲突
			"dayjs":     "1.11.0", // 一致 → 不报
			"echarts":   "6.0.0",  // 项目没有 → 不报（pnpm 安装）
			"nanoid":    "",       // 未锁版本 → 不报
		},
		WebDevDependencies: map[string]string{
			"vite": "4.0.0", // 开发依赖版本不同 → 冲突
		},
	}
	got, err := DetectDepConflicts(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 {
		t.Fatalf("冲突条目 = %d, want 2 (%+v)", len(got), got)
	}
	byName := map[string]DepConflict{}
	for _, c := range got {
		byName[c.Module] = c
	}
	if c, ok := byName["lodash-es"]; !ok || c.Type != "web" || c.ProjectVersion != "^4.17.0" || c.PluginVersion != "4.18.1" {
		t.Errorf("前端依赖冲突内容错误: %+v", c)
	}
	if c, ok := byName["vite"]; !ok || c.Type != "web_dev" {
		t.Errorf("前端开发依赖冲突内容错误: %+v", c)
	}
}

// TestDetectModified 验证 .runtime 记录与磁盘内容不一致时能被识别
func TestDetectModified(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	// 项目文件直接放在临时目录下，ResolvePath 对非 web/ 前缀返回项目相对路径
	if err := os.WriteFile("plugin_file.go", []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("deleted.go", []byte("gone"), 0o644); err != nil {
		t.Fatal(err)
	}
	sum, _, err := FileMD5("plugin_file.go")
	if err != nil {
		t.Fatal(err)
	}
	if err := EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	uid := "modified_test_uid"
	if err := os.MkdirAll(PluginDir(uid), 0o755); err != nil {
		t.Fatal(err)
	}
	rt := &Runtime{UID: uid, Files: []RuntimeEntry{
		{Path: "plugin_file.go", MD5: sum},
		{Path: "deleted.go", MD5: "deadbeef"},
		{Path: "never_existed.go", MD5: "deadbeef"},
	}}
	if err := SaveRuntime(uid, rt); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(PluginDir(uid)) })

	// 修改 plugin_file.go 的内容，删除 deleted.go
	if err := os.WriteFile("plugin_file.go", []byte("v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove("deleted.go"); err != nil {
		t.Fatal(err)
	}

	got, err := DetectModified(uid)
	if err != nil {
		t.Fatal(err)
	}
	paths := make(map[string]ModifiedFile, len(got))
	for _, f := range got {
		paths[f.Path] = f
	}
	if f, ok := paths["plugin_file.go"]; !ok || !f.Exists {
		t.Errorf("应识别出被改动且仍存在的 plugin_file.go: %+v", got)
	}
	if f, ok := paths["deleted.go"]; !ok || f.Exists {
		t.Errorf("应识别出被删除的 deleted.go: %+v", got)
	}
	// .runtime 记录存在但磁盘缺失：视为用户删除，同样要告诉用户（Origin 非空时禁用会把项目原件写回）
	if f, ok := paths["never_existed.go"]; !ok || f.Exists {
		t.Errorf("记录中存在但磁盘缺失的文件应标记为已删除: %+v", got)
	}
}
