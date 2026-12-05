package plugin

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestNormalizeVersion 验证版本号归一化：v1.0.0 与 1.0.0 两种写法统一为 v1.0.0
func TestNormalizeVersion(t *testing.T) {
	cases := []struct{ in, want string }{
		{"", ""},
		{"1.0.0", "v1.0.0"},
		{"v1.0.0", "v1.0.0"},
		{" V1.0.0 ", "v1.0.0"},
		{"V1.0.0", "v1.0.0"},
		{"1.0.0-beta", "v1.0.0-beta"},
		{"v2.1.0", "v2.1.0"},
	}
	for _, c := range cases {
		if got := NormalizeVersion(c.in); got != c.want {
			t.Errorf("NormalizeVersion(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// writeInfoFile 在临时项目根下写入 plugin/{uid}/info.yaml
func writeInfoFile(t *testing.T, uid, content string) string {
	t.Helper()
	dir := filepath.Join(RootDir, uid)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, InfoFileName)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// TestStateName 验证九个状态码都能映射到中文名，未知状态有兜底
func TestStateName(t *testing.T) {
	cases := []struct {
		state int
		want  string
	}{
		{StateUninstalled, "未安装"},
		{StateInstalled, "已安装"},
		{StateConflictPending, "冲突待处理"},
		{StateDirectoryOccupied, "目录被占用"},
		{StateDisabled, "已禁用"},
		{StateRebuilding, "重启中"},
		{StateInstalling, "初始化中"},
		{StateFailed, "初始化失败"},
		{99, "未知状态"},
	}
	for _, c := range cases {
		if got := StateName(c.state); got != c.want {
			t.Errorf("StateName(%d) = %q, want %q", c.state, got, c.want)
		}
	}
}

// TestLoadInfo 验证 info.yaml 读取：字段解析、版本归一化、UID 缺省取目录名，
// 以及文件缺失、YAML 非法两种错误。
func TestLoadInfo(t *testing.T) {
	t.Chdir(t.TempDir())

	t.Run("正常读取并归一化", func(t *testing.T) {
		writeInfoFile(t, "demo", "title: 演示\nintro: 简介\nauthor: me\nversion: 1.2.3\nstate: 2\nphase: migrating\nfrom_version: v1.0.0\n")
		info, err := LoadInfo("demo")
		if err != nil {
			t.Fatalf("LoadInfo 失败: %v", err)
		}
		if info.UID != "demo" {
			t.Errorf("UID 缺省应取目录名，got %q", info.UID)
		}
		if info.Title != "演示" || info.Author != "me" {
			t.Errorf("字段解析不符: %+v", info)
		}
		if info.Version != "v1.2.3" {
			t.Errorf("Version 应归一化为 v1.2.3，got %q", info.Version)
		}
		if info.State != StateDisabled || info.Phase != PhaseMigrating {
			t.Errorf("state/phase 解析不符: %+v", info)
		}
		if info.FromVersion != "v1.0.0" {
			t.Errorf("FromVersion = %q", info.FromVersion)
		}
	})

	t.Run("保留已声明的 UID", func(t *testing.T) {
		writeInfoFile(t, "dir_uid", "uid: real_uid\nstate: 1\n")
		info, err := LoadInfo("dir_uid")
		if err != nil {
			t.Fatal(err)
		}
		if info.UID != "real_uid" {
			t.Errorf("UID = %q, want real_uid", info.UID)
		}
	})

	t.Run("文件缺失", func(t *testing.T) {
		_, err := LoadInfo("nope")
		if err == nil {
			t.Fatal("应返回错误")
		}
		if !strings.Contains(err.Error(), InfoFileName) {
			t.Errorf("错误信息应提到 %s: %v", InfoFileName, err)
		}
	})

	t.Run("YAML 非法", func(t *testing.T) {
		writeInfoFile(t, "broken", "title: [未闭合\n")
		_, err := LoadInfo("broken")
		if err == nil {
			t.Fatal("应返回错误")
		}
		if !strings.Contains(err.Error(), "解析") {
			t.Errorf("错误信息应说明解析失败: %v", err)
		}
	})
}

// TestSaveInfo 验证原子写入：目录自动创建、UpdatedAt 落盘、可读回，且不残留 .tmp
func TestSaveInfo(t *testing.T) {
	t.Chdir(t.TempDir())

	info := &Info{UID: "demo", Title: "演示", Version: "v1.0.0", State: StateInstalled}
	if err := SaveInfo("demo", info); err != nil {
		t.Fatalf("SaveInfo: %v", err)
	}
	if info.UpdatedAt == "" {
		t.Error("UpdatedAt 应被写入")
	}
	if _, err := time.Parse("2006-01-02 15:04:05", info.UpdatedAt); err != nil {
		t.Errorf("UpdatedAt 不是 2006-01-02 15:04:05 格式: %q: %v", info.UpdatedAt, err)
	}

	path := filepath.Join(PluginDir("demo"), InfoFileName)
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("info.yaml 未落盘: %v", err)
	}
	if _, err := os.Stat(path + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("不应残留临时文件: %v", err)
	}

	back, err := LoadInfo("demo")
	if err != nil {
		t.Fatal(err)
	}
	if back.Title != "演示" || back.State != StateInstalled || back.Phase != "" {
		t.Errorf("读回内容不符: %+v", back)
	}

	// 覆盖已有文件同样应成功（Windows 上走 replaceFile 的删除后改名分支）
	if err := SaveInfo("demo", &Info{UID: "demo", Title: "演示2", State: StateFailed}); err != nil {
		t.Fatalf("覆盖写入失败: %v", err)
	}
	back, err = LoadInfo("demo")
	if err != nil {
		t.Fatal(err)
	}
	if back.Title != "演示2" || back.State != StateFailed {
		t.Errorf("覆盖后内容不符: %+v", back)
	}
}

// TestSaveInfoOmitsEmptyRuntimeFields 验证运行期字段为空时不写入 info.yaml：
// 阶段/错误/初始化类型/来源版本在任务完成后应从文件中消失，而不是留下空字符串。
func TestSaveInfoOmitsEmptyRuntimeFields(t *testing.T) {
	t.Chdir(t.TempDir())

	if err := SaveInfo("demo", &Info{UID: "demo", Title: "演示", Version: "v1.0.0", State: StateInstalled}); err != nil {
		t.Fatalf("SaveInfo: %v", err)
	}
	path := filepath.Join(PluginDir("demo"), InfoFileName)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"phase:", "error:", "initialize_operation:", "from_version:"} {
		if strings.Contains(string(raw), key) {
			t.Errorf("空值字段 %s 不应写入 info.yaml，实际内容:\n%s", key, raw)
		}
	}

	// 有值时仍应正常写回
	if err := SaveInfo("demo", &Info{
		UID: "demo", Title: "演示", Version: "v1.0.0", State: StateRebuilding,
		Phase: PhaseHook, Error: "x", InitializeOperation: InitOperationUpdate, FromVersion: "v0.9.0",
	}); err != nil {
		t.Fatalf("SaveInfo: %v", err)
	}
	raw, err = os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"phase: hook", "error: x", "initialize_operation: update", "from_version: v0.9.0"} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("有值字段 %q 应写入 info.yaml，实际内容:\n%s", key, raw)
		}
	}
}

// TestMutate 验证「读取-修改-写回」：成功落盘、回调报错不写盘、文件缺失直接失败
func TestMutate(t *testing.T) {
	t.Chdir(t.TempDir())
	writeInfoFile(t, "demo", "uid: demo\nstate: 4\nphase: ''\n")

	got, err := Mutate("demo", func(i *Info) error {
		i.State = StateInstalling
		i.Phase = PhaseHook
		return nil
	})
	if err != nil {
		t.Fatalf("Mutate: %v", err)
	}
	if got.State != StateInstalling || got.Phase != PhaseHook {
		t.Errorf("返回值未反映修改: %+v", got)
	}
	back, err := LoadInfo("demo")
	if err != nil {
		t.Fatal(err)
	}
	if back.State != StateInstalling || back.Phase != PhaseHook {
		t.Errorf("修改未落盘: %+v", back)
	}

	// 回调返回错误时不写盘，原状态保持不变
	_, err = Mutate("demo", func(i *Info) error {
		i.State = StateFailed
		return errors.New("boom")
	})
	if err == nil {
		t.Fatal("回调报错时 Mutate 应返回错误")
	}
	back, err = LoadInfo("demo")
	if err != nil {
		t.Fatal(err)
	}
	if back.State != StateInstalling {
		t.Errorf("回调失败不应写盘，got state=%d", back.State)
	}

	if _, err := Mutate("nope", func(i *Info) error { return nil }); err == nil {
		t.Error("文件缺失时应返回错误")
	}
}

// TestList 验证目录扫描：缺失目录返回空、跳过 backups / 隐藏目录 / 普通文件、
// 缺 info.yaml 的目录标记为 DirectoryOccupied，结果按 uid 升序。
func TestList(t *testing.T) {
	t.Chdir(t.TempDir())

	list, err := List()
	if err != nil {
		t.Fatalf("插件目录不存在时应返回空列表: %v", err)
	}
	if len(list) != 0 {
		t.Errorf("应返回空列表，got %d", len(list))
	}

	writeInfoFile(t, "b_plugin", "uid: b_plugin\ntitle: B\nstate: 1\n")
	writeInfoFile(t, "a_plugin", "uid: a_plugin\ntitle: A\nstate: 2\n")
	if err := os.MkdirAll(filepath.Join(RootDir, "noinfo"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(BackupsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(RootDir, ".hidden"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(RootDir, "plain.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	list, err = List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 3 {
		t.Fatalf("应返回 3 项（a_plugin / b_plugin / noinfo），got %d: %+v", len(list), list)
	}
	if list[0].UID != "a_plugin" || list[1].UID != "b_plugin" || list[2].UID != "noinfo" {
		t.Errorf("应按 uid 升序: %s, %s, %s", list[0].UID, list[1].UID, list[2].UID)
	}
	if list[2].State != StateDirectoryOccupied || list[2].Title != "noinfo" || list[2].Error == "" {
		t.Errorf("缺 info.yaml 的目录应标记 DirectoryOccupied: %+v", list[2])
	}
}

// TestIsEnabled 验证可用状态判定：仅 Installed 为真，其它状态与缺失均为假
func TestIsEnabled(t *testing.T) {
	t.Chdir(t.TempDir())

	writeInfoFile(t, "on", "uid: on\nstate: 1\n")
	if !IsEnabled("on") {
		t.Error("Installed 应返回 true")
	}

	writeInfoFile(t, "off", "uid: off\nstate: 6\n")
	if IsEnabled("off") {
		t.Error("Failed 应返回 false")
	}

	if IsEnabled("missing") {
		t.Error("info.yaml 缺失应返回 false")
	}
}

// TestWriteFileAtomic 验证原子写入覆盖已有文件且不残留 .tmp
func TestWriteFileAtomic(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "x.txt")
	if err := os.WriteFile(p, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeFileAtomic(p, []byte("new"), 0o644); err != nil {
		t.Fatalf("writeFileAtomic: %v", err)
	}
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != "new" {
		t.Errorf("内容 = %q, want new", data)
	}
	if _, err := os.Stat(p + ".tmp"); !os.IsNotExist(err) {
		t.Errorf("不应残留临时文件: %v", err)
	}
}
