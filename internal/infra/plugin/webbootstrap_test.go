package plugin

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// repoRoot 向上查找 go.mod 定位源码树根（测试的 CWD 是包目录）
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("未找到源码树根（go.mod）")
		}
		dir = parent
	}
}

// atLineStart 判断下标 idx 之前（忽略行首缩进）是否就是行首
func atLineStart(data []byte, idx int) bool {
	for i := idx - 1; i >= 0; i-- {
		switch data[i] {
		case ' ', '\t':
			continue
		case '\n':
			return true
		default:
			return false
		}
	}
	return true
}

// TestRootMarksInHostFiles 根标记必须真实存在于宿主文件，且独占一行。
//
// 注入点是「标记字符串末尾」（at := pos + len(rootMark)），标记若与 import 同行，
// 注入代码会落进那一行中间；移除逻辑还会回退一个换行（text[from-1] == '\n'），
// 同样以「标记位于行首、前面是换行」为前提。这两条约束靠改文案时容易破坏，故固化为测试。
func TestRootMarksInHostFiles(t *testing.T) {
	root := repoRoot(t)
	for _, target := range bootstrapTargets {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(target.path)))
		if err != nil {
			t.Fatalf("[%s] 读取 %s 失败: %v", target.key, target.path, err)
		}
		idx := strings.Index(string(data), target.rootMark)
		if idx < 0 {
			t.Fatalf("[%s] %s 缺少根标记 %q", target.key, target.path, target.rootMark)
		}
		if !atLineStart(data, idx) {
			t.Fatalf("[%s] 根标记必须独占一行（前面只能是缩进）: %q", target.key, target.rootMark)
		}
		end := idx + len(target.rootMark)
		if end < len(data) && data[end] != '\n' && data[end] != '\r' {
			t.Fatalf("[%s] 根标记之后必须换行: %q", target.key, target.rootMark)
		}
	}
}

// TestWebBootstrapInjectRemoveRoundTrip 注入块紧跟标记独占成行，移除后文件字节完全还原
func TestWebBootstrapInjectRemoveRoundTrip(t *testing.T) {
	// 注入块自身固定用 LF，宿主文件可能是 CRLF（Windows 检出），两种都要能精确还原
	for _, tc := range []struct{ name, nl string }{{"LF", "\n"}, {"CRLF", "\r\n"}} {
		t.Run(tc.name, func(t *testing.T) {
			testBootstrapRoundTrip(t, tc.nl)
		})
	}
}

func testBootstrapRoundTrip(t *testing.T, nl string) {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(orig) }()

	target, _ := bootstrapTargetOf("mainTsImport")
	mark := target.rootMark
	hostPath := filepath.Join("web", "src", "main.ts")
	if err := os.MkdirAll(filepath.Dir(hostPath), 0o755); err != nil {
		t.Fatal(err)
	}
	original := strings.Join([]string{
		"import { createApp } from 'vue'",
		mark,
		"",
		"async function start() {}",
		"",
	}, nl)
	if err := os.WriteFile(hostPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	pdir := filepath.Join(RootDir, "demo_web")
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		t.Fatal(err)
	}
	stub := strings.Join([]string{
		"#main.ts import code start#",
		"import '@/plugin/demo_web/bootstrap'",
		"#main.ts import code end#",
		"",
	}, nl)
	if err := os.WriteFile(filepath.Join(pdir, StubFileName), []byte(stub), 0o644); err != nil {
		t.Fatal(err)
	}

	injected, err := InjectWebBootstrap("demo_web")
	if err != nil {
		t.Fatalf("InjectWebBootstrap: %v", err)
	}
	if len(injected) != 1 || injected[0] != "mainTsImport" {
		t.Fatalf("应只注入 mainTsImport，实际 %v", injected)
	}

	after, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	pos := strings.Index(string(after), mark)
	if pos < 0 {
		t.Fatalf("注入后根标记丢失: %q", after)
	}
	// 注入块跟随宿主换行风格，标记行之间用同一个 nl
	want := strings.Join([]string{
		mark,
		"// Code from plugin 'demo_web' start(mti)",
		"import '@/plugin/demo_web/bootstrap'",
		"// Code from plugin 'demo_web' end(mti)",
	}, nl)
	if !strings.HasPrefix(string(after)[pos:], want) {
		t.Fatalf("注入块应紧跟标记并独占成行，实际:\n%q", string(after)[pos:])
	}

	if err := RemoveWebBootstrap("demo_web", injected); err != nil {
		t.Fatalf("RemoveWebBootstrap: %v", err)
	}
	restored, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != original {
		t.Fatalf("移除后应与注入前完全一致\n得到: %q\n期望: %q", restored, original)
	}
}

// TestHostFileRoundTrip 用仓库里真实的 main.ts 走一遍注入/移除，确保实际排版（CRLF、缩进）也能还原
func TestHostFileRoundTrip(t *testing.T) {
	root := repoRoot(t)
	realPath := filepath.Join(root, "web", "src", "main.ts")
	want, err := os.ReadFile(realPath)
	if err != nil {
		t.Fatal(err)
	}

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(orig) }()

	hostPath := filepath.Join("web", "src", "main.ts")
	if err := os.MkdirAll(filepath.Dir(hostPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(hostPath, want, 0o644); err != nil {
		t.Fatal(err)
	}
	pdir := filepath.Join(RootDir, "demo_host")
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#main.ts import code start#\nimport '@/plugin/demo_host/bootstrap'\n#main.ts import code end#\n"
	if err := os.WriteFile(filepath.Join(pdir, StubFileName), []byte(stub), 0o644); err != nil {
		t.Fatal(err)
	}

	injected, err := InjectWebBootstrap("demo_host")
	if err != nil {
		t.Fatalf("InjectWebBootstrap: %v", err)
	}
	if len(injected) != 1 {
		t.Fatalf("应只注入 mainTsImport，实际 %v", injected)
	}
	gone, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(gone), "import '@/plugin/demo_host/bootstrap'") {
		t.Fatalf("注入内容未写入: %q", gone)
	}

	if err := RemoveWebBootstrap("demo_host", injected); err != nil {
		t.Fatalf("RemoveWebBootstrap: %v", err)
	}
	restored, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != string(want) {
		t.Fatalf("真实 main.ts 注入/移除后未还原（长度 %d → %d）", len(want), len(restored))
	}
}

// TestInjectKeepsAuthoredIndent 注入代码的缩进由 stub 决定，注入方不重新缩进
func TestInjectKeepsAuthoredIndent(t *testing.T) {
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	if err := os.Chdir(tmp); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = os.Chdir(orig) }()

	appVue, _ := bootstrapTargetOf("appVueOnMounted")
	mark := appVue.rootMark
	hostPath := filepath.Join("web", "src", "App.vue")
	if err := os.MkdirAll(filepath.Dir(hostPath), 0o755); err != nil {
		t.Fatal(err)
	}
	host := "<script setup lang=\"ts\">\nonMounted(() => {\n    viteInit()\n    " + mark + "\n})\n</script>\n"
	if err := os.WriteFile(hostPath, []byte(host), 0o644); err != nil {
		t.Fatal(err)
	}

	pdir := filepath.Join(RootDir, "demo_indent")
	if err := os.MkdirAll(pdir, 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#App.vue onMounted code start#\n    usePluginIndent()\n    anotherCall()\n#App.vue onMounted code end#\n"
	if err := os.WriteFile(filepath.Join(pdir, StubFileName), []byte(stub), 0o644); err != nil {
		t.Fatal(err)
	}

	injected, err := InjectWebBootstrap("demo_indent")
	if err != nil {
		t.Fatalf("InjectWebBootstrap: %v", err)
	}
	if len(injected) != 1 || injected[0] != "appVueOnMounted" {
		t.Fatalf("应只注入 appVueOnMounted，实际 %v", injected)
	}

	after, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	want := "start(avo)\n    usePluginIndent()\n    anotherCall()\n// Code from plugin 'demo_indent' end(avo)"
	if !strings.Contains(string(after), want) {
		t.Fatalf("注入代码应保留 stub 中的缩进，实际:\n%q", after)
	}

	if err := RemoveWebBootstrap("demo_indent", injected); err != nil {
		t.Fatalf("RemoveWebBootstrap: %v", err)
	}
	restored, err := os.ReadFile(hostPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(restored) != host {
		t.Fatalf("移除后应与注入前完全一致\n得到: %q\n期望: %q", restored, host)
	}
}
