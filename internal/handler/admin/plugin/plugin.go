package plugin

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	"github.com/ai-go-hub/ai-go-admin/internal/infra/permission"
	pluginx "github.com/ai-go-hub/ai-go-admin/internal/infra/plugin"
	"github.com/ai-go-hub/ai-go-admin/internal/kit/httpx"
	"github.com/ai-go-hub/ai-go-admin/internal/middleware"
	svcPlugin "github.com/ai-go-hub/ai-go-admin/internal/service/admin/plugin"
	"github.com/ai-go-hub/ai-go-admin/pkg/random"
	"github.com/ai-go-hub/ai-go-admin/pkg/util"

	"github.com/gin-gonic/gin"
)

// Handler 插件管理控制器
type Handler struct {
	svc *svcPlugin.Service
}

// NewHandler 创建插件控制器实例
func NewHandler(svc *svcPlugin.Service) *Handler {
	return &Handler{svc: svc}
}

// RegisterRoutes 注册路由，写操作脱离常规权限系统，额外强制要求超管
func (h *Handler) RegisterRoutes(group *gin.RouterGroup) {
	group.POST("/list", middleware.AdminAuth(), middleware.AdminPermission(), h.List)
	group.POST("/install", middleware.AdminAuth(), middleware.AdminPermission(), h.Install)
	group.POST("/uninstall", middleware.AdminAuth(), middleware.AdminPermission(), h.Uninstall)
	group.POST("/upload", middleware.AdminAuth(), middleware.AdminPermission(), h.Upload)

	group.GET("/state", middleware.AdminAuth(), h.State)
	group.POST("/store-install", middleware.AdminAuth(), h.StoreInstall)
	group.POST("/store-update", middleware.AdminAuth(), h.StoreUpdate)
	group.POST("/enable", middleware.AdminAuth(), h.Enable)
	group.POST("/change-state", middleware.AdminAuth(), h.ChangeState)
	group.GET("/log", middleware.AdminAuth(), h.Log)
	group.POST("/initialize", middleware.AdminAuth(), h.Initialize)
}

// requireSuperAdmin 校验当前管理员为超级管理员
func requireSuperAdmin(c *gin.Context) bool {
	admin := middleware.GetAdmin(c)
	if admin == nil {
		httpx.Fail(c, httpx.WithCode(http.StatusUnauthorized), httpx.WithData(gin.H{"type": middleware.FlagNeedLogin}), httpx.WithMessage("未登录"))
		return false
	}
	ok, err := permission.New().IsSuperAdmin(c.Request.Context(), admin.ID)
	if err != nil || !ok {
		httpx.Fail(c, httpx.WithCode(http.StatusForbidden), httpx.WithMessage("仅超级管理员可进行此操作"))
		return false
	}
	return true
}

// checkPermission 校验权限节点，无权限时返回 false
func checkPermission(c *gin.Context, node []string) bool {
	admin := middleware.GetAdmin(c)
	if admin == nil {
		httpx.Fail(c, httpx.WithCode(http.StatusUnauthorized), httpx.WithData(gin.H{"type": middleware.FlagNeedLogin}), httpx.WithMessage("未登录"))
		return false
	}

	hasPermission, err := permission.New().Check(c.Request.Context(), admin.ID, node, "AND")
	if err != nil || !hasPermission {
		httpx.Fail(c, httpx.WithCode(http.StatusForbidden), httpx.WithMessage("无权限进行此操作"))
		return false
	}
	return true
}

// validUID 校验来自请求的插件标识：它会被拼进 plugin/{uid}/ 路径，
// 也可能作为迁移集合名写入版本表，必须在入口处拦截 ../ 与保留名
func validUID(c *gin.Context, uid string) bool {
	if uid == "" {
		httpx.Fail(c, httpx.WithMessage("参数错误: uid 不能为空"))
		return false
	}
	if err := pluginx.ValidateUID(uid); err != nil {
		httpx.Fail(c, httpx.WithMessage("参数错误: "+err.Error()))
		return false
	}
	return true
}

// List 已安装插件列表
func (h *Handler) List(c *gin.Context) {
	list, err := h.svc.List()
	if err != nil {
		httpx.Fail(c, httpx.WithMessage("读取插件列表失败: "+err.Error()))
		return
	}
	// local_env=false 时前端只展示列表、隐藏全部写操作按钮（编译后的单文件部署）
	httpx.Success(c, httpx.WithData(gin.H{"list": list, "local_env": util.LocalEnv(), "version": config.Get().App.Version}))
}

// State 单插件状态 + phase + error（初始化弹窗轮询）
func (h *Handler) State(c *gin.Context) {
	if !checkPermission(c, []string{"plugin/read"}) {
		return
	}
	uid := c.Query("uid")
	if !validUID(c, uid) {
		return
	}
	// files=1 时才核对用户改动（md5 扫描较重），供详情页按需拉取
	view, err := h.svc.State(uid, c.Query("files") == "1")
	if err != nil {
		httpx.Fail(c, httpx.WithMessage("读取插件状态失败: "+err.Error()))
		return
	}
	httpx.Success(c, httpx.WithData(view))
}

// saveUpload 把上传的 zip 保存到 plugin/backups/ 并返回路径（留档，不删除）
func saveUpload(c *gin.Context) (string, error) {
	fh, err := c.FormFile("file")
	if err != nil {
		return "", fmt.Errorf("缺少上传文件: %w", err)
	}
	if !strings.EqualFold(filepath.Ext(fh.Filename), ".zip") {
		return "", fmt.Errorf("仅支持 .zip 格式的插件包")
	}
	src, err := fh.Open()
	if err != nil {
		return "", err
	}
	defer src.Close()
	if err := pluginx.EnsureDirs(); err != nil {
		return "", err
	}
	name := fmt.Sprintf("upload-%s-%s-%s", time.Now().Format("20060102150405"), random.String(8, random.CharsetAlnumUpper), filepath.Base(fh.Filename))
	zipPath := filepath.Join(pluginx.BackupsDir, name)
	out, err := os.Create(zipPath)
	if err != nil {
		return "", err
	}
	// 多读 1 字节即可判断是否超限：直接用 LimitReader 截断会把超限包写成残缺 zip，
	// 后续解压报出难以定位的结构错误
	n, err := io.Copy(out, io.LimitReader(src, pluginx.MaxPackageSize+1))
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	switch {
	case err != nil:
		_ = os.Remove(zipPath)
		return "", err
	case n > pluginx.MaxPackageSize:
		_ = os.Remove(zipPath)
		return "", fmt.Errorf("插件包超过 %d MB 上限", pluginx.MaxPackageSize>>20)
	}
	return zipPath, nil
}

// Upload 上传安装包。
// 统一交由 InstallZip 处理：新插件导入安装，已禁用插件的更新版本自动走更新流程并启用。
func (h *Handler) Upload(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	zipPath, err := saveUpload(c)
	if err != nil {
		httpx.Fail(c, httpx.WithMessage("上传失败: "+err.Error()))
		return
	}
	res, err := h.svc.InstallZip(c.Request.Context(), zipPath, svcPlugin.InstallZipOptions{
		AllowUpdate: true,
		HubToken:    c.GetHeader("hub-token"),
	})
	if err != nil {
		failConflictOrMarket(c, err)
		return
	}
	httpx.Success(c, httpx.WithData(res))
}

// enableRequest 安装 / 启用请求：extend.fileConflict 为两段式文件冲突决策（cover / discard），
// extend.depConflict 为 Go 依赖版本决策（keep_project / use_plugin）。
type enableRequest struct {
	UID    string `json:"uid"`
	Extend struct {
		FileConflict map[string]string `json:"fileConflict"`
		DepConflict  map[string]string `json:"depConflict"`
	} `json:"extend"`
}

// marketRequest 市场安装 / 更新请求。安装包由服务端凭 hub-token 向 Hub 下载；
type marketRequest struct {
	UID     string `json:"uid"`
	OrderID uint   `json:"order_id"`
	Version string `json:"version"`
}

// StoreInstall 市场安装：服务端下载安装包后直接完成解压与安装，冲突时返回 code=-1 + conflictFile
func (h *Handler) StoreInstall(c *gin.Context) {
	h.marketInstallOrUpdate(c, false)
}

// StoreUpdate 市场更新：服务端下载安装包后直接完成更新与启用
func (h *Handler) StoreUpdate(c *gin.Context) {
	h.marketInstallOrUpdate(c, true)
}

// marketInstallOrUpdate 市场安装 / 更新的公共流程：鉴权 → 取 Hub 令牌 → 服务端下载 → 本地安装
func (h *Handler) marketInstallOrUpdate(c *gin.Context, update bool) {
	if !requireSuperAdmin(c) {
		return
	}
	var req marketRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.WithMessage("参数错误: "+err.Error()))
		return
	}
	if !validUID(c, req.UID) {
		return
	}
	hubToken := strings.TrimSpace(c.GetHeader("hub-token"))
	if hubToken == "" {
		httpx.Fail(c, httpx.WithMessage("请先登录 Hub（插件市场） 账号"))
		return
	}

	mreq := svcPlugin.MarketRequest{UID: req.UID, OrderID: req.OrderID, Version: req.Version}
	var (
		res *svcPlugin.Result
		err error
	)
	if update {
		res, err = h.svc.MarketUpdate(c.Request.Context(), hubToken, mreq)
	} else {
		res, err = h.svc.MarketInstall(c.Request.Context(), hubToken, mreq)
	}
	if err != nil {
		failConflictOrMarket(c, err)
		return
	}
	httpx.Success(c, httpx.WithData(res))
}

// Install 安装插件（两段式冲突：首次返回 code=-1 + conflictFile，前端选 cover/discard 后携 extend 重提交）
func (h *Handler) Install(c *gin.Context) {
	h.installOrEnable(c)
}

// Enable 启用插件（完整安装流程，Install / Update 也走这里）。冲突两段式返回 conflictFile。
func (h *Handler) Enable(c *gin.Context) {
	h.installOrEnable(c)
}

// installOrEnable 安装 / 启用的公共流程：鉴权 → 解析 → 走启用 → 冲突两段式响应。
func (h *Handler) installOrEnable(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	var req enableRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.WithMessage("参数错误: "+err.Error()))
		return
	}
	if !validUID(c, req.UID) {
		return
	}
	res, err := h.svc.Enable(req.UID, req.Extend.FileConflict, req.Extend.DepConflict)
	if err != nil {
		failConflictOrMarket(c, err)
		return
	}
	httpx.Success(c, httpx.WithData(res))
}

// ChangeState 启用/禁用
func (h *Handler) ChangeState(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	var req struct {
		UID    string `json:"uid"`
		Enable bool   `json:"enable"`
		// BackupFiles nil=尚未确认（先返回清单），空数组=确认且不额外备份
		BackupFiles []string `json:"backup_files"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.WithMessage("参数错误: "+err.Error()))
		return
	}
	if !validUID(c, req.UID) {
		return
	}
	res, err := h.svc.ChangeState(c.Request.Context(), req.UID, req.Enable, req.BackupFiles)
	if err != nil {
		failConflictOrMarket(c, err)
		return
	}
	httpx.Success(c, httpx.WithData(res))
}

// Uninstall 卸载插件
func (h *Handler) Uninstall(c *gin.Context) {
	if !requireSuperAdmin(c) {
		return
	}
	var req struct {
		UID string `json:"uid"`
		// KeepData 保留插件数据表：缺省 true，显式传 false 才回滚迁移
		KeepData *bool `json:"keep_data"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.WithMessage("参数错误: "+err.Error()))
		return
	}
	if !validUID(c, req.UID) {
		return
	}
	keepData := req.KeepData == nil || *req.KeepData
	res, err := h.svc.Uninstall(req.UID, keepData)
	if err != nil {
		failConflictOrMarket(c, err)
		return
	}
	httpx.Success(c, httpx.WithData(res))
}

// Log 增量读取插件安装/禁用/卸载实时日志（state.vue 轮询）
func (h *Handler) Log(c *gin.Context) {
	if !checkPermission(c, []string{"plugin/read"}) {
		return
	}
	uid := c.Query("uid")
	if !validUID(c, uid) {
		return
	}
	cursor, _ := strconv.ParseInt(c.Query("cursor"), 10, 64)
	httpx.Success(c, httpx.WithData(h.svc.Log(uid, cursor)))
}

// Initialize 执行插件初始化（安装/更新后由弹窗触发；已完成初始化后不支持重复初始化）。
func (h *Handler) Initialize(c *gin.Context) {
	if !checkPermission(c, []string{"plugin/read"}) {
		return
	}
	var req struct {
		UID string `json:"uid"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		httpx.Fail(c, httpx.WithMessage("参数错误: "+err.Error()))
		return
	}
	if !validUID(c, req.UID) {
		return
	}
	res, err := h.svc.Initialize(req.UID)
	if err != nil {
		httpx.Fail(c, httpx.WithMessage(err.Error()))
		return
	}
	httpx.Success(c, httpx.WithData(res))
}

// failConflictOrMarket 统一回写插件接口的一些特殊错误响应，调用方处理完直接 return 即可。
// 顺序即优先级：
//   - 启用/安装前确认清单 → code=-1 + conflictFile + depConflict，前端同一个弹窗收齐
//     cover/discard 与 keep_project/use_plugin 后重提交
//   - 禁用前确认清单 → code=-1 + modifiedFile + pluginDeps，前端同一个弹窗收齐文件备份与依赖决策后重提交
//   - 市场（Hub）业务错误 → 原样透出对方的 code 与 data（如 4010 need_login）
//   - 其余错误 → code=1 + 原始 message
//
// 用 errors.AsType 而非类型断言：错误可能被 fmt.Errorf("...: %w") 包装过。
func failConflictOrMarket(c *gin.Context, err error) {
	if ec, ok := errors.AsType[*svcPlugin.EnableConfirmError](err); ok {
		data := gin.H{
			"conflictFile": ec.Files,
			"depConflict":  ec.Deps,
		}
		// 上传安装自动转入更新时，前端尚未拿到 uid，冲突后需靠这里回传的 uid 继续走 /install
		if ec.UID != "" {
			data["uid"] = ec.UID
		}
		httpx.Fail(c, httpx.WithCode(-1), httpx.WithData(data), httpx.WithMessage(ec.Error()))
		return
	}

	if dc, ok := errors.AsType[*svcPlugin.DisableConfirmError](err); ok {
		httpx.Fail(c, httpx.WithCode(-1), httpx.WithData(gin.H{
			"modifiedFile": dc.Modified,
			"pluginDeps":   gin.H{"web_deps": dc.WebDeps},
		}), httpx.WithMessage(dc.Error()))
		return
	}

	if me, ok := errors.AsType[*svcPlugin.MarketError](err); ok {
		httpx.Fail(c, httpx.WithCode(me.Code), httpx.WithMessage(me.Message), httpx.WithData(me.Data))
		return
	}

	httpx.Fail(c, httpx.WithMessage(err.Error()))
}
