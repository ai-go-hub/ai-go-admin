package filesystem

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFormatGoFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.go")
	messy := "package x\nfunc  F( ){\nreturn 1\n}\n"
	if err := os.WriteFile(p, []byte(messy), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := FormatGoFile(p); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	s := string(got)
	if strings.Contains(s, "func  F( ){") || !strings.Contains(s, "func F() {") || !strings.Contains(s, "\treturn 1") {
		t.Errorf("go fmt 未生效:\n%s", s)
	}
}

func TestTrimExt(t *testing.T) {
	cases := []struct {
		name string
		path string
		want string
	}{
		{"普通文件", "a.txt", "a"},
		{"多级路径", "dir/deep/a.txt", "a"},
		{"多扩展名", "a.tar.gz", "a.tar"},
		{"无扩展名", "noext", "noext"},
		{"结尾点", "a.b.c", "a.b"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := TrimExt(c.path); got != c.want {
				t.Errorf("TrimExt(%q) = %q, want %q", c.path, got, c.want)
			}
		})
	}
}

func TestExists(t *testing.T) {
	t.Run("存在的文件", func(t *testing.T) {
		f := filepath.Join(t.TempDir(), "a.txt")
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		ok, err := Exists(f)
		if err != nil || !ok {
			t.Errorf("Exists(%q) = %v, %v, want true, nil", f, ok, err)
		}
	})
	t.Run("存在的目录", func(t *testing.T) {
		d := t.TempDir()
		ok, err := Exists(d)
		if err != nil || !ok {
			t.Errorf("Exists(%q) = %v, %v, want true, nil", d, ok, err)
		}
	})
	t.Run("不存在的路径", func(t *testing.T) {
		p := filepath.Join(t.TempDir(), "nope")
		ok, err := Exists(p)
		if err != nil || ok {
			t.Errorf("Exists(%q) = %v, %v, want false, nil", p, ok, err)
		}
	})
}

func TestExtension(t *testing.T) {
	cases := []struct {
		name     string
		filename string
		want     string
	}{
		{"普通", "a.txt", "txt"},
		{"大写转小写", "A.PNG", "png"},
		{"多扩展名取最后一段", "a.tar.gz", "gz"},
		{"无扩展名", "noext", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Extension(c.filename); got != c.want {
				t.Errorf("Extension(%q) = %q, want %q", c.filename, got, c.want)
			}
		})
	}
}

func TestIsImageExtension(t *testing.T) {
	for _, ext := range []string{"jpg", "jpeg", "png", "gif", "webp", "bmp", "svg", "avif"} {
		if !IsImageExtension(ext) {
			t.Errorf("IsImageExtension(%q) = false, want true", ext)
		}
	}
	if !IsImageExtension("JPG") {
		t.Error("IsImageExtension 应忽略大小写")
	}
	for _, ext := range []string{"txt", "pdf", "go", "md", ""} {
		if IsImageExtension(ext) {
			t.Errorf("IsImageExtension(%q) = true, want false", ext)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	cases := []struct {
		name  string
		bytes int64
		want  string
	}{
		{"零", 0, "0 B"},
		{"1023 字节", 1023, "1023 B"},
		{"1 KB", 1024, "1 KB"},
		{"1.5 KB", 1536, "1.5 KB"},
		{"2 KB 去尾零", 2048, "2 KB"},
		{"1 MB", 1048576, "1 MB"},
		{"5.25 MB", 5505024, "5.25 MB"},
		{"1 GB", 1073741824, "1 GB"},
		{"1 TB", 1099511627776, "1 TB"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := FormatBytes(c.bytes); got != c.want {
				t.Errorf("FormatBytes(%d) = %q, want %q", c.bytes, got, c.want)
			}
		})
	}
}
