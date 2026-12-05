package plugin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	pluginx "github.com/ai-go-hub/ai-go-admin/internal/infra/plugin"
)

// LogEntry 一条命令执行日志
type LogEntry struct {
	Seq  int64  `json:"seq"`
	Line string `json:"line"`
	Time string `json:"time"`
}

// runLog 一轮操作的日志快照，落盘到 plugin/.logs/{uid}-run.json。
//
// 安装/卸载会改写宿主文件并触发 air 重建，服务进程随之重启；日志若只在内存里，
// 重启后前端轮询拿不到 done，会一直转到超时。done 与 entries 必须落盘，
// 让「重启」不再等于「操作结果丢失」。
type runLog struct {
	Seq     int64      `json:"seq"`
	Entries []LogEntry `json:"entries"`
	Done    bool       `json:"done"`
	Err     string     `json:"err,omitempty"`
}

// runLogFile 单插件最近一轮操作的日志快照文件（.logs 不会被 List 当成插件）
func runLogFile(uid string) string {
	return filepath.Join(pluginx.LogDir, uid+"-run.json")
}

const (
	// 日志落盘节流：appendLog 若每行都重写整个日志文件，pnpm / go 这种动辄上百行的输出
	// 会把磁盘写放大几十倍。这里按「条数 或 时间」合并写盘。
	// startLog / finishLog 始终强制落盘，所以服务重启后仍能拿到 done 与失败原因；
	// 只有进程被强杀时，最后几行（≤ logPersistLines 行或 logPersistInterval 内）可能没落盘。
	logPersistLines    = 50
	logPersistInterval = 300 * time.Millisecond
)

// logBuffer 单插件一轮安装/禁用/卸载的日志缓冲（内存，按 uid 隔离）
type logBuffer struct {
	uid     string
	mu      sync.Mutex
	seq     int64
	entries []LogEntry
	done    bool
	err     string

	// 落盘节流状态，只在持有 mu 时读写
	lastPersist time.Time
	dirtyLines  int
}

var (
	logsMu sync.Mutex
	logs   = map[string]*logBuffer{}
)

// getLog 取当前进程内的日志缓冲；不存在时用落盘快照初始化。
// 为什么要继承快照：安装 A 段（air 暂停窗口内）结束后 finishLog 落盘、服务随即被 air 重建，
// 初始化（B 段）在新进程里接着往同一份日志追加。若新缓冲从空开始，序号会退回 1，
// 前端游标已经领先 → 新行被增量过滤；条目也丢了，中途重开的弹窗看不到前半段。
func getLog(uid string) *logBuffer {
	logsMu.Lock()
	defer logsMu.Unlock()
	b, ok := logs[uid]
	if !ok {
		b = loadBuffer(uid)
		logs[uid] = b
	}
	return b
}

// loadBuffer 用落盘快照初始化内存缓冲；文件缺失或损坏时返回空缓冲
func loadBuffer(uid string) *logBuffer {
	b := &logBuffer{uid: uid}
	data, err := os.ReadFile(runLogFile(uid))
	if err != nil {
		return b
	}
	var r runLog
	if err := json.Unmarshal(data, &r); err != nil {
		return b
	}
	b.seq = r.Seq
	b.entries = r.Entries
	b.done = r.Done
	b.err = r.Err
	b.lastPersist = time.Now()
	return b
}

// startLog 开始一轮操作，清空旧日志并落盘
func startLog(uid string) {
	b := getLog(uid)
	b.mu.Lock()
	b.seq = 0
	b.entries = nil
	b.done = false
	b.err = ""
	b.persist()
	b.mu.Unlock()
}

// reopenLog 续写一份已经收尾（done=true）的日志：保留已有条目与序号，只把 done 置回 false。
//
// 供初始化使用：安装 A 段（air 暂停窗口内）结束时 finishLog 已把日志标成完成，
// 前端据此触发初始化；初始化接着往同一份日志里追加，前端不必重置游标就能看到
// 迁移与钩子的执行过程。序号必须连续，否则前端的增量游标会把新行全部过滤掉。
func reopenLog(uid string) {
	b := getLog(uid)
	b.mu.Lock()
	b.done = false
	b.err = ""
	b.persist()
	b.mu.Unlock()
}

// resetLog 作废上一轮日志：丢弃内存缓冲并落盘一份空的 done=false 快照。
//
// 供「异步操作的接口层」使用：接口返回后前端会立刻打开进度弹窗轮询，若不清掉上一轮的
// done=true，弹窗会秒判「已完成」。它只表示上一轮结果作废，不表示新一轮已经开始——
// 真正的开启由执行者进入流程时调 startLog。
func resetLog(uid string) {
	logsMu.Lock()
	delete(logs, uid)
	logsMu.Unlock()

	b := &logBuffer{uid: uid}
	b.mu.Lock()
	b.persist()
	b.mu.Unlock()
}

// appendLog 追加一行日志（按条数 / 时间节流落盘，见 logPersistLines）
func appendLog(uid, line string) {
	b := getLog(uid)
	b.mu.Lock()
	b.seq++
	b.entries = append(b.entries, LogEntry{Seq: b.seq, Line: line, Time: time.Now().Format("15:04:05")})
	b.dirtyLines++
	if b.dirtyLines >= logPersistLines || time.Since(b.lastPersist) >= logPersistInterval {
		b.persist()
	}
	b.mu.Unlock()
}

// finishLog 标记本轮结束（err 非空表示失败）
func finishLog(uid string, err error) {
	b := getLog(uid)
	b.mu.Lock()
	b.done = true
	if err != nil {
		b.err = err.Error()
	}
	b.persist()
	b.mu.Unlock()
}

// persist 把当前缓冲写盘（调用方必须持有 b.mu）。
// 先写临时文件再 rename，避免读到写了一半的 json。
// 只有整条写成功才重置节流计数：写失败时下一条日志会立即重试，不会一直静默到本轮结束。
func (b *logBuffer) persist() {
	data, err := json.Marshal(runLog{Seq: b.seq, Entries: b.entries, Done: b.done, Err: b.err})
	if err != nil {
		return
	}
	if err := os.MkdirAll(pluginx.LogDir, 0o755); err != nil {
		return
	}
	path := runLogFile(b.uid)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, path); err != nil {
		return
	}
	b.dirtyLines = 0
	b.lastPersist = time.Now()
}

// ReadLogResult 增量日志读取结果
type ReadLogResult struct {
	Entries []LogEntry `json:"entries"`
	Cursor  int64      `json:"cursor"`
	Done    bool       `json:"done"`
	Err     string     `json:"error,omitempty"`
}

// readLog 返回 seq > cursor 的增量日志。
// 当前进程没有该插件的运行缓冲时（多半是 air 重建导致服务刚重启），回落到落盘快照，
// 这样前端仍能拿到 done 与完整日志，而不是永远 done=false 的空结果。
func readLog(uid string, cursor int64) ReadLogResult {
	logsMu.Lock()
	b, ok := logs[uid]
	logsMu.Unlock()
	if ok {
		b.mu.Lock()
		defer b.mu.Unlock()
		return readBuffer(b, cursor)
	}
	return readRunLog(uid, cursor)
}

// readBuffer 从内存缓冲增量读取（调用方必须持有 b.mu）
func readBuffer(b *logBuffer, cursor int64) ReadLogResult {
	out := ReadLogResult{Cursor: b.seq, Done: b.done, Err: b.err}
	for _, e := range b.entries {
		if e.Seq > cursor {
			out.Entries = append(out.Entries, e)
		}
	}
	return out
}

// readRunLog 从落盘快照增量读取；文件不存在或损坏时返回空结果
func readRunLog(uid string, cursor int64) ReadLogResult {
	data, err := os.ReadFile(runLogFile(uid))
	if err != nil {
		return ReadLogResult{}
	}
	var r runLog
	if err := json.Unmarshal(data, &r); err != nil {
		return ReadLogResult{}
	}
	out := ReadLogResult{Cursor: r.Seq, Done: r.Done, Err: r.Err}
	for _, e := range r.Entries {
		if e.Seq > cursor {
			out.Entries = append(out.Entries, e)
		}
	}
	return out
}
