// Package plugin 是插件钩子的编译入口。
//
// 安装器把插件自带的钩子文件按 1:1 复制到本目录（{uid}.go），由 cmd/serve 固定
// 空白导入一次，使插件实现进入二进制、其 init() 可在进程启动时完成生命周期钩子注册。
//
// 约定：
//   - 文件名固定为 {uid}.go（uid 与 info.yaml 一致），一个插件一个文件；
//   - 包内多个插件共享命名空间，所有顶层标识符必须带 uid 前缀，且禁止跨插件引用；
//   - 钩子实现请于 init() 内调用 pluginx.Register(uid, impl) 注册。
//
// 本文件是 stub，保证包始终存在（cmd/serve 无条件导入）。
package plugin
