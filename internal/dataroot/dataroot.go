// Package dataroot 是**归墟自己家底的唯一口径**。
//
// 为什么单独成一个包：`internal/platform/windows/singleinstance` 里原本自带一份
// 数据根算法，并在注释里写明「等第二个消费者出现就挪成独立包，
// **不许两份口径各写一遍**」（见该文件 RuntimeDir 的注）。
// 接管（adopt）能力就是那个第二个消费者 —— 于是这一步必须做，
// 而不是再抄一份。
//
// # 落位契约
//
//	<root>/versions/<id>/<version>/   两层嵌套：先软件后版本
//	<root>/data/<id>/                 不随软件版本变化的功能数据
//	<root>/state/guixu.json           归墟**自己的**账（唯一事实源）
//	<root>/runtime/                   单实例锁等运行时文件
//
// 为什么选两层而不是扁平的 `<id>_<version>` 命名：
//
//   - 扁平形状里版本号与 ID 靠一个 `_` 分隔 —— 而实测 ID 本身就含下划线
//     （`subnetdesk`/`guoheview` 还好，但 `flclash_0.9.3.zip` 这种**同级混着 zip**
//     的现场，以及 `.removing-<ts>` 残留，都让"拆名字反推版本"成为踩坑源，
//     实测 21 个目录条目里有 3 个不是干净的版本目录）；
//   - 两层不需要解析目录名，版本目录直接按 ID 索引。
package dataroot

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
)

// Root 返回归墟的数据根。解析链（机主 2026-12-11 裁定，最简形态）：
//
//  1. startupBinding：进程内显式绑定（guixu.bind 在包初始化读入；测试注入同名变量）；
//  2. GUIXU_DATA_ROOT：环境变量覆盖（测试隔离与即时启动用，语义等同 --root）；
//  3. exe 同级 `guixudata\`：**没有就自动建**——裸 exe 双击即活，数据永远跟着 exe 走；
//  4. 末级 Temp 兜底：exe 目录只读（光盘/权限）时给一个绝对可写位，绝不静默失败。
//
// %APPDATA% 不再参与解析（旧"用户数据目录兜底"已按裁定退役）。
// 这条口径**只在本包实现一次**，其它包一律调本包，不许另写。
func Root() string {
	if startupBinding != "" {
		return startupBinding
	}
	if env := strings.TrimSpace(os.Getenv("GUIXU_DATA_ROOT")); env != "" {
		return filepath.Clean(env)
	}
	return autoRoot()
}

// SiblingDirName 是 exe 同级数据目录的定名（对应"单个 exe 就地安家"形态）。
const SiblingDirName = "guixudata"

var (
	autoOnce sync.Once
	autoHome string
)

func autoRoot() string {
	autoOnce.Do(func() {
		if exe, err := os.Executable(); err == nil {
			sib := filepath.Join(filepath.Dir(exe), SiblingDirName)
			if err := os.MkdirAll(sib, 0o700); err == nil {
				autoHome = sib
				return
			}
		}
		autoHome = filepath.Join(os.TempDir(), "guixu")
	})
	return autoHome
}

// TmpInfix 是落位树里**中间态目录**的名字标记（装机与迁移共用一份口径）。
//
// 为什么要统一：临时目录混在 `<root>/versions/<id>/` 下面，一旦被当成"装好的版本"
// 就会出现"界面上有一版、起不来"的谎。旧实现现场就是这样留下的残骸
// （实测 旧实现侧 `flclash_0.8.98.removing-<ts>` 空目录、旧实现侧两枚空版本目录）。
// 判据 own-layout 把带这个标记的目录**一律判红**，所以谁造的一眼就能认出来。
const TmpInfix = ".tmp-"

// RemovingInfix 是"撤销中"的标记（本程序不产它，但要认得旧家留下的）。
const RemovingInfix = ".removing-"

// IsResidue 判断一个版本目录名是不是中间态残骸。
func IsResidue(name string) bool {
	return strings.Contains(name, TmpInfix) || strings.Contains(name, RemovingInfix)
}

// VersionsDir 是托管版本的落位根：<root>/versions。
func VersionsDir() string { return VersionsDirIn(Root()) }

// DataDirName is the root entry for persistent feature data.
const DataDirName = "data"

// DataDirIn 返回功能数据根：<root>/data。
func DataDirIn(root string) string { return filepath.Join(root, DataDirName) }

// FeatureDataDirIn 返回指定功能不随版本变化的数据目录。
func FeatureDataDirIn(root, id string) string { return filepath.Join(DataDirIn(root), id) }

// StateDir 是账本目录：<root>/state。
func StateDir() string { return filepath.Join(Root(), "state") }

// RuntimeDir 是运行时目录（单实例锁等）：<root>/runtime。
func RuntimeDir() string { return filepath.Join(Root(), "runtime") }

// CacheDir 是瞬态缓存目录（下载的安装包、GitHub 发布清单缓存等）：<root>/cache。
//
// 与 state 的分工：这里是**丢了也不坏**的加速件 —— 账本在 state，判定在判据；
// 缓存只省网络，不承载事实。
func CacheDir() string { return CacheDirIn(Root()) }

// CacheDirIn 是指定根版本（测试口径，同上）。
func CacheDirIn(root string) string { return filepath.Join(root, "cache") }

// ReleasesCacheFile 是 GitHub 发布清单缓存的落盘路径：<root>/cache/releases.json。
//
// 只装清单行、ETag 与取数时刻（公开数据 + 不敏感的校验器）；
// token 是密钥，永远不落盘（红线）。
func ReleasesCacheFile() string { return filepath.Join(CacheDir(), "releases.json") }

// ReleasesCacheFileIn 是指定根版本。
func ReleasesCacheFileIn(root string) string { return filepath.Join(CacheDirIn(root), "releases.json") }

// SoftwareDir 返回某家软件在归墟根下的目录：<root>/versions/<id>。
func SoftwareDir(id string) string { return SoftwareDirIn(Root(), id) }

// VersionDir 返回某家某版在归墟根下的目录：<root>/versions/<id>/<version>。
//
// **版本号必须先归一**（剥掉前导 v）—— 否则账的口径与现场名字对不上，
// 会造出一堆假漂移（红线 F5 同源）。本包不做归一：归一是版本位的职责
// （internal/engine/version.go 的 NormalizeVersion），这里只拼路径。
func VersionDir(id, version string) string { return VersionDirIn(Root(), id, version) }

// VersionsDirIn / SoftwareDirIn / VersionDirIn 是同一套契约的**指定根**版本。
//
// 为什么要两套：判据与测试要在临时目录里造现场来验证自己抓得住红
// （红线 D8），只能吃显式传入的根；只给"默认根"的函数就没法测。
// 两套共用一份拼法，口径不会分叉。
func VersionsDirIn(root string) string { return filepath.Join(root, "versions") }

// SoftwareDirIn 返回 <root>/versions/<id>。
func SoftwareDirIn(root, id string) string { return filepath.Join(VersionsDirIn(root), id) }

// VersionDirIn 返回 <root>/versions/<id>/<version>。
func VersionDirIn(root, id, version string) string {
	return filepath.Join(SoftwareDirIn(root, id), version)
}
