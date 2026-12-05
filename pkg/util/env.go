package util

import (
	"os"
	"os/exec"
	"time"
)

// bootAt 进程启动时刻（Unix 毫秒），可作为本次进程的标识
var bootAt = time.Now().UnixMilli()

// BootAt 返回当前进程启动时刻（Unix 毫秒）
func BootAt() int64 {
	return bootAt
}

// InSourceTree 判断当前工作目录是否为项目源码树根。
//
// 判据是 go.mod 存在：源码树是「可写源码 / 可编译」的前提，而编译后的单文件部署
// 通常只有可执行文件与运行数据（plugin/、static/upload、.env.yaml），没有 go.mod。
// 需要改动源码的操作（如 migrate create）应先据此拒绝，而不是在错误的目录里建出假目录树。
func InSourceTree() bool {
	info, err := os.Stat("go.mod")
	return err == nil && !info.IsDir()
}

// HasGoToolchain 判断本机是否可调用 go 命令。
//
// 在线安装插件要执行 go get / go mod tidy / go build，缺工具链时这些操作必然失败，
// 提前探测可以把「一堆路径与 exec 错误」换成一句可读的提示。
func HasGoToolchain() bool {
	_, err := exec.LookPath("go")
	return err == nil
}

// LocalEnv 判断当前是否具备本地开发环境能力：既是源码树根，又有 Go 工具链。
//
// 注意它回答的是「能否在本机安装/编译插件、创建迁移文件等」，与 gin 的 debug/release
// 运行模式无关，也不代表接口是否对外提供服务。
func LocalEnv() bool {
	return InSourceTree() && HasGoToolchain()
}
