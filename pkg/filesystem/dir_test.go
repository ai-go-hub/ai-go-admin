package filesystem

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDir(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{"相对路径", "internal/model/user_log.go", "internal/model"},
		{"反斜杠绝对路径", `C:\proj\a\b.go`, "C:/proj/a"},
		{"斜杠路径", "a/b/c.go", "a/b"},
		{"无目录", "x.go", "."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Dir(c.path); got != c.want {
				t.Errorf("Dir(%q) = %q, want %q", c.path, got, c.want)
			}
		})
	}
}

func TestReadDir(t *testing.T) {
	t.Run("递归读取文件", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "a", "b"), 0o755); err != nil {
			t.Fatal(err)
		}
		files := []string{
			filepath.Join(dir, "root.txt"),
			filepath.Join(dir, "a", "x.txt"),
			filepath.Join(dir, "a", "b", "y.txt"),
		}
		for _, f := range files {
			if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		paths, err := ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) != len(files) {
			t.Fatalf("ReadDir 返回 %d 个文件，want %d", len(paths), len(files))
		}
		set := make(map[string]bool, len(paths))
		for _, p := range paths {
			set[p] = true
		}
		for _, f := range files {
			if !set[f] {
				t.Errorf("ReadDir 缺少文件 %q", f)
			}
		}
	})
	t.Run("空目录", func(t *testing.T) {
		paths, err := ReadDir(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if len(paths) != 0 {
			t.Errorf("空目录应返回 0 个文件，got %d", len(paths))
		}
	})
	t.Run("不存在的目录", func(t *testing.T) {
		if _, err := ReadDir(filepath.Join(t.TempDir(), "nope")); err == nil {
			t.Error("不存在的目录应返回错误")
		}
	})
}

func TestAbsInProject(t *testing.T) {
	t.Chdir(t.TempDir())
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	abs, _ := filepath.Abs(".")

	cases := []struct {
		name   string
		rel    string
		wantOK bool
		want   string
	}{
		{"普通相对路径", "a/b.txt", true, filepath.Join(root, "a", "b.txt")},
		{"正斜杠", "a/b/c.go", true, filepath.Join(root, "a", "b", "c.go")},
		{"含 .. 的合法路径", "a/../b.txt", true, filepath.Join(root, "b.txt")},
		{"项目根目录内的绝对路径", filepath.Join(root, "a", "b.txt"), true, filepath.Join(root, "a", "b.txt")},
		{"点", ".", true, root},
		{"项目根目录本身", abs, true, abs},
		{"项目根目录外的绝对路径", filepath.Join(filepath.Dir(root), "x.txt"), false, ""},
		{"越出项目根目录", "../x", false, ""},
		{"多层越界", "../../x", false, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, ok := AbsInProject(c.rel)
			if ok != c.wantOK {
				t.Errorf("AbsInProject(%q) ok = %v, want %v", c.rel, ok, c.wantOK)
				return
			}
			if c.wantOK && got != c.want {
				t.Errorf("AbsInProject(%q) = %q, want %q", c.rel, got, c.want)
			}
		})
	}
}

func TestRemoveFileWithRetry(t *testing.T) {
	t.Run("删除存在的文件", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "a.txt")
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !RemoveFileWithRetry(f) {
			t.Error("RemoveFileWithRetry 应返回 true")
		}
		if _, err := os.Stat(f); !os.IsNotExist(err) {
			t.Error("文件应已被删除")
		}
	})
	t.Run("删除不存在的文件", func(t *testing.T) {
		if RemoveFileWithRetry(filepath.Join(t.TempDir(), "nope.txt")) {
			t.Error("RemoveFileWithRetry 对不存在文件应返回 false")
		}
	})
}

func TestRemoveDirWithRetry(t *testing.T) {
	t.Run("删除空目录", func(t *testing.T) {
		d := filepath.Join(t.TempDir(), "d")
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		if !RemoveDirWithRetry(d) {
			t.Error("RemoveDirWithRetry 应返回 true")
		}
		if _, err := os.Stat(d); !os.IsNotExist(err) {
			t.Error("目录应已被删除")
		}
	})
	t.Run("删除非空目录", func(t *testing.T) {
		d := t.TempDir()
		if err := os.WriteFile(filepath.Join(d, "f"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if RemoveDirWithRetry(d) {
			t.Error("RemoveDirWithRetry 对非空目录应返回 false")
		}
	})
	t.Run("删除不存在的目录", func(t *testing.T) {
		if RemoveDirWithRetry(filepath.Join(t.TempDir(), "nope")) {
			t.Error("RemoveDirWithRetry 对不存在目录应返回 false")
		}
	})
}

func TestRemoveEmptyParents(t *testing.T) {
	t.Chdir(t.TempDir())
	root, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	t.Run("整链删除空目录", func(t *testing.T) {
		f := filepath.Join(root, "a", "b", "c", "file.txt")
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
		RemoveEmptyParents(f)
		for _, p := range []string{
			filepath.Join(root, "a", "b", "c"),
			filepath.Join(root, "a", "b"),
			filepath.Join(root, "a"),
		} {
			if _, err := os.Stat(p); !os.IsNotExist(err) {
				t.Errorf("空目录 %q 应被删除", p)
			}
		}
		if _, err := os.Stat(root); err != nil {
			t.Errorf("项目根目录不应被删除: %v", err)
		}
	})

	t.Run("遇非空目录停止", func(t *testing.T) {
		f := filepath.Join(root, "x", "y", "file.txt")
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, "x", "keep.txt"), []byte("k"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(f); err != nil {
			t.Fatal(err)
		}
		RemoveEmptyParents(f)
		if _, err := os.Stat(filepath.Join(root, "x", "y")); !os.IsNotExist(err) {
			t.Errorf("空目录 %q 应被删除", filepath.Join(root, "x", "y"))
		}
		if _, err := os.Stat(filepath.Join(root, "x")); err != nil {
			t.Errorf("非空目录不应被删除: %v", err)
		}
	})
}

func TestRemoveAllWithRetry(t *testing.T) {
	t.Chdir(t.TempDir())
	root := t.TempDir()

	t.Run("删除 root 之下的目录树", func(t *testing.T) {
		dir := filepath.Join(root, "a", "b")
		if err := os.MkdirAll(filepath.Join(dir, "c"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "c", "f.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !RemoveAllWithRetry(dir, root) {
			t.Error("RemoveAllWithRetry 应返回 true")
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Error("目录树应已被删除")
		}
		if _, err := os.Stat(root); err != nil {
			t.Error("root 不应被删除")
		}
	})

	t.Run("path 为 root 本身应拒绝", func(t *testing.T) {
		if RemoveAllWithRetry(root, root) {
			t.Error("path 等于 root 时应返回 false")
		}
	})

	t.Run("path 越出 root 应拒绝", func(t *testing.T) {
		outside := filepath.Join(filepath.Dir(root), "other")
		if RemoveAllWithRetry(outside, root) {
			t.Error("path 不在 root 之下时应返回 false")
		}
	})

	t.Run("path 不存在但位于 root 之下", func(t *testing.T) {
		if !RemoveAllWithRetry(filepath.Join(root, "nope"), root) {
			t.Error("root 之下的不存在路径应返回 true")
		}
	})

	t.Run("相对 root 与相对 path", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join("views", "a"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join("views", "a", "f.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if !RemoveAllWithRetry("views/a", "views") {
			t.Error("相对 root 应返回 true")
		}
		if _, err := os.Stat(filepath.Join("views", "a")); !os.IsNotExist(err) {
			t.Error("views/a 应被删除")
		}
		if _, err := os.Stat("views"); err != nil {
			t.Error("root(views) 不应被删除")
		}
	})

	t.Run("root 为空时取当前项目根目录", func(t *testing.T) {
		if err := os.MkdirAll(filepath.Join("er", "x"), 0o755); err != nil {
			t.Fatal(err)
		}
		if !RemoveAllWithRetry("er/x", "") {
			t.Error("root 为空应基于当前工作目录，返回 true")
		}
		if _, err := os.Stat(filepath.Join("er", "x")); !os.IsNotExist(err) {
			t.Error("er/x 应被删除")
		}
	})
}

func TestRemoveFileWithCleanup(t *testing.T) {
	t.Chdir(t.TempDir())

	f := filepath.Join("a", "b", "c.txt")
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	RemoveFileWithCleanup("a/b/c.txt")

	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Error("文件应被删除")
	}
	// 空目录链 a、b 应被一并清理
	if _, err := os.Stat(filepath.Join("a")); !os.IsNotExist(err) {
		t.Error("空目录链应被清理")
	}
}

func TestRemoveFileWithCleanupAbs(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	f := filepath.Join("a", "b", "c.txt")
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	RemoveFileWithCleanup(filepath.Join(root, "a/b/c.txt"))

	if _, err := os.Stat(f); !os.IsNotExist(err) {
		t.Error("文件应被删除")
	}
	// 空目录链 a、b 应被一并清理
	if _, err := os.Stat(filepath.Join("a")); !os.IsNotExist(err) {
		t.Error("空目录链应被清理")
	}
}

// TestResolveInRoot 验证目录解析：空值回落 fallback，相对路径按 root 展开，绝对路径原样；
// 结果必须落在 root 内。
func TestResolveInRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	cases := []struct {
		name       string
		configured string
		wantAbs    string
		wantRel    string
	}{
		{"空值回落默认目录", "", filepath.Join(root, "web"), "web"},
		{"空白字符同样回落", "   ", filepath.Join(root, "web"), "web"},
		{"相对路径", "frontend", filepath.Join(root, "frontend"), "frontend"},
		{"带 ./ 与结尾斜杠", "./frontend/", filepath.Join(root, "frontend"), "frontend"},
		{"嵌套相对路径", "packages/web", filepath.Join(root, "packages", "web"), "packages/web"},
		{"根内绝对路径", filepath.Join(root, "绝对前端"), filepath.Join(root, "绝对前端"), "绝对前端"},
	}
	for _, c := range cases {
		abs, rel, err := ResolveInRoot(root, c.configured, "web")
		if err != nil {
			t.Errorf("%s: 解析 %q 返回错误: %v", c.name, c.configured, err)
			continue
		}
		if abs != c.wantAbs || rel != c.wantRel {
			t.Errorf("%s: 解析 %q = (%q, %q), want (%q, %q)", c.name, c.configured, abs, rel, c.wantAbs, c.wantRel)
		}
	}

	for _, configured := range []string{outside, ".", "..", "../elsewhere"} {
		if abs, rel, err := ResolveInRoot(root, configured, "web"); err == nil {
			t.Errorf("配置 %q 应报错，实际解析为 (%q, %q)", configured, abs, rel)
		}
	}
}

// TestRewriteTop 验证规范路径映射：只替换首段 top，其余原样；dirRel 带结尾斜杠或为绝对路径时也能正确拼接。
func TestRewriteTop(t *testing.T) {
	absWeb := t.TempDir()
	absFile := filepath.Join(absWeb, "src", "main.ts")

	cases := []struct {
		name   string
		dirRel string
		rel    string
		want   string
	}{
		{"默认目录上等价于不变", "web", "web/src/main.ts", filepath.FromSlash("web/src/main.ts")},
		{"改名后前端路径跟随", "frontend", "web/src/main.ts", filepath.FromSlash("frontend/src/main.ts")},
		{"前端根目录本身", "frontend", "web", filepath.FromSlash("frontend")},
		{"配置带结尾斜杠", "frontend/", "web/src/a.ts", filepath.FromSlash("frontend/src/a.ts")},
		{"前端绝对路径", absWeb, "web/src/main.ts", absFile},
		{"非前端路径原样", "frontend", "internal/router/router.go", filepath.FromSlash("internal/router/router.go")},
		{"根级工具链文件原样", "frontend", "go.mod", "go.mod"},
		{"只匹配首段，webapp 不误伤", "frontend", "webapp/x.ts", filepath.FromSlash("webapp/x.ts")},
		{"只匹配首段，嵌套 web 不误伤", "frontend", "internal/web/x.ts", filepath.FromSlash("internal/web/x.ts")},
		{"已是绝对路径不再映射", "frontend", absFile, absFile},
	}
	for _, c := range cases {
		if got := RewriteTop(c.rel, "web", c.dirRel); got != c.want {
			t.Errorf("%s: RewriteTop(%q, web, %q) = %q, want %q", c.name, c.rel, c.dirRel, got, c.want)
		}
	}
}

// TestResolveDir 验证以当前工作目录为根的目录解析。
func TestResolveDir(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	abs, rel, err := ResolveDir("", "web")
	if err != nil {
		t.Fatalf("ResolveDir 失败: %v", err)
	}
	if abs != filepath.Join(root, "web") || rel != "web" {
		t.Errorf("ResolveDir(\"\", web) = (%q, %q), want (%q, web)", abs, rel, filepath.Join(root, "web"))
	}

	if _, _, err := ResolveDir(filepath.Dir(root), "web"); err == nil {
		t.Error("根外绝对路径应报错")
	}
}

// TestResolvePath 验证规范路径到宿主路径的一步映射（解析配置 + 改写首段）。
func TestResolvePath(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)

	cases := []struct {
		name       string
		configured string
		rel        string
		want       string
	}{
		{"默认配置不变", "", "web/src/main.ts", filepath.FromSlash("web/src/main.ts")},
		{"改名后跟随", "frontend", "web/src/views/a.vue", filepath.FromSlash("frontend/src/views/a.vue")},
		{"非前端路径原样", "frontend", "go.mod", "go.mod"},
		{"嵌套 web 不误伤", "frontend", "internal/web/x.ts", filepath.FromSlash("internal/web/x.ts")},
	}
	for _, c := range cases {
		got, err := ResolvePath("web", c.configured, c.rel)
		if err != nil {
			t.Errorf("%s: ResolvePath 返回错误: %v", c.name, err)
			continue
		}
		if got != c.want {
			t.Errorf("%s: ResolvePath(%q) = %q, want %q", c.name, c.rel, got, c.want)
		}
	}

	if _, err := ResolvePath("web", filepath.Dir(root), "web/src/main.ts"); err == nil {
		t.Error("根外配置应报错")
	}
}
