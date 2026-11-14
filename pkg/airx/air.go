package airx

import "os"

// Pause 挂起 air 热重载进程，暂停期间写入代码不会触发重编译重启
func Pause() {
	if pid, ok := AirPID(); ok {
		pauseProcess(pid)
	}
}

// Resume 恢复 air 热重载进程
func Resume() {
	if pid, ok := AirPID(); ok {
		resumeProcess(pid)
	}
}

// EnsureRebuild 主动制造一次写入事件，让 air 重新编译。
//
// 用于变更落在 air 监视范围之外的场景（例如运行期新建的目录，watcher 不会为其补挂监视）。
// 实现是把本包源文件原样写回：内容零改动，只产生事件。
func EnsureRebuild() error {
	const self = "pkg/airx/air.go"
	data, err := os.ReadFile(self)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.WriteFile(self, data, 0o644)
}
