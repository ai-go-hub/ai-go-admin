package plugin

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	"github.com/ai-go-hub/ai-go-admin/pkg/filesystem"
)

// bootstrapTarget 一个 webBootstrap 注入点：宿主文件 + 根标记 + stub 段标记 + 注入块注释里的短标记。
type bootstrapTarget struct {
	key        string // .runtime 记录的注入标记
	path       string // 宿主文件的包内规范路径（首段 web/ 表示宿主前端，读写前按 app.web_dir 映射）
	rootMark   string // 宿主文件中的根标记，注入块紧跟其后
	abbrev     string // 注入块注释里的短标记，如 mti
	markIndent string // 注入块 start/end 注释行的缩进，跟随宿主注入点上下文缩进；stub 代码缩进由作者自行决定、原样保留
	stubStart  string // webBootstrap.stub 中的段起始标记
	stubEnd    string // 段结束标记
}

// 段标记与 BuildAdmin webBootstrap.stub 完全兼容
var bootstrapTargets = []bootstrapTarget{
	{key: "mainTsImport", path: "web/src/main.ts", rootMark: "// Plugin import marker. Please do not remove.", abbrev: "mti", stubStart: "#main.ts import code start#", stubEnd: "#main.ts import code end#"},
	{key: "mainTsStart", path: "web/src/main.ts", rootMark: "// Plugin start marker. Please do not remove.", abbrev: "mts", markIndent: "    ", stubStart: "#main.ts start code start#", stubEnd: "#main.ts start code end#"},
	{key: "appVueImport", path: "web/src/App.vue", rootMark: "// Plugin import marker. Please do not remove.", abbrev: "avi", stubStart: "#App.vue import code start#", stubEnd: "#App.vue import code end#"},
	{key: "appVueOnMounted", path: "web/src/App.vue", rootMark: "// Plugin onMounted marker. Please do not remove.", abbrev: "avo", markIndent: "    ", stubStart: "#App.vue onMounted code start#", stubEnd: "#App.vue onMounted code end#"},
}

func bootstrapTargetOf(key string) (bootstrapTarget, bool) {
	for _, t := range bootstrapTargets {
		if t.key == key {
			return t, true
		}
	}
	return bootstrapTarget{}, false
}

// InjectWebBootstrap 按 webBootstrap.stub 的段标记向 main.ts / App.vue 注入代码，
// 返回实际注入的 key 列表（写入 .runtime，卸载时按标记精确移除）。
// 注入点路径是包内规范路径，写入前按 app.web_dir 映射到实际宿主文件。
func InjectWebBootstrap(uid string) ([]string, error) {
	stubPath := filepath.Join(PluginDir(uid), StubFileName)
	data, err := os.ReadFile(stubPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	content := string(data)
	// 宿主前端目录在这里解析一次，循环内只做字符串前缀映射
	_, webDir, err := filesystem.ResolveDir(config.Get().App.WebDir, webTop)
	if err != nil {
		return nil, err
	}
	var injected []string
	for _, t := range bootstrapTargets {
		si := strings.Index(content, t.stubStart)
		ei := strings.Index(content, t.stubEnd)
		if si < 0 || ei < 0 || ei <= si {
			continue
		}
		// 段标记之间的代码：先统一成 LF，再只裁掉首尾空行，缩进原样保留。
		// 缩进由 stub 作者按注入点自行决定（如 App.vue 的 onMounted 标记本身缩进 4 格），
		// 注入方不重新缩进——否则多行代码里首行与其余行会对不齐。
		code := trimBlankLines(strings.ReplaceAll(content[si+len(t.stubStart):ei], "\r\n", "\n"))
		if code == "" {
			continue
		}

		target := filesystem.RewriteTop(t.path, webTop, webDir)
		raw, err := os.ReadFile(target)
		if err != nil {
			continue
		}
		text := string(raw)
		pos := strings.Index(text, t.rootMark)
		if pos < 0 {
			continue
		}

		startMark := fmt.Sprintf("// Code from plugin '%s' start(%s)", uid, t.abbrev)
		if strings.Contains(text, t.markIndent+startMark) {
			continue // 已注入过，避免更新/再次初始化时重复
		}
		// 注入块跟随宿主文件的换行风格，避免 CRLF 文件里插入 LF 行造成混排
		nl := "\n"
		if bytes.Contains(raw, []byte("\r\n")) {
			nl = "\r\n"
		}
		if nl != "\n" {
			code = strings.ReplaceAll(code, "\n", nl)
		}
		endMark := fmt.Sprintf("// Code from plugin '%s' end(%s)", uid, t.abbrev)
		block := nl + strings.Join([]string{t.markIndent + startMark, code, t.markIndent + endMark}, nl)
		at := pos + len(t.rootMark)
		text = text[:at] + block + text[at:]
		if err := os.WriteFile(target, []byte(text), 0o644); err != nil {
			return nil, err
		}
		injected = append(injected, t.key)
	}
	return injected, nil
}

// RemoveWebBootstrap 按 uid 标记从 main.ts / App.vue 移除插件注入的代码
func RemoveWebBootstrap(uid string, keys []string) error {
	_, webDir, err := filesystem.ResolveDir(config.Get().App.WebDir, webTop)
	if err != nil {
		return err
	}
	for _, key := range keys {
		t, ok := bootstrapTargetOf(key)
		if !ok {
			continue
		}
		startMark := fmt.Sprintf("// Code from plugin '%s' start(%s)", uid, t.abbrev)
		endMark := fmt.Sprintf("// Code from plugin '%s' end(%s)", uid, t.abbrev)
		target := filesystem.RewriteTop(t.path, webTop, webDir)
		raw, err := os.ReadFile(target)
		if err != nil {
			continue
		}
		text := string(raw)
		// 按带缩进的完整标记查找，移除时把标记行前的缩进一并吞掉
		si := strings.Index(text, t.markIndent+startMark)
		ei := strings.Index(text, t.markIndent+endMark)
		if si < 0 || ei < 0 || ei < si {
			continue
		}
		from := si
		if from > 0 && text[from-1] == '\n' {
			from--
			// 注入块跟随宿主使用了 CRLF 时，把 \r 一并吞掉，否则移除后会残留一个裸 \r
			if from > 0 && text[from-1] == '\r' {
				from--
			}
		}
		to := ei + len(t.markIndent+endMark)
		text = text[:from] + text[to:]
		if err := os.WriteFile(target, []byte(text), 0o644); err != nil {
			return err
		}
	}
	return nil
}

// trimBlankLines 去掉首尾的空行（含仅由空白构成的行的行尾 \r），保留其余内容原样
func trimBlankLines(s string) string {
	lines := strings.Split(s, "\n")
	start, end := 0, len(lines)
	for start < end && strings.TrimSpace(lines[start]) == "" {
		start++
	}
	for end > start && strings.TrimSpace(lines[end-1]) == "" {
		end--
	}
	return strings.Join(lines[start:end], "\n")
}
