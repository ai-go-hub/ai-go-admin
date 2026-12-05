// 此嵌套 go.mod 让 Go 工具链从根模块遍历时跳过本子树，避免插件包内保留的
// Go 源码副本被 go build ./... 或 go mod tidy 重复编译、误纳入依赖解析。
module github.com/ai-go-hub/ai-go-admin/plugin

go 1.27.0
