package plugin

import (
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/ai-go-hub/ai-go-admin/internal/infra/config"
	"github.com/ai-go-hub/ai-go-admin/pkg/filesystem"
)

// ConflictFile 两段式冲突清单项：前端按 NewFile 逐个选择 cover / discard 后重提交。
// NewFile 既是包内文件，也是项目中的同名目标文件（1:1 落位），因此不再重复给出 old_file。
type ConflictFile struct {
	NewFile string `json:"new_file"` // 插件包内文件（= 项目相对路径）
	OldMD5  string `json:"old_md5"`  // 项目现有文件 md5
	NewMD5  string `json:"new_md5"`  // 插件包文件 md5
}

// StatMD5 返回项目文件是否存在及其 md5。
// rel 为包内规范路径（首段 web/ 表示宿主前端），映射到实际位置后再读盘。
func StatMD5(rel string) (bool, string, error) {
	p, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, rel)
	if err != nil {
		return false, "", err
	}
	if _, err := os.Stat(p); err != nil {
		if os.IsNotExist(err) {
			return false, "", nil
		}
		return false, "", err
	}
	sum, _, err := FileMD5(p)
	if err != nil {
		return false, "", err
	}
	return true, sum, nil
}

// DetectConflicts 安装前冲突检测：目标文件已存在且 md5 与插件包文件不一致。
//
// 普通文件若目标内容恰好等于上一版插件落位的内容（md5 与 .runtime 记录一致），视为
// 「更新场景下的插件自身旧文件」，允许自动覆盖——否则本地上传更新（不带 decisions）
// 会永远被自己的旧文件挡在冲突弹窗外。.runtime 缺失（首次安装、已卸载）时不做豁免。
//
// protected_files 不参与该豁免：它们可能是被插件覆盖的系统文件，也可能是插件带来、
// 用户改过的运行期文件，是否保留必须由用户决定。
func DetectConflicts(uid string) ([]ConflictFile, error) {
	files, err := PackageFiles(uid)
	if err != nil {
		return nil, err
	}
	// 上一版插件落位文件的 md5 表（.runtime）
	prevMD5 := make(map[string]string)
	if rt, err := LoadRuntime(uid); err == nil {
		for _, e := range rt.Files {
			prevMD5[e.Path] = e.MD5
		}
	}
	protected := make(map[string]bool)
	if cfg, err := LoadConfig(uid); err == nil {
		for _, p := range cfg.ProtectedFiles {
			protected[filepath.ToSlash(strings.TrimSpace(p))] = true
		}
	}
	var conflicts []ConflictFile
	for _, f := range files {
		exists, oldMD5, err := StatMD5(f.Rel)
		if err != nil {
			return nil, err
		}
		if !exists || oldMD5 == f.MD5 {
			continue
		}
		if !protected[f.Rel] {
			if pm, ok := prevMD5[f.Rel]; ok && pm == oldMD5 {
				// 目标文件 = 上一版插件内容：更新时由 enableRun 默认 cover，不打扰用户
				continue
			}
		}
		conflicts = append(conflicts, ConflictFile{
			NewFile: f.Rel, OldMD5: oldMD5, NewMD5: f.MD5,
		})
	}
	return conflicts, nil
}

// ApplyFiles 按冲突决策执行 1:1 复制。
// decisions 的 key 为项目相对路径，value 为 cover / discard；snap 为整个危险窗口共用的回滚快照。
//
// 每个落位文件都会记录 Origin（安装前的文件 md5，空串表示原本不存在），
// 卸载/更新时据此还原被覆盖的项目文件，而不是简单删除。
func ApplyFiles(uid string, decisions map[string]string, snap *Snapshot, move bool) ([]RuntimeEntry, error) {
	if snap == nil {
		snap = NewSnapshot()
	}
	files, err := PackageFiles(uid)
	if err != nil {
		return nil, err
	}

	// 更新时沿用上一版的 Origin：此刻磁盘上的同名文件是上一版插件内容，
	// 若拿它当「项目原文件」，卸载时就再也回不到真正的原始文件
	prevOrigins := make(map[string]string, len(files))
	if rt, err := LoadRuntime(uid); err == nil {
		for _, e := range rt.Files {
			prevOrigins[e.Path] = e.Origin
		}
	}

	written := make([]RuntimeEntry, 0, len(files))
	for _, f := range files {
		dst := f.Rel
		exists, curMD5, err := StatMD5(dst)
		if err != nil {
			return nil, err
		}
		origin := ""
		if exists {
			origin = curMD5
			if prev, ok := prevOrigins[f.Rel]; ok {
				origin = prev
			}
		}
		if exists && curMD5 == f.MD5 {
			// 内容一致：视为已就位，仍登记到 .runtime。
			// 必须一并纳入快照：这类条目 Origin 非空，卸载时要从 originals.zip 写回原件；
			// 不捕获就归档不到条目，卸载会报「备份中缺少其原始内容」而永久无法卸载。
			if err := snap.Capture(dst); err != nil {
				return nil, err
			}
			// 纯净安装下项目里已有同内容文件（典型为禁用后重新启用的钩子实现、迁移 SQL、
			// 钩子依赖包），归档源文件同样没有保留价值：删除并清理空目录，保持启用期间
			// 归档不保留业务文件副本；删除前纳入快照，启用失败时能原样恢复归档。
			if move {
				archiveRel := path.Join(RootDir, uid, f.Rel)
				if err := snap.Capture(archiveRel); err != nil {
					return nil, err
				}
				archiveAbs, ok := filesystem.AbsInProject(f.Src)
				if !ok {
					return nil, fmt.Errorf("插件归档路径不合法: %s", f.Rel)
				}
				if !filesystem.RemoveFileWithRetry(archiveAbs) {
					return nil, fmt.Errorf("移除已落位的插件归档源文件 %s 失败", f.Rel)
				}
				filesystem.RemoveEmptyParents(archiveAbs)
			}
			written = append(written, RuntimeEntry{Path: f.Rel, Size: f.Size, MD5: f.MD5, Origin: origin})
			continue
		}
		if exists {
			decision := decisions[f.Rel]
			if decision == "discard" {
				continue
			}
			if decision != "cover" {
				return nil, fmt.Errorf("文件 %s 存在未处理的冲突", f.Rel)
			}
		}
		if err := snap.Capture(dst); err != nil {
			return nil, err
		}
		if err := copyFile(f.Src, dst); err != nil {
			return nil, err
		}
		// 纯净安装（移动方式）：源文件复制成功后从 plugin/{uid}/ 移除，归档不保留业务文件副本
		if move {
			srcAbs, ok := filesystem.AbsInProject(f.Src)
			if !ok {
				return nil, fmt.Errorf("插件归档路径不合法: %s", f.Rel)
			}
			if err := os.Remove(srcAbs); err != nil {
				return nil, fmt.Errorf("移动插件文件 %s 失败: %w", f.Src, err)
			}
			filesystem.RemoveEmptyParents(srcAbs)
		}
		written = append(written, RuntimeEntry{Path: f.Rel, Size: f.Size, MD5: f.MD5, Origin: origin})
	}
	return written, nil
}

// ArchiveInstalledFiles 在禁用移除项目文件前，把当前落在项目里的插件文件回写到 plugin/{uid}/，
// 让纯净安装（移动方式）在禁用后仍保留完整归档，重新启用时能恢复业务文件。
//
// move=true（纯净安装）时同步 .runtime 中的全部文件：项目里仍存在的文件按当前内容回写（保留用户修改），
// 项目里已缺失的文件视为用户主动删除，删除归档中对应源文件并从 .package 清单移除。
// move=false（复制方式）通常不改动归档；仅在归档源文件缺失时回填，防止安装模式切换后文件丢失。
// Origin 非空且项目内容已等于 Origin 时说明文件已还原为宿主原件，跳过以保证重试幂等。
// 所有归档改动在写入前纳入 snap，禁用失败时随窗口一起回滚。
func ArchiveInstalledFiles(uid string, move bool, snap *Snapshot) (archived, removed int, err error) {
	if snap == nil {
		snap = NewSnapshot()
	}
	rt, err := LoadRuntime(uid)
	if err != nil {
		return 0, 0, err
	}
	if len(rt.Files) == 0 {
		return 0, 0, nil
	}

	// 先检查归档源文件是否完整：复制模式下若发现缺失，说明可能是纯净安装遗留或归档被改动，
	// 此时也进入同步模式回填，避免禁用移除项目文件后归档不完整。
	rels := make([]string, len(rt.Files))
	syncAll := move
	for i, f := range rt.Files {
		rel, ok := safeRel(f.Path)
		if !ok {
			return 0, 0, fmt.Errorf("插件文件路径不合法: %s", f.Path)
		}
		rels[i] = rel
		if syncAll {
			continue
		}
		exists, _, err := archiveFileState(uid, rel)
		if err != nil {
			return 0, 0, err
		}
		if !exists {
			syncAll = true
		}
	}
	if !syncAll {
		return 0, 0, nil
	}

	// 删除文件统一删归档源文件并清理 .package 条目；列表变更放在所有文件处理完后一次写回。
	prune := make(map[string]bool)
	for i, f := range rt.Files {
		rel := rels[i]
		archiveRel := path.Join(RootDir, uid, rel)
		archiveExists, archiveMD5, err := archiveFileState(uid, rel)
		if err != nil {
			return 0, 0, err
		}
		projectExists, projectMD5, err := StatMD5(rel)
		if err != nil {
			return 0, 0, err
		}
		if projectExists {
			if f.Origin != "" && projectMD5 == f.Origin && archiveExists {
				// 已还原成宿主原件，不能把原件误写回归档；保留归档中已有内容即可。
				continue
			}
			if archiveExists && archiveMD5 == projectMD5 {
				continue
			}
			if err := snap.Capture(archiveRel); err != nil {
				return 0, 0, err
			}
			src, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, rel)
			if err != nil {
				return 0, 0, err
			}
			data, err := os.ReadFile(src)
			if err != nil {
				return 0, 0, err
			}
			dst := filepath.Join(PluginDir(uid), filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
				return 0, 0, err
			}
			if err := writeFileAtomic(dst, data, 0o644); err != nil {
				return 0, 0, err
			}
			archived++
			continue
		}

		// 项目里不存在：按用户主动删除处理（仅同步模式），清理归档源文件并移除清单项。
		prune[rel] = true
		if !archiveExists {
			continue
		}
		if err := snap.Capture(archiveRel); err != nil {
			return 0, 0, err
		}
		abs, ok := filesystem.AbsInProject(archiveRel)
		if !ok {
			return 0, 0, fmt.Errorf("插件归档路径不合法: %s", archiveRel)
		}
		if !filesystem.RemoveFileWithRetry(abs) {
			return 0, 0, fmt.Errorf("移除已删除插件文件的归档副本 %s 失败", rel)
		}
		filesystem.RemoveEmptyParents(abs)
		removed++
	}
	if len(prune) > 0 {
		if _, err := removePackageListEntries(uid, prune, snap); err != nil {
			return 0, 0, err
		}
	}
	return archived, removed, nil
}

// archiveFileState 返回归档源文件是否存在及其 md5。
func archiveFileState(uid, rel string) (bool, string, error) {
	p := filepath.Join(PluginDir(uid), filepath.FromSlash(rel))
	sum, _, err := FileMD5(p)
	if err != nil {
		if os.IsNotExist(err) {
			return false, "", nil
		}
		return false, "", err
	}
	return true, sum, nil
}

// copyFile 把插件包内文件复制到宿主位置（dst 为包内规范路径，落位前映射到实际目录）
func copyFile(src, dst string) error {
	target, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, dst)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	defer out.Close()
	_, err = io.Copy(out, in)
	return err
}

// writeFileAll 写回项目文件并按需创建父目录（rel 为包内规范路径）
func writeFileAll(rel string, data []byte) error {
	p, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, rel)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, data, 0o644)
}

// ModifiedFiles 识别用户改动过的插件文件（.runtime md5 与项目当前文件不一致）
func ModifiedFiles(uid string) ([]string, error) {
	rt, err := LoadRuntime(uid)
	if err != nil {
		return nil, err
	}
	var modified []string
	for _, f := range rt.Files {
		exists, sum, err := StatMD5(f.Path)
		if err != nil {
			return nil, err
		}
		if exists && sum != f.MD5 {
			modified = append(modified, f.Path)
		}
	}
	return modified, nil
}

// RetainedOnDisable 禁用后仍留在项目树的落位文件：钩子实现、钩子 import 的插件包、迁移 SQL。
//
// 钩子实现（internal/plugin/{uid}.go）留到卸载，卸载前的重建会把它编进当前二进制，
// 于是卸载钩子能在插件包早已移除的情况下被调用；它 import 的插件包（dirs，见
// HookDependencyDirs）必须跟着留，否则禁用后的预编译编译不过；迁移 SQL 留到卸载，
// 同一个重建也会把它内嵌进二进制，卸载阶段才能回滚数据。
// 这些条目都必须继续登记在 .runtime 里：否则重新启用时 ApplyFiles 会把它们当成「项目原文件」
// 记 Origin，此后卸载就变成还原而不是删除，永远删不掉。
func RetainedOnDisable(uid string, dirs []string) func(string) bool {
	hook := path.Join(HookDir, uid+".go")
	migration := path.Join(MigrationDir, uid) + "/"
	return func(rel string) bool {
		rel = path.Clean(filepath.ToSlash(rel))
		if rel == hook || strings.HasPrefix(rel, migration) {
			return true
		}
		for _, dir := range dirs {
			if rel == dir || strings.HasPrefix(rel, dir+"/") {
				return true
			}
		}
		return false
	}
}

// RestoreInstalledFiles 按 .runtime 把插件落位文件还原为安装前的状态：
// Origin 非空 → 从 {uid}-originals.zip 写回项目原文件；Origin 为空 → 该文件原本不存在，直接删除。
// protected_files 跳过（交给 RestoreProtectedFiles 按原件存档还原或原样保留）；
// keep 命中的条目原样留在磁盘上（见 RetainedOnDisable）。
// 两种跳过都不再由安装器管理，只有 keep 命中的条目继续登记在 .runtime。
// 返回保留的条目，供调用方重写 .runtime。
// snap 为整个危险窗口共用的回滚快照，改动前自动归档当前内容（含用户改动）。
func RestoreInstalledFiles(uid string, protected []string, snap *Snapshot, keep func(string) bool) ([]RuntimeEntry, error) {
	if snap == nil {
		snap = NewSnapshot()
	}
	rt, err := LoadRuntime(uid)
	if err != nil {
		return nil, err
	}
	skip := make(map[string]bool, len(protected))
	for _, p := range protected {
		skip[filepath.ToSlash(strings.TrimSpace(p))] = true
	}
	originals, err := loadOriginals(uid)
	if err != nil {
		return nil, err
	}
	kept := make([]RuntimeEntry, 0, len(rt.Files))
	for _, f := range rt.Files {
		if skip[f.Path] {
			// protected 文件原样留在磁盘上，仍由安装器管理：必须继续登记在 .runtime。
			// 否则禁用后重启启用时，ApplyFiles 会把磁盘上的插件版本当成「项目原文件」记 Origin，
			// 卸载阶段就再也找不到真正的原件了（卸载前置必然是禁用，这条路径每次都会走到）
			kept = append(kept, f)
			continue
		}
		if keep != nil && keep(f.Path) {
			kept = append(kept, f)
			continue
		}
		exists, _, err := StatMD5(f.Path)
		if err != nil {
			return nil, err
		}
		if exists {
			if err := snap.Capture(f.Path); err != nil {
				return nil, err
			}
		}
		if f.Origin == "" {
			if exists {
				p, err := filesystem.ResolvePath(webTop, config.Get().App.WebDir, f.Path)
				if err != nil {
					return nil, err
				}
				filesystem.RemoveFileWithCleanup(p)
			}
			continue
		}
		data, ok := originals[f.Path]
		if !ok {
			// 宁可报错回滚，也不要把项目文件删掉后无声收场
			return nil, fmt.Errorf("插件 %s 曾覆盖 %s，但备份中缺少其原始内容，已中止操作以免丢失项目文件", uid, f.Path)
		}
		if err := writeFileAll(f.Path, data); err != nil {
			return nil, err
		}
	}
	return kept, nil
}

// RestoreProtectedFiles 把 protected_files 还原成项目原件，返回实际还原的路径。
//
// protected_files 承载两类文件：
//   - 被插件覆盖的项目原有文件：安装前已存档在 {uid}-originals.zip，禁用后插件代码已移除，
//     留着插件版本会让宿主继续引用不存在的逻辑，必须还原；
//   - 插件带来的运行期文件（上传目录、可编辑配置等）：没有项目原件可还原，原样保留——
//     既不能用包内版本覆盖，更不能删除。
//
// 分流看原件存档里有没有该文件：有就写回，没有就留着。
// 在 disableRun 清理插件文件之后、预编译之前调用，预编译校验的才是禁用完成后的真实状态。
func RestoreProtectedFiles(uid string, protected []string, snap *Snapshot) ([]string, error) {
	if len(protected) == 0 {
		return nil, nil
	}
	if snap == nil {
		snap = NewSnapshot()
	}
	rt, err := LoadRuntime(uid)
	if err != nil {
		return nil, err
	}
	wanted := make(map[string]bool, len(protected))
	for _, p := range protected {
		wanted[filepath.ToSlash(strings.TrimSpace(p))] = true
	}
	originals, err := loadOriginals(uid)
	if err != nil {
		return nil, err
	}
	restored := make([]string, 0, len(rt.Files))
	for _, f := range rt.Files {
		if !wanted[f.Path] {
			continue
		}
		data, ok := originals[f.Path]
		if !ok {
			// 没有原件 = 该文件是插件带来的（项目原本不存在）：原样保留，不删不改
			if f.Origin != "" {
				return nil, fmt.Errorf("插件 %s 的受保护文件 %s 无对应项目原件备份可回滚，已原样保留，不删不改", uid, f.Path)
			}
			continue
		}
		// 回滚基准是窗口开始时的内容：此刻 protected 仍未被改动过（清理阶段跳过），
		// 捕获到的正是插件带来的那一份
		if exists, _, err := StatMD5(f.Path); err != nil {
			return nil, err
		} else if exists {
			if err := snap.Capture(f.Path); err != nil {
				return nil, err
			}
		}
		if err := writeFileAll(f.Path, data); err != nil {
			return nil, err
		}
		restored = append(restored, f.Path)
	}
	return restored, nil
}
