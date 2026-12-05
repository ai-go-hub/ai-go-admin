package random

import (
	"crypto/rand"
	"image/color"
	"math/big"
	mathrand "math/rand/v2"
	"strings"
)

// ==================== 数字 ====================

// Int 返回 [min, max) 范围的加密安全随机整数
// 可用 Int(100, 999) 生成 3 位随机数，以此类推
func Int(min, max int) int {
	if max <= min {
		return min
	}
	n, err := rand.Int(rand.Reader, big.NewInt(int64(max-min)))
	if err != nil {
		return min
	}
	return min + int(n.Int64())
}

// FastInt 返回 [min, max) 范围的快速随机整数
// 可用 FastInt(100, 999) 生成 3 位随机数，以此类推
func FastInt(min, max int) int {
	if max <= min {
		return min
	}
	return min + mathrand.IntN(max-min)
}

// ==================== 字符串 ====================

// 常用字符集，均为单字节字符，可直接作为 String 的字符集参数
// 这里只提供数据，具体用哪一套由调用方决定
const (
	CharsetDigits     = "0123456789"
	CharsetUpper      = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	CharsetLower      = "abcdefghijklmnopqrstuvwxyz"
	CharsetAlnum      = CharsetDigits + CharsetUpper + CharsetLower
	CharsetAlnumUpper = CharsetDigits + CharsetUpper

	// CharsetAlnumUpperReadable 去掉了易混字符（0/O、1/I/L）的数字+大写字母字符集
	// 适合需要人工抄录或口述的短码，单字符取值 31 种
	CharsetAlnumUpperReadable = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"
)

// String 从字符集中随机选取 n 个字符组成字符串，加密安全
// 字符集需为单字节字符；n <= 0 或字符集为空时返回空串
// 自定义字符集直接传入即可，也可用已有常量拼接，例如 String(6, CharsetDigits+CharsetUpper) 生成 6 位数字+大写字母
func String(n int, charset string) string {
	if n <= 0 || charset == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(n)
	for range n {
		b.WriteByte(charset[Int(0, len(charset))])
	}
	return b.String()
}

// Digits 返回 n 位随机数字字符串，加密安全，允许前导 0
func Digits(n int) string {
	return String(n, CharsetDigits)
}

// Alnum 返回 n 位数字+大小写字母混合的随机字符串，加密安全
func Alnum(n int) string {
	return String(n, CharsetAlnum)
}

// ==================== 其他 ====================

// RGB 返回随机 RGB 颜色
// tone:light=浅色,dark=深色
func RGB(tone string) color.Color {
	if tone == "light" {
		return color.RGBA{
			R: uint8(180 + Int(0, 75)),
			G: uint8(180 + Int(0, 75)),
			B: uint8(180 + Int(0, 75)),
			A: 255,
		}
	}
	return color.RGBA{
		R: uint8(20 + Int(0, 80)),
		G: uint8(20 + Int(0, 80)),
		B: uint8(20 + Int(0, 80)),
		A: 255,
	}
}
