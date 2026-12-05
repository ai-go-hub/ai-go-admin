package random

import (
	"crypto/rand"
	"errors"
	"image/color"
	"strings"
	"testing"
)

// ==================== 数字 ====================

// TestIntRange 校验 Int 输出始终落在 [min, max) 内，含负数与窄区间
func TestIntRange(t *testing.T) {
	cases := []struct{ min, max int }{
		{0, 1},
		{0, 10},
		{100, 999},
		{-10, 10},
		{-10, -5},
	}
	for _, c := range cases {
		for range 200 {
			if got := Int(c.min, c.max); got < c.min || got >= c.max {
				t.Fatalf("Int(%d, %d) = %d, 超出 [%d, %d)", c.min, c.max, got, c.min, c.max)
			}
		}
	}
}

// TestFastIntRange 校验 FastInt 与 Int 的取值范围一致
func TestFastIntRange(t *testing.T) {
	cases := []struct{ min, max int }{
		{0, 1},
		{0, 10},
		{100, 999},
		{-10, 10},
		{-10, -5},
	}
	for _, c := range cases {
		for range 200 {
			if got := FastInt(c.min, c.max); got < c.min || got >= c.max {
				t.Fatalf("FastInt(%d, %d) = %d, 超出 [%d, %d)", c.min, c.max, got, c.min, c.max)
			}
		}
	}
}

// TestIntUpperExclusive 校验上界为开区间，宽 1 的区间只能取到 min
func TestIntUpperExclusive(t *testing.T) {
	for range 50 {
		if got := Int(0, 1); got != 0 {
			t.Fatalf("Int(0, 1) = %d, 期望 0", got)
		}
		if got := FastInt(5, 6); got != 5 {
			t.Fatalf("FastInt(5, 6) = %d, 期望 5", got)
		}
	}
}

// TestIntDegenerateRange 校验 max <= min 时原样返回 min
func TestIntDegenerateRange(t *testing.T) {
	cases := []struct{ min, max, want int }{
		{5, 5, 5},
		{5, 3, 5},
		{-2, -2, -2},
		{0, -1, 0},
	}
	for _, c := range cases {
		if got := Int(c.min, c.max); got != c.want {
			t.Errorf("Int(%d, %d) = %d, 期望 %d", c.min, c.max, got, c.want)
		}
		if got := FastInt(c.min, c.max); got != c.want {
			t.Errorf("FastInt(%d, %d) = %d, 期望 %d", c.min, c.max, got, c.want)
		}
	}
}

// TestIntNotConstant 抽样校验不会恒返回同一个值
func TestIntNotConstant(t *testing.T) {
	seen := make(map[int]struct{}, 32)
	for range 32 {
		seen[Int(0, 1<<20)] = struct{}{}
	}
	if len(seen) < 2 {
		t.Fatalf("Int 连续 32 次取值完全相同，疑似未随机")
	}
}

// errReader 始终返回错误的 io.Reader，用于触发 crypto/rand 的失败分支
type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, errors.New("随机源不可用") }

// TestIntErrorFallback 随机源出错时 Int 回落为 min
func TestIntErrorFallback(t *testing.T) {
	old := rand.Reader
	rand.Reader = errReader{}
	defer func() { rand.Reader = old }()

	if got := Int(10, 20); got != 10 {
		t.Fatalf("随机源失败时 Int(10, 20) = %d, 期望回落为 min=10", got)
	}
}

// ==================== 字符串 ====================

// TestString 校验长度与字符集约束
func TestString(t *testing.T) {
	cases := []struct {
		name    string
		n       int
		charset string
	}{
		{"数字字符集", 8, CharsetDigits},
		{"数字+大小写字母", 16, CharsetAlnum},
		{"易混字符已剔除", 32, CharsetAlnumUpperReadable},
		{"单字符字符集", 32, "a"},
		{"三字符字符集", 16, "xyz"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := String(c.n, c.charset)
			if len(got) != c.n {
				t.Fatalf("String(%d, %q) 长度 = %d, 期望 %d", c.n, c.charset, len(got), c.n)
			}
			for i := range len(got) {
				if strings.IndexByte(c.charset, got[i]) < 0 {
					t.Fatalf("String(%d, %q) 第 %d 位字符 %q 不在字符集内", c.n, c.charset, i, got[i])
				}
			}
		})
	}
}

// TestStringEdge 校验非法入参返回空串
func TestStringEdge(t *testing.T) {
	cases := []struct {
		n       int
		charset string
	}{
		{0, CharsetAlnum},
		{-1, CharsetAlnum},
		{8, ""},
		{0, ""},
	}
	for _, c := range cases {
		if got := String(c.n, c.charset); got != "" {
			t.Errorf("String(%d, %q) = %q, 期望空串", c.n, c.charset, got)
		}
	}
}

// TestStringNotConstant 抽样校验不会恒返回同一个字符串
func TestStringNotConstant(t *testing.T) {
	seen := make(map[string]struct{}, 32)
	for range 32 {
		seen[String(24, CharsetAlnum)] = struct{}{}
	}
	if len(seen) < 2 {
		t.Fatalf("String 连续 32 次结果完全相同，疑似未随机")
	}
}

// TestDigits 校验长度与纯数字约束
func TestDigits(t *testing.T) {
	got := Digits(10)
	if len(got) != 10 {
		t.Fatalf("Digits(10) 长度 = %d, 期望 10", len(got))
	}
	for i := range len(got) {
		if got[i] < '0' || got[i] > '9' {
			t.Fatalf("Digits(10) 第 %d 位字符 %q 不是数字", i, got[i])
		}
	}

	// 允许前导 0 与 n <= 0 的边界
	if got := Digits(0); got != "" {
		t.Errorf("Digits(0) = %q, 期望空串", got)
	}
	if got := Digits(-3); got != "" {
		t.Errorf("Digits(-3) = %q, 期望空串", got)
	}
}

// TestAlnum 校验长度与字符集约束
func TestAlnum(t *testing.T) {
	got := Alnum(20)
	if len(got) != 20 {
		t.Fatalf("Alnum(20) 长度 = %d, 期望 20", len(got))
	}
	for i := range len(got) {
		if strings.IndexByte(CharsetAlnum, got[i]) < 0 {
			t.Fatalf("Alnum(20) 第 %d 位字符 %q 不在字符集内", i, got[i])
		}
	}

	if got := Alnum(0); got != "" {
		t.Errorf("Alnum(0) = %q, 期望空串", got)
	}
}

// ==================== 其他 ====================

// assertRGBChannels 校验 RGB 三通道均落在指定闭区间内
func assertRGBChannels(t *testing.T, tone string, c color.RGBA, lo, hi uint8) {
	t.Helper()
	channels := []struct {
		name string
		val  uint8
	}{{"R", c.R}, {"G", c.G}, {"B", c.B}}
	for _, ch := range channels {
		if ch.val < lo || ch.val > hi {
			t.Fatalf("%s 模式 %s = %d, 超出 [%d, %d]", tone, ch.name, ch.val, lo, hi)
		}
	}
}

// TestRGBLight 浅色模式：三通道 180~254，不透明
func TestRGBLight(t *testing.T) {
	for range 200 {
		c, ok := RGB("light").(color.RGBA)
		if !ok {
			t.Fatal("RGB(\"light\") 返回的不是 color.RGBA")
		}
		if c.A != 255 {
			t.Fatalf("RGB(\"light\") A = %d, 期望 255", c.A)
		}
		assertRGBChannels(t, "light", c, 180, 254)
	}
}

// TestRGBDark 深色模式及未知 tone 均走深色：三通道 20~99，不透明
func TestRGBDark(t *testing.T) {
	for _, tone := range []string{"dark", "", "unknown"} {
		for range 200 {
			c, ok := RGB(tone).(color.RGBA)
			if !ok {
				t.Fatalf("RGB(%q) 返回的不是 color.RGBA", tone)
			}
			if c.A != 255 {
				t.Fatalf("RGB(%q) A = %d, 期望 255", tone, c.A)
			}
			assertRGBChannels(t, tone, c, 20, 99)
		}
	}
}
