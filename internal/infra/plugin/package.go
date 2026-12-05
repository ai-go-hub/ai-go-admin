package plugin

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/ai-go-hub/ai-go-admin/cmd/migrate"
	routerreg "github.com/ai-go-hub/ai-go-admin/internal/router/registry"

	"go.yaml.in/yaml/v3"
)

var uidPattern = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// maxUIDLen 插件标识长度上限：uid 同时是版本表 set_name 的值，列宽 64
const maxUIDLen = 64

// ValidateUID 校验插件标识。除字符合法性外，还排除两类会被其它机制占用的名字：
// main 是主框架迁移集合名（与插件共用同一张版本表，重名会把插件迁移混进主链），
// backups 是宿主的备份目录（与插件存档目录同层，会被 List 跳过并互相覆盖）。
func ValidateUID(uid string) error {
	if !uidPattern.MatchString(uid) {
		return fmt.Errorf("插件标识 %q 不合法，须匹配 ^[a-z][a-z0-9_]*$", uid)
	}
	if len(uid) > maxUIDLen {
		return fmt.Errorf("插件标识 %q 过长：最多 %d 个字符", uid, maxUIDLen)
	}
	switch uid {
	case migrate.MainSetKey:
		return fmt.Errorf("插件标识 %q 已被主框架迁移集合占用，请更换", uid)
	case "backups":
		return fmt.Errorf("插件标识 %q 与插件备份目录同名，请更换", uid)
	case "plugin":
		// 钩子实现文件路径为 internal/plugin/{uid}.go，uid=plugin 会覆盖该包的 stub（plugin.go）
		return fmt.Errorf("插件标识 %q 与钩子包 stub 文件同名，请更换", uid)
	}
	return nil
}

// Config config.yaml：依赖声明（Go / 前端）、空白导入声明、受保护文件。
// 包内前端文件一律按 web/... 书写（规范路径），安装时由宿主按 app.web_dir 映射到实际目录。
type Config struct {
	Router         RouterConfig `yaml:"router" json:"router"`
	ProtectedFiles []string     `yaml:"protected_files" json:"protected_files"`
	GoDependencies []string     `yaml:"go_dependencies" json:"go_dependencies"`

	// WebDependencies 前端运行依赖（在宿主前端目录 app.web_dir 下执行 pnpm add 安装，值为版本号，空串表示不锁定版本）
	WebDependencies map[string]string `yaml:"web_dependencies" json:"web_dependencies"`
	// WebDevDependencies 前端开发依赖（在宿主前端目录 app.web_dir 下执行 pnpm add -D 安装）
	WebDevDependencies map[string]string `yaml:"web_dev_dependencies" json:"web_dev_dependencies"`
}

// RouterConfig 插件新增的路由空白导入路径
type RouterConfig struct {
	Imports []string `yaml:"imports" json:"imports"`
}

// RouterImportPaths 返回规范化后的 router.imports：去空白、去重、排序。
// 排序让写入 router.go 的顺序稳定，同一插件多次安装不会产生内容抖动。
func (c *Config) RouterImportPaths() []string {
	return normalizeConfigItems(c.Router.Imports)
}

// normalizeConfigItems 去空白、去重、排序
func normalizeConfigItems(items []string) []string {
	seen := make(map[string]bool, len(items))
	out := make([]string, 0, len(items))
	for _, p := range items {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// LoadConfig 读取 config.yaml，文件不存在时返回空配置
func LoadConfig(uid string) (*Config, error) {
	p := filepath.Join(PluginDir(uid), ConfigFileName)
	data, err := os.ReadFile(p)
	if err != nil {
		if os.IsNotExist(err) {
			return &Config{}, nil
		}
		return nil, err
	}
	var cfg Config
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", p, err)
	}
	return &cfg, nil
}

const (
	maxZipEntries = 3000
	// maxZipFileSize 单个文件解压后的大小上限（5MB）
	maxZipFileSize = 5 << 20
	// MaxPackageSize 插件包大小上限（30MB）：上传落盘 / 市场下载 / 解压总量三处共用，
	// 统一使用同一常量，避免改漏。
	MaxPackageSize = 30 << 20
)

// StagedPackage 已解压并校验完成、尚未替换 plugin/{uid}/ 的临时插件包。
// 调用方可以先读取 Info 做额外校验，通过后再 Commit；不再需要时务必调用 Cleanup。
type StagedPackage struct {
	dir  string
	uid  string
	Info *Info
}

// StageZip 解压插件包到 plugin/backups/.staging-{uid}-* 并校验包内 info.yaml。
// 与 ExtractZip 不同，本函数不会替换现有 plugin/{uid}/，便于在落位前执行额外校验。
func StageZip(zipPath, uid string) (*StagedPackage, error) {
	if err := ValidateUID(uid); err != nil {
		return nil, err
	}
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("打开插件包失败: %w", err)
	}
	defer r.Close()
	if len(r.File) > maxZipEntries {
		return nil, fmt.Errorf("插件包条目数超过上限 %d", maxZipEntries)
	}

	// 先解压到 plugin/backups/.staging-{uid}-xxx，校验通过后再由 Commit 整体换目录：
	// 旧目录先改名让位（同样落在 backups 里），新目录再改名到位，任一步失败都回滚，
	// plugin/{uid}/ 只可能是完整的旧包或完整的新包，不会新旧文件混杂。
	// backups 是 plugin 的子目录，与换目录目标同卷，Rename 仍是原子的目录项操作。
	if err := os.MkdirAll(RootDir, 0o755); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(BackupsDir, 0o755); err != nil {
		return nil, err
	}
	cleanTempDirs(uid)
	staging, err := os.MkdirTemp(BackupsDir, ".staging-"+uid+"-")
	if err != nil {
		return nil, err
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(staging)
		}
	}()

	var total int64
	var extracted []string
	for _, f := range r.File {
		name := filepath.ToSlash(f.Name)
		if name == "" || strings.HasSuffix(name, "/") {
			continue
		}
		rel, ok := safeRel(name)
		if !ok {
			return nil, fmt.Errorf("插件包包含非法路径: %s", f.Name)
		}
		// 包结构固定：info.yaml 必须在第一层。这里兜住旧式包裹打包，
		// 否则 plugin/{uid}/ 下会多出一层 {uid}/ 目录，被当作业务文件复制进项目。
		if rel == uid+"/"+InfoFileName {
			return nil, fmt.Errorf("插件包结构不符合约定：info.yaml 必须位于压缩包第一层，不能带 %s/ 包裹目录", uid)
		}
		// .runtime / .package 由宿主生成：包内同名文件一律忽略，
		// 否则可用伪造的 .runtime 控制卸载时按清单删除的项目文件
		if rel == RuntimeName || rel == PackageListName {
			continue
		}
		if f.UncompressedSize64 > maxZipFileSize {
			return nil, fmt.Errorf("插件包文件 %s 超过单文件大小上限", f.Name)
		}
		total += int64(f.UncompressedSize64)
		if total > MaxPackageSize {
			return nil, fmt.Errorf("插件包解压总量超过 %d MB 上限", MaxPackageSize>>20)
		}
		target := filepath.Join(staging, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		if err := writeZipEntry(f, target); err != nil {
			return nil, fmt.Errorf("解压 %s 失败: %w", f.Name, err)
		}
		extracted = append(extracted, rel)
	}
	// 记录本次包的文件清单；更新换目录后旧包残留文件自然消失，
	// 清单仍用于「按清单复制」和后续的平台差异排查
	listData, _ := json.MarshalIndent(extracted, "", "  ")
	if err := os.WriteFile(filepath.Join(staging, PackageListName), append(listData, '\n'), 0o644); err != nil {
		return nil, err
	}
	// 提交前先校验包内 info.yaml：版本/uid 不符时直接失败，现有归档保持原样
	info, err := validateInfoFile(staging, uid)
	if err != nil {
		return nil, err
	}
	success = true
	return &StagedPackage{dir: staging, uid: uid, Info: info}, nil
}

// Commit 将暂存目录整体替换为 plugin/{uid}/。
func (p *StagedPackage) Commit() error {
	if p == nil || p.dir == "" {
		return fmt.Errorf("插件包暂存目录不存在或已处理")
	}
	if err := commitStaging(p.dir, PluginDir(p.uid), p.uid); err != nil {
		return err
	}
	p.dir = ""
	return nil
}

// Cleanup 清理尚未提交的暂存目录；已提交时为空操作。
func (p *StagedPackage) Cleanup() {
	if p == nil || p.dir == "" {
		return
	}
	_ = os.RemoveAll(p.dir)
	p.dir = ""
}

// ExtractZip 解压插件包到 plugin/{uid}/。
// 包结构固定：info.yaml 必须位于压缩包第一层，不存在 {uid}/ 包裹目录；
// 内含路径穿越、压缩包大小与条目数校验。
func ExtractZip(zipPath, uid string) (*Info, error) {
	staged, err := StageZip(zipPath, uid)
	if err != nil {
		return nil, err
	}
	defer staged.Cleanup()
	if err := staged.Commit(); err != nil {
		return nil, err
	}
	return staged.Info, nil
}

// commitStaging 用已就绪的临时目录整体替换 plugin/{uid}/。
// .runtime 不是包内容（记录着已装文件的 md5/Origin，卸载与冲突检测要用），换目录前先从旧目录带过来；
// 旧目录先改名让位，新目录再改名到位，任一步失败都回滚到旧目录。
// 让位目录放在 backups 下，与 staging 同卷；异常退出留下的 .old-* 由 cleanTempDirs 兜底。
func commitStaging(staging, dir, uid string) error {
	if err := carryRuntime(dir, staging); err != nil {
		return err
	}
	oldMoved := false
	old := filepath.Join(BackupsDir, fmt.Sprintf(".old-%s-%d", uid, time.Now().UnixNano()))
	if _, err := os.Stat(dir); err == nil {
		if err := os.Rename(dir, old); err != nil {
			return fmt.Errorf("插件目录被占用，无法完成更新（通常是 plugin/%s 下的文件正被其他进程打开）: %w", uid, err)
		}
		oldMoved = true
	} else if !os.IsNotExist(err) {
		return err
	}
	if err := os.Rename(staging, dir); err != nil {
		if oldMoved {
			_ = os.Rename(old, dir)
		}
		return fmt.Errorf("插件文件替换失败: %w", err)
	}
	if oldMoved {
		// 旧目录删不掉不影响本次安装：它带 . 前缀，List / 依赖扫描都会跳过
		_ = os.RemoveAll(old)
	}
	return nil
}

// stagingMaxAge 解压暂存目录的保留时长：超过这个时间仍存在，说明上次进程在解压途中异常退出。
// Upload 不在 opMu 内，并发上传会各自创建 .staging-*，所以只能按年龄清理，不能见一个删一个。
const stagingMaxAge = time.Hour

// cleanTempDirs 清理本次解压前遗留的临时目录，避免异常退出后残留无限堆积：
//   - .staging-*：仅删除超过 stagingMaxAge 的，避免误删另一个并发上传正在写入的暂存目录；
//   - .old-{uid}-*：仅当 plugin/{uid} 已存在时删除。目录缺失时保留——
//     那是「旧目录已让位、新目录尚未到位」时崩溃留下的唯一副本，也是手工恢复的依据。
//
// 正常路径下这两个目录各自会被流程删掉，本函数只处理异常退出的残留。
func cleanTempDirs(uid string) {
	entries, err := os.ReadDir(BackupsDir)
	if err != nil {
		return
	}
	_, statErr := os.Stat(PluginDir(uid))
	dirExists := statErr == nil
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		name := e.Name()
		switch {
		case strings.HasPrefix(name, ".staging-"):
			info, err := e.Info()
			if err != nil || time.Since(info.ModTime()) < stagingMaxAge {
				continue
			}
			_ = os.RemoveAll(filepath.Join(BackupsDir, name))
		case dirExists && strings.HasPrefix(name, ".old-"+uid+"-"):
			_ = os.RemoveAll(filepath.Join(BackupsDir, name))
		}
	}
}

// carryRuntime 把旧归档里的宿主文件 .runtime 复制到新目录；旧目录不存在或没有记录时忽略。
func carryRuntime(oldDir, staging string) error {
	data, err := os.ReadFile(filepath.Join(oldDir, RuntimeName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	return os.WriteFile(filepath.Join(staging, RuntimeName), data, 0o644)
}

// PeekInfo 从 zip 包根目录的 info.yaml 读取插件元信息，不落盘。
// 供上传确定安装目标，也供更新在解压前校验 uid 与版本（避免校验失败的包先改掉现有归档）。
// 包结构固定：info.yaml 必须在第一层，只认这一份；{uid}/info.yaml 的包裹式打包不受支持，
// 也不允许凭嵌套目录里的 info.yaml 决定安装目标。
func PeekInfo(zipPath string) (*Info, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return nil, fmt.Errorf("打开插件包失败: %w", err)
	}
	defer r.Close()
	var f *zip.File
	for _, cand := range r.File {
		if filepath.ToSlash(cand.Name) == InfoFileName {
			f = cand
			break
		}
	}
	if f == nil {
		return nil, fmt.Errorf("插件包根目录缺少 %s（info.yaml 必须位于压缩包第一层）", InfoFileName)
	}
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(rc, 1<<20))
	_ = rc.Close()
	if err != nil {
		return nil, err
	}
	var info Info
	if err := yaml.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("解析包内 %s 失败: %w", InfoFileName, err)
	}
	if err := ValidateUID(info.UID); err != nil {
		return nil, err
	}
	info.Version = NormalizeVersion(info.Version)
	if info.Version == "" {
		return nil, fmt.Errorf("%s 缺少 version 字段", InfoFileName)
	}
	return &info, nil
}

// PeekUID 从包内 info.yaml 提取 uid（PeekInfo 的薄封装）
func PeekUID(zipPath string) (string, error) {
	info, err := PeekInfo(zipPath)
	if err != nil {
		return "", err
	}
	return info.UID, nil
}

// validateInfoFile 读取并校验指定目录下的 info.yaml（解压前 staging 与解压后正式目录共用）
func validateInfoFile(dir, uid string) (*Info, error) {
	data, err := os.ReadFile(filepath.Join(dir, InfoFileName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("插件 %s 缺少 %s，目录可能被非插件文件占用", uid, InfoFileName)
		}
		return nil, err
	}
	var info Info
	if err := yaml.Unmarshal(data, &info); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", InfoFileName, err)
	}
	if err := ValidateUID(info.UID); err != nil {
		return nil, err
	}
	if info.UID != uid {
		return nil, fmt.Errorf("包内 uid(%s) 与安装目标(%s) 不一致", info.UID, uid)
	}
	info.Version = NormalizeVersion(info.Version)
	if info.Version == "" {
		return nil, fmt.Errorf("%s 缺少 version 字段", InfoFileName)
	}
	return &info, nil
}

func safeRel(name string) (string, bool) {
	if strings.Contains(name, "\\") || strings.HasPrefix(name, "/") || strings.Contains(name, ":") {
		return "", false
	}
	clean := path.Clean(name)
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func writeZipEntry(f *zip.File, target string) error {
	rc, err := f.Open()
	if err != nil {
		return err
	}
	defer rc.Close()
	// 包内权限位只做粗粒度归一：带任一执行位 → 0755，否则 0644。
	// 不照搬 0666/0777，避免插件包把「世界可写」权限带到项目文件上。
	perm := os.FileMode(0o644)
	if f.Mode().Perm()&0o111 != 0 {
		perm = 0o755
	}
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	defer out.Close()
	n, err := io.Copy(out, io.LimitReader(rc, maxZipFileSize+1))
	if err != nil {
		return err
	}
	// zip header 里的 UncompressedSize64 可以伪造：实际写出的字节数超限时按失败处理，
	// 否则会留下一个被静默截断的文件
	if n > maxZipFileSize {
		return fmt.Errorf("解压后超过单文件 %d MB 上限", maxZipFileSize>>20)
	}
	return os.Chmod(target, perm)
}

// PackageFile 待复制的插件文件
type PackageFile struct {
	Rel  string `json:"path"` // 插件包内相对路径 = 项目根相对路径
	Src  string `json:"-"`    // 插件包内磁盘路径
	Size int64  `json:"size"`
	MD5  string `json:"md5"`
}

// 1:1 复制白名单：项目根所有业务目录
var allowedTopDirs = map[string]bool{
	"asset": true, "cmd": true, "config": true, "internal": true,
	"pkg": true, "static": true, "web": true, "plugin": true,
}

// 包内不参与复制的配置文件
var excludedPackageFiles = map[string]bool{
	InfoFileName: true, ConfigFileName: true, StubFileName: true, RuntimeName: true,
	PackageListName: true,
	// 宿主保留文件：插件不得覆盖插件目录的嵌套 go.mod 与忽略规则，
	// 也不得覆盖路由注册入口（插件包应通过 config.yaml 的 router.imports 声明，由安装器写入空白导入）
	"plugin/go.mod": true, "plugin/.gitignore": true, routerreg.RouterFile: true,
}

// PackageListName 记录本次解压产生的文件清单，更新时避免旧包残留文件被误复制
const PackageListName = ".package"

// 项目根级工具链文件：无论来自 .package 清单还是目录遍历，都不复制进项目
var excludedToolchainFiles = map[string]bool{
	"go.mod": true, "go.sum": true, "embed.go": true, ".air.toml": true,
	".env.yaml": true, ".env.yaml.example": true, "AGENTS.md": true,
}

// packageHasFile 判断插件包内是否存在指定后缀的文件（按 .package 清单，不依赖源码树目录结构）。
// 迁移 SQL 与 Go 源码这两处探测共用，两者都用来识别「代码/迁移尚未编译进当前二进制」。
func packageHasFile(uid string, suffixes ...string) bool {
	files, err := PackageFiles(uid)
	if err != nil {
		return false
	}
	for _, f := range files {
		for _, suffix := range suffixes {
			if strings.HasSuffix(f.Rel, suffix) {
				return true
			}
		}
	}
	return false
}

// PackageFiles 列出插件包内全部待 1:1 复制的文件，按路径排序。
// 优先读 .package 清单（本次解压写入），避免更新覆盖解压后旧包残留文件被误复制；
// 无清单时回退到目录遍历，兼容手工放置的插件包。
func PackageFiles(uid string) ([]PackageFile, error) {
	dir := PluginDir(uid)
	rels, err := readPackageList(dir)
	if err != nil {
		return nil, err
	}
	if len(rels) == 0 {
		if rels, err = walkPackageFiles(dir); err != nil {
			return nil, err
		}
	}
	return collectPackageFiles(uid, dir, rels)
}

// walkPackageFiles 目录遍历收集候选路径；过滤规则统一在 collectPackageFiles 里执行
func walkPackageFiles(dir string) ([]string, error) {
	var rels []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if relSlash == "." {
			return nil
		}
		if d.IsDir() {
			if !allowedTopDirs[strings.SplitN(relSlash, "/", 2)[0]] {
				return filepath.SkipDir
			}
			return nil
		}
		rels = append(rels, relSlash)
		return nil
	})
	return rels, err
}

func readPackageList(dir string) ([]string, error) {
	data, err := os.ReadFile(filepath.Join(dir, PackageListName))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, err
	}
	var rels []string
	if err := json.Unmarshal(data, &rels); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", PackageListName, err)
	}
	return rels, nil
}

// removePackageListEntries 从 .package 清单中移除指定路径，保持其余条目原顺序。
// 清单不存在时不创建，返回移除的条目数；清单位于归档内，修改前先纳入快照保证可回滚。
func removePackageListEntries(uid string, removed map[string]bool, snap *Snapshot) (int, error) {
	if len(removed) == 0 {
		return 0, nil
	}
	dir := PluginDir(uid)
	listPath := filepath.Join(dir, PackageListName)
	data, err := os.ReadFile(listPath)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	var rels []string
	if err := json.Unmarshal(data, &rels); err != nil {
		return 0, fmt.Errorf("解析 %s 失败: %w", PackageListName, err)
	}
	kept := make([]string, 0, len(rels))
	removedCount := 0
	for _, rel := range rels {
		if removed[rel] {
			removedCount++
			continue
		}
		kept = append(kept, rel)
	}
	if removedCount == 0 {
		return 0, nil
	}
	if snap != nil {
		if err := snap.Capture(path.Join(RootDir, uid, PackageListName)); err != nil {
			return 0, err
		}
	}
	out, err := json.MarshalIndent(kept, "", "  ")
	if err != nil {
		return 0, err
	}
	if err := writeFileAtomic(listPath, append(out, '\n'), 0o644); err != nil {
		return 0, err
	}
	return removedCount, nil
}

// collectPackageFiles 对候选路径套用同一套排除规则并读取 md5、大小
func collectPackageFiles(uid, dir string, rels []string) ([]PackageFile, error) {
	files := make([]PackageFile, 0, len(rels))
	for _, rel := range rels {
		f, ok, err := packageFile(uid, dir, rel)
		if err != nil {
			return nil, err
		}
		if ok {
			files = append(files, f)
		}
	}
	sort.Slice(files, func(i, j int) bool { return files[i].Rel < files[j].Rel })
	return files, nil
}

// packageFile 判断单个路径是否要复制并计算 md5；清单过期、文件已不在磁盘时跳过
func packageFile(uid, dir, rel string) (PackageFile, bool, error) {
	if excludedPackageFiles[rel] {
		return PackageFile{}, false, nil
	}
	// 钩子包只接受该插件自己的 {uid}.go：既防止覆盖 stub（plugin.go），
	// 也防止覆盖其它插件的钩子实现
	if strings.HasPrefix(rel, HookDir+"/") && rel != path.Join(HookDir, uid+".go") {
		return PackageFile{}, false, nil
	}
	// 清单来自磁盘，仍再做一次路径校验，防止被篡改后写出项目根目录
	if _, ok := safeRel(rel); !ok {
		return PackageFile{}, false, nil
	}
	if !allowedTopDirs[strings.SplitN(rel, "/", 2)[0]] {
		return PackageFile{}, false, nil
	}
	if !strings.Contains(rel, "/") && excludedToolchainFiles[rel] {
		return PackageFile{}, false, nil
	}
	base := filepath.Base(rel)
	if strings.HasPrefix(base, ".") || strings.HasSuffix(base, ".tmp") {
		return PackageFile{}, false, nil
	}
	p := filepath.Join(dir, filepath.FromSlash(rel))
	sum, size, err := FileMD5(p)
	if err != nil {
		if os.IsNotExist(err) {
			return PackageFile{}, false, nil
		}
		return PackageFile{}, false, err
	}
	return PackageFile{Rel: rel, Src: p, Size: size, MD5: sum}, true, nil
}

// RuntimeEntry .runtime 中的单个文件清单项
type RuntimeEntry struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	MD5  string `json:"md5"`
	// Origin 该路径在插件安装前的文件 md5；空串表示安装前不存在（卸载时应删除而非还原）。
	// 更新时沿用上一版记录，避免把上一版插件内容当成「项目原文件」。
	Origin string `json:"origin,omitempty"`
}

// Runtime .runtime：记录全部复制目标 + md5，承接冲突检测、用户改动识别、卸载清单
type Runtime struct {
	UID           string         `json:"uid"`
	Version       string         `json:"version"`
	CreatedAt     string         `json:"created_at"`
	Files         []RuntimeEntry `json:"files"`
	WebBootstrap  []string       `json:"web_bootstrap"`
	RouterImports []string       `json:"router_imports"` // 已写入 router.go 的空白导入，卸载/更新时据此摘除

	// HostWebDeps 插件首次安装前，宿主前端 package.json 里已声明的依赖包名
	HostWebDeps []string `json:"host_web_deps,omitempty"`
}

func runtimePath(uid string) string {
	return filepath.Join(PluginDir(uid), RuntimeName)
}

// LoadRuntime 读取 .runtime
func LoadRuntime(uid string) (*Runtime, error) {
	data, err := os.ReadFile(runtimePath(uid))
	if err != nil {
		if os.IsNotExist(err) {
			return &Runtime{UID: uid}, nil
		}
		return nil, err
	}
	var rt Runtime
	if err := json.Unmarshal(data, &rt); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", runtimePath(uid), err)
	}
	return &rt, nil
}

// SaveRuntime 原子写入 .runtime
func SaveRuntime(uid string, rt *Runtime) error {
	rt.UID = uid
	if rt.CreatedAt == "" {
		rt.CreatedAt = time.Now().Format(time.RFC3339)
	}
	data, err := json.MarshalIndent(rt, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(runtimePath(uid), append(data, '\n'), 0o644)
}
