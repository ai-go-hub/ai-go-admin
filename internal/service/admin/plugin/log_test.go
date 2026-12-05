package plugin

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"
)

// resetLogs 清空进程内日志缓冲：logs 是包级全局，测试之间必须隔离
func resetLogs() {
	logsMu.Lock()
	defer logsMu.Unlock()
	logs = map[string]*logBuffer{}
}

// newLogTest 切到临时工作目录并清空日志缓冲，返回后所有落盘都发生在临时目录
func newLogTest(t *testing.T) {
	t.Helper()
	resetLogs()
	t.Chdir(t.TempDir())
}

// loadRunLog 读取落盘快照并反序列化
func loadRunLog(t *testing.T, uid string) runLog {
	t.Helper()
	data, err := os.ReadFile(runLogFile(uid))
	if err != nil {
		t.Fatalf("读取日志快照失败: %v", err)
	}
	var r runLog
	if err := json.Unmarshal(data, &r); err != nil {
		t.Fatalf("解析日志快照失败: %v", err)
	}
	return r
}

// TestRunLogFile 日志快照落在 plugin/.logs/{uid}-run.json
func TestRunLogFile(t *testing.T) {
	if got, want := filepath.ToSlash(runLogFile("demo")), "plugin/.logs/demo-run.json"; got != want {
		t.Fatalf("runLogFile = %q, want %q", got, want)
	}
}

// TestStartLogResetsAndPersists 开新一轮日志：内存清空，且立即落盘一份 done=false 的快照
func TestStartLogResetsAndPersists(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	// 先造一轮"旧日志"，确认 startLog 会清掉
	startLog(uid)
	appendLog(uid, "旧日志")
	finishLog(uid, errors.New("旧错误"))

	startLog(uid)
	b := getLog(uid)
	b.mu.Lock()
	if b.seq != 0 || len(b.entries) != 0 || b.done || b.err != "" {
		t.Fatalf("startLog 后缓冲应清空，实际 seq=%d entries=%d done=%v err=%q", b.seq, len(b.entries), b.done, b.err)
	}
	b.mu.Unlock()

	r := loadRunLog(t, uid)
	if r.Seq != 0 || len(r.Entries) != 0 || r.Done || r.Err != "" {
		t.Fatalf("startLog 应先落盘空快照，实际 %+v", r)
	}
}

// TestAppendLogSeqAndTime appendLog 递增 seq、记录 15:04:05 时间戳
func TestAppendLogSeqAndTime(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	startLog(uid)
	for _, line := range []string{"第一行", "第二行", "第三行"} {
		appendLog(uid, line)
	}

	b := getLog(uid)
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.seq != 3 {
		t.Fatalf("seq 应为 3，实际 %d", b.seq)
	}
	wantLines := []string{"第一行", "第二行", "第三行"}
	gotLines := make([]string, 0, len(b.entries))
	timeRe := regexp.MustCompile(`^\d{2}:\d{2}:\d{2}$`)
	for i, e := range b.entries {
		gotLines = append(gotLines, e.Line)
		if e.Seq != int64(i+1) {
			t.Fatalf("第 %d 条 seq 应为 %d，实际 %d", i, i+1, e.Seq)
		}
		if !timeRe.MatchString(e.Time) {
			t.Fatalf("时间戳格式应为 15:04:05，实际 %q", e.Time)
		}
	}
	if !slices.Equal(gotLines, wantLines) {
		t.Fatalf("日志内容 = %v, want %v", gotLines, wantLines)
	}
}

// TestAppendLogThrottle 未达到「50 行 / 300ms」阈值时不写盘，内存照常累积
func TestAppendLogThrottle(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	startLog(uid) // startLog 自己落了一次空快照
	// 把 lastPersist 推到未来，保证后续 append 在「未达阈值」阶段一定不落盘
	b := getLog(uid)
	b.mu.Lock()
	b.dirtyLines = 0
	b.lastPersist = time.Now().Add(time.Hour)
	b.mu.Unlock()

	appendLog(uid, "未达阈值")
	if r := loadRunLog(t, uid); len(r.Entries) != 0 {
		t.Fatalf("未达阈值不应落盘，实际 %d 条", len(r.Entries))
	}
	b.mu.Lock()
	dirty := b.dirtyLines
	b.mu.Unlock()
	if dirty != 1 {
		t.Fatalf("未落盘时 dirtyLines 应累积为 1，实际 %d", dirty)
	}

	// 凑到阈值行数，下一次 append 必须整体落盘
	b.mu.Lock()
	b.dirtyLines = logPersistLines - 1
	b.mu.Unlock()
	appendLog(uid, "触发阈值")

	r := loadRunLog(t, uid)
	if len(r.Entries) != 2 {
		t.Fatalf("达到 %d 行应整体落盘为 2 条，实际 %d", logPersistLines, len(r.Entries))
	}
	if r.Entries[0].Line != "未达阈值" || r.Entries[1].Line != "触发阈值" {
		t.Fatalf("落盘内容不符: %+v", r.Entries)
	}
	if _, err := os.Stat(runLogFile(uid) + ".tmp"); !os.IsNotExist(err) {
		t.Fatal("落盘后不应残留 .tmp 临时文件")
	}
}

// TestFinishLogPersistsDoneAndErr 结束标记与错误原因必须落盘（重启后前端仍能拿到）
func TestFinishLogPersistsDoneAndErr(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	startLog(uid)
	appendLog(uid, "执行中")
	finishLog(uid, nil)
	r := loadRunLog(t, uid)
	if !r.Done || r.Err != "" {
		t.Fatalf("成功结束应 done=true 且无错误，实际 %+v", r)
	}

	startLog(uid)
	finishLog(uid, errors.New("go build 失败"))
	r = loadRunLog(t, uid)
	if !r.Done || r.Err != "go build 失败" {
		t.Fatalf("失败结束应落盘错误原因，实际 %+v", r)
	}
}

// TestReadLogIncremental 内存缓冲按 cursor 增量返回，并带上 done/err
func TestReadLogIncremental(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	startLog(uid)
	for _, line := range []string{"a", "b", "c"} {
		appendLog(uid, line)
	}

	got := readLog(uid, 0)
	if len(got.Entries) != 3 || got.Cursor != 3 || got.Done {
		t.Fatalf("全量读取结果不符: %+v", got)
	}
	if got := readLog(uid, 2); len(got.Entries) != 1 || got.Entries[0].Seq != 3 {
		t.Fatalf("cursor=2 应只返回第 3 条，实际 %+v", got)
	}
	if got := readLog(uid, 3); len(got.Entries) != 0 || got.Cursor != 3 {
		t.Fatalf("cursor 追平后不应返回条目，实际 %+v", got)
	}

	finishLog(uid, errors.New("失败"))
	got = readLog(uid, 3)
	if !got.Done || got.Err != "失败" {
		t.Fatalf("结束后应返回 done/err，实际 %+v", got)
	}
}

// TestReadLogFallsBackToDisk 进程内没有缓冲（air 重启后的新进程）时回落到落盘快照
func TestReadLogFallsBackToDisk(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	startLog(uid)
	appendLog(uid, "重启前 A 段")
	appendLog(uid, "重启前 B 段")
	finishLog(uid, nil)

	// 模拟新进程：内存缓冲消失
	resetLogs()

	got := readLog(uid, 0)
	if len(got.Entries) != 2 || got.Cursor != 2 || !got.Done {
		t.Fatalf("应从落盘快照恢复完整日志，实际 %+v", got)
	}
	if got.Entries[0].Line != "重启前 A 段" || got.Entries[1].Line != "重启前 B 段" {
		t.Fatalf("恢复内容不符: %+v", got.Entries)
	}
	if got := readLog(uid, 1); len(got.Entries) != 1 || got.Entries[0].Seq != 2 {
		t.Fatalf("落盘读取也应支持 cursor，实际 %+v", got)
	}
}

// TestReadLogMissingOrCorrupt 文件缺失/损坏时返回空结果，不报错也不 panic
func TestReadLogMissingOrCorrupt(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	if got := readLog(uid, 0); len(got.Entries) != 0 || got.Done || got.Cursor != 0 {
		t.Fatalf("无快照时应返回零值，实际 %+v", got)
	}

	if err := os.MkdirAll(filepath.FromSlash("plugin/.logs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runLogFile(uid), []byte("{不是 json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := readLog(uid, 0); len(got.Entries) != 0 || got.Done || got.Cursor != 0 {
		t.Fatalf("快照损坏时应返回零值，实际 %+v", got)
	}
}

// TestLogPerUIDIsolation 不同插件的缓冲与快照互不影响
func TestLogPerUIDIsolation(t *testing.T) {
	newLogTest(t)

	startLog("demo_a")
	appendLog("demo_a", "A 的日志")
	startLog("demo_b")
	appendLog("demo_b", "B 的日志")
	finishLog("demo_b", errors.New("B 失败")) // finishLog 强制落盘

	a := readLog("demo_a", 0)
	if len(a.Entries) != 1 || a.Entries[0].Line != "A 的日志" || a.Done {
		t.Fatalf("A 的日志被污染: %+v", a)
	}
	b := readLog("demo_b", 0)
	if len(b.Entries) != 1 || b.Entries[0].Line != "B 的日志" || !b.Done || b.Err != "B 失败" {
		t.Fatalf("B 的日志不正确: %+v", b)
	}

	// A 的快照此时只有 startLog 那次空快照，不能带上 B 的 done/err
	if r := loadRunLog(t, "demo_a"); len(r.Entries) != 0 || r.Done || r.Err != "" {
		t.Fatalf("A 的落盘快照被 B 污染: %+v", r)
	}
	finishLog("demo_a", nil)
	if r := loadRunLog(t, "demo_a"); len(r.Entries) != 1 || r.Entries[0].Line != "A 的日志" || !r.Done {
		t.Fatalf("A 结束后应落盘自己的日志与 done: %+v", r)
	}
}

// TestAppendLogConcurrent 并发追加时 seq 不重复、不丢行（配合 -race 检查锁）
func TestAppendLogConcurrent(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	startLog(uid)
	const workers, perWorker = 8, 20
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := range perWorker {
				appendLog(uid, "w"+strconv.Itoa(w)+"-"+strconv.Itoa(i))
			}
		}(w)
	}
	wg.Wait()

	b := getLog(uid)
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.entries) != workers*perWorker || b.seq != int64(workers*perWorker) {
		t.Fatalf("并发追加后应有 %d 条，实际 entries=%d seq=%d", workers*perWorker, len(b.entries), b.seq)
	}
	seen := make([]bool, b.seq+1)
	for _, e := range b.entries {
		if e.Seq < 1 || e.Seq > b.seq || seen[e.Seq] {
			t.Fatalf("seq 重复或越界: %d", e.Seq)
		}
		seen[e.Seq] = true
	}
}

// TestPersistFailureIsSilent 落盘失败不 panic、不重置节流计数，读取回落时返回零值
func TestPersistFailureIsSilent(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	// 用普通文件占住日志目录路径，让 MkdirAll 必然失败
	if err := os.MkdirAll("plugin", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.FromSlash("plugin/.logs"), []byte("not a dir"), 0o644); err != nil {
		t.Fatal(err)
	}

	startLog(uid)
	appendLog(uid, "写入失败")

	b := getLog(uid)
	b.mu.Lock()
	dirty := b.dirtyLines
	b.mu.Unlock()
	if dirty == 0 {
		t.Fatal("落盘失败时 dirtyLines 不应被重置，下一条日志应立即重试")
	}
	if _, err := os.Stat(filepath.FromSlash("plugin/.logs/demo-run.json")); !os.IsNotExist(err) {
		t.Fatal("日志目录不可用时不应产生快照文件")
	}
	if got := readLog(uid, 0); len(got.Entries) != 1 || got.Cursor != 1 {
		t.Fatalf("内存缓冲仍应可读，实际 %+v", got)
	}
}

// TestPersistWriteAndRenameFailure 落盘在「写临时文件」「改名」两处失败时同样静默，
// 且不重置节流计数——保证下一条日志立即重试，而不是静默到本轮结束。
func TestPersistWriteAndRenameFailure(t *testing.T) {
	const uid = "demo"

	t.Run("临时文件写入失败", func(t *testing.T) {
		newLogTest(t)
		if err := os.MkdirAll(filepath.FromSlash("plugin/.logs/"+uid+"-run.json.tmp"), 0o755); err != nil {
			t.Fatal(err)
		}

		startLog(uid)
		appendLog(uid, "写入失败")

		b := getLog(uid)
		b.mu.Lock()
		dirty := b.dirtyLines
		b.mu.Unlock()
		if dirty == 0 {
			t.Fatal("写临时文件失败时不应重置 dirtyLines")
		}
		if _, err := os.Stat(runLogFile(uid)); !os.IsNotExist(err) {
			t.Fatal("临时文件写入失败时不应产生快照文件")
		}
	})

	t.Run("改名失败", func(t *testing.T) {
		newLogTest(t)
		// 目标路径被目录占用，rename 必然失败（临时文件会残留）
		if err := os.MkdirAll(runLogFile(uid), 0o755); err != nil {
			t.Fatal(err)
		}

		startLog(uid)
		appendLog(uid, "改名失败")

		b := getLog(uid)
		b.mu.Lock()
		dirty := b.dirtyLines
		b.mu.Unlock()
		if dirty == 0 {
			t.Fatal("改名失败时不应重置 dirtyLines")
		}
		if _, err := os.Stat(runLogFile(uid) + ".tmp"); err != nil {
			t.Fatalf("改名失败后临时文件应保留以便排查: %v", err)
		}
	})
}

// TestReopenLogContinuesSeq 安装窗口结束后服务被 air 重建、内存缓冲丢失，
// 初始化续写日志时必须从落盘快照续上序号，否则前端游标已领先，新行会被增量过滤掉
func TestReopenLogContinuesSeq(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	// A 段：两行日志后收尾
	startLog(uid)
	appendLog(uid, "备份文件 ...")
	appendLog(uid, "预编译校验 ...")
	finishLog(uid, nil)
	cursor := readLog(uid, 0).Cursor // 前端此刻的游标 = 2

	// 模拟 air 重建后的新进程：内存缓冲没了，只有落盘快照
	resetLogs()

	reopenLog(uid)
	appendLog(uid, "执行数据库迁移 ...")
	appendLog(uid, "🎉 初始化完成，插件已安装并启用")

	got := readLog(uid, cursor)
	if len(got.Entries) != 2 {
		t.Fatalf("续写的两行应可见，实际 %+v", got)
	}
	if got.Entries[0].Seq != 3 || got.Entries[1].Seq != 4 {
		t.Fatalf("序号应从落盘快照续上（3、4），实际 %d、%d", got.Entries[0].Seq, got.Entries[1].Seq)
	}
	if got.Cursor != 4 || got.Done {
		t.Fatalf("续写后 cursor 应为 4 且未结束，实际 %+v", got)
	}

	// A 段的两行仍在快照里，新缓冲继承后从头读能看全
	all := readLog(uid, 0)
	if len(all.Entries) != 4 {
		t.Fatalf("新缓冲应继承 A 段的 2 行并含续写的 2 行，实际 %+v", all.Entries)
	}
	if all.Entries[0].Line != "备份文件 ..." || all.Entries[3].Line != "🎉 初始化完成，插件已安装并启用" {
		t.Fatalf("继承内容不符: %+v", all.Entries)
	}
}

func TestResetLog(t *testing.T) {
	newLogTest(t)
	const uid = "demo"

	startLog(uid)
	appendLog(uid, "上一轮日志")
	finishLog(uid, errors.New("上一轮失败"))
	if got := readLog(uid, 0); !got.Done || got.Err != "上一轮失败" {
		t.Fatalf("前置条件不成立: %+v", got)
	}

	resetLog(uid)

	// 内存缓冲必须被丢弃：否则 readLog 仍会读到期盼已作废的 done=true
	logsMu.Lock()
	_, cached := logs[uid]
	logsMu.Unlock()
	if cached {
		t.Fatal("resetLog 后内存缓冲应被移除")
	}

	got := readLog(uid, 0)
	if len(got.Entries) != 0 || got.Done || got.Cursor != 0 || got.Err != "" {
		t.Fatalf("resetLog 后应读到空快照，实际 %+v", got)
	}
	if r := loadRunLog(t, uid); r.Done || len(r.Entries) != 0 || r.Seq != 0 {
		t.Fatalf("落盘快照应被清空，实际 %+v", r)
	}

	// 新一轮由执行者 startLog 开启，seq 重新从 1 开始
	startLog(uid)
	appendLog(uid, "新一轮")
	if got := readLog(uid, 0); len(got.Entries) != 1 || got.Entries[0].Seq != 1 || got.Done {
		t.Fatalf("新一轮日志不正确: %+v", got)
	}
}
