package plugin

import (
	"testing"

	pluginx "github.com/ai-go-hub/ai-go-admin/internal/infra/plugin"
)

// TestBeginOperationClearsFailedState 禁用/启用开始前必须把上一轮遗留的失败态推进到处理中：
// 否则进度弹窗打开时读到 Failed + 旧 error，会误判成本轮失败并停止轮询
func TestBeginOperationClearsFailedState(t *testing.T) {
	newLogTest(t)
	const uid = "demo_failed_begin"
	if err := pluginx.SaveInfo(uid, &pluginx.Info{
		UID:     uid,
		Title:   "t",
		Version: "v1.0.0",
		State:   pluginx.StateFailed,
		Phase:   pluginx.PhaseFailed,
		Error:   "go build 失败",
	}); err != nil {
		t.Fatal(err)
	}

	if err := beginOperation(uid); err != nil {
		t.Fatalf("beginOperation: %v", err)
	}
	info, err := pluginx.LoadInfo(uid)
	if err != nil {
		t.Fatal(err)
	}
	if info.State != pluginx.StateRebuilding || info.Error != "" || info.Phase != "" {
		t.Fatalf("应推进到 Rebuilding 并清空 error/phase，实际 state=%d error=%q phase=%q", info.State, info.Error, info.Phase)
	}
}
