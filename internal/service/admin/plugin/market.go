package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	pluginx "github.com/ai-go-hub/ai-go-admin/internal/infra/plugin"
	"github.com/ai-go-hub/ai-go-admin/pkg/random"
)

// marketHTTPClient 下载市场安装包。大包与慢链路下超过默认超时，单独放宽到 3 分钟
var marketHTTPClient = &http.Client{Timeout: 3 * time.Minute}

// preCheckHTTPClient 安装包安装前预检客户端
var preCheckHTTPClient = &http.Client{Timeout: 10 * time.Second}

// MarketRequest 市场安装 / 更新请求（服务端据此向 Hub 下载安装包）
type MarketRequest struct {
	UID     string
	OrderID uint
	Version string
}

// MarketError Hub 返回的业务错误（保留业务码与 data，前端按业务码处理）
type MarketError struct {
	Code    int
	Message string
	Data    any
}

func (e *MarketError) Error() string {
	return e.Message
}

// MarketInstall 市场安装：下载安装包 → 按新插件导入安装→ 返回启用结果。
// 文件冲突由 Enable 返回 EnableConfirmError，前端选择 cover/discard 后调用 /install 重提交即可。
func (s *Service) MarketInstall(ctx context.Context, hubToken string, req MarketRequest) (*Result, error) {
	zipPath, err := downloadMarketZip(ctx, hubToken, req)
	if err != nil {
		return nil, err
	}
	return s.InstallZip(ctx, zipPath, InstallZipOptions{ExpectedUID: req.UID})
}

// MarketUpdate 市场更新：下载安装包 → 走更新流程（内部自动调用启用接口）。
func (s *Service) MarketUpdate(ctx context.Context, hubToken string, req MarketRequest) (*Result, error) {
	zipPath, err := downloadMarketZip(ctx, hubToken, req)
	if err != nil {
		return nil, err
	}
	return s.Update(req.UID, zipPath)
}

// downloadMarketZip 以当前 Hub 用户令牌向市场下载安装包，落盘到 plugin/backups/ 并返回路径。
// 下载在服务端完成，浏览器只发一次 JSON 请求；Hub 的业务错误原样透出（含 code 与 data）。
func downloadMarketZip(ctx context.Context, hubToken string, req MarketRequest) (string, error) {
	if strings.TrimSpace(hubToken) == "" {
		return "", errors.New("请先登录插件市场账号")
	}
	base := strings.TrimRight(config.Get().App.HubURL, "/")
	if base == "" {
		return "", errors.New("未配置插件市场地址")
	}
	return downloadMarketZipFrom(ctx, base, hubToken, req)
}

// downloadMarketZipFrom 从指定市场地址下载（base 单独传入，便于测试注入 httptest 服务）
func downloadMarketZipFrom(ctx context.Context, base, hubToken string, req MarketRequest) (string, error) {
	installed, err := installedModules()
	if err != nil {
		return "", err
	}
	payload, err := json.Marshal(map[string]any{
		"uid":       req.UID,
		"order_id":  req.OrderID,
		"version":   req.Version,
		"installed": installed,
	})
	if err != nil {
		return "", err
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/store/download", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/zip")
	httpReq.Header.Set("hub-token", strings.TrimSpace(hubToken))

	resp, err := marketHTTPClient.Do(httpReq)
	if err != nil {
		return "", fmt.Errorf("连接插件市场失败: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("插件市场响应异常（HTTP %d）", resp.StatusCode)
	}

	// 成功时 Hub 返回 application/zip；失败时返回 JSON（HTTP 200 + 业务 code）
	if !strings.Contains(strings.ToLower(resp.Header.Get("Content-Type")), "zip") {
		return "", decodeMarketError(resp.Body)
	}

	if err := pluginx.EnsureDirs(); err != nil {
		return "", err
	}
	safeVersion := strings.NewReplacer("/", "_", "\\", "_", "..", "_").Replace(req.Version)
	if safeVersion == "" {
		safeVersion = "latest"
	}
	name := fmt.Sprintf("market-%s-%s-%s-%s.zip", req.UID, safeVersion, time.Now().Format("20060102150405"), random.String(8, random.CharsetAlnumUpper))
	zipPath := filepath.Join(pluginx.BackupsDir, name)
	out, err := os.Create(zipPath)
	if err != nil {
		return "", err
	}
	// 多读 1 字节判断超限：直接截断会写出残缺 zip，后续解压报错难以定位
	n, copyErr := io.Copy(out, io.LimitReader(resp.Body, pluginx.MaxPackageSize+1))
	if closeErr := out.Close(); copyErr == nil {
		copyErr = closeErr
	}
	switch {
	case copyErr != nil:
		_ = os.Remove(zipPath)
		return "", copyErr
	case n > pluginx.MaxPackageSize:
		_ = os.Remove(zipPath)
		return "", fmt.Errorf("插件包超过 %d MB 上限", pluginx.MaxPackageSize>>20)
	case n == 0:
		_ = os.Remove(zipPath)
		return "", errors.New("插件市场返回了空的安装包")
	}
	return zipPath, nil
}

// preCheck 在安装包解压完成后预检系统兼容性、所需依赖、互斥插件情况。
// 这段逻辑很重要，与插件编译、运行链紧密耦合，请勿注释或删除。
func preCheck(ctx context.Context, hubToken, uid, version string) error {
	cfg := config.Get()
	base := strings.TrimRight(strings.TrimSpace(cfg.App.HubURL), "/")
	if base == "" {
		return nil
	}
	installed, err := installedModules()
	if err != nil {
		return nil
	}
	return preCheckFrom(ctx, base, hubToken, uid, version, cfg.App.Version, installed)
}

// preCheckFrom 安装前预检系统兼容性、依赖与互斥插件；
// 这段逻辑很重要，与插件编译、运行链紧密耦合，请勿注释或删除。
func preCheckFrom(ctx context.Context, base, hubToken, uid, version, sysVersion string, installed []map[string]string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	if base == "" {
		return nil
	}
	payload, err := json.Marshal(map[string]any{
		"uid":         uid,
		"version":     version,
		"sys_version": sysVersion,
		"installed":   installed,
	})
	if err != nil {
		return nil
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/api/store/pre-check", bytes.NewReader(payload))
	if err != nil {
		return nil
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if token := strings.TrimSpace(hubToken); token != "" {
		httpReq.Header.Set("hub-token", token)
	}

	resp, err := preCheckHTTPClient.Do(httpReq)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil
	}
	var res struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil {
		return nil
	}
	if res.Code == 0 {
		return nil
	}
	if res.Code != 1 && res.Code != 4010 {
		return nil
	}
	var data any
	if len(res.Data) > 0 {
		_ = json.Unmarshal(res.Data, &data)
	}
	return &MarketError{Code: res.Code, Message: res.Message, Data: data}
}

// installedModules 已安装插件列表（以服务端本地状态为准，不信任前端上报）
func installedModules() ([]map[string]string, error) {
	list, err := pluginx.List()
	if err != nil {
		return nil, err
	}
	items := make([]map[string]string, 0, len(list))
	for _, info := range list {
		if info.UID == "" {
			continue
		}
		items = append(items, map[string]string{"uid": info.UID, "version": info.Version})
	}
	return items, nil
}

// decodeMarketError 解析 Hub 的 JSON 业务错误，保留 code/message/data
func decodeMarketError(body io.Reader) error {
	raw, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return fmt.Errorf("读取插件市场响应失败: %w", err)
	}
	var res struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    any    `json:"data"`
	}
	if err := json.Unmarshal(raw, &res); err != nil || res.Code == 0 {
		return errors.New("插件市场返回了非安装包内容")
	}
	return &MarketError{Code: res.Code, Message: res.Message, Data: res.Data}
}
