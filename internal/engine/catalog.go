package engine

import (
	"fmt"
	"os"
	"strings"

	"guixu/internal/dataroot"
	"guixu/internal/spec"
)

// Catalog 是**「目录」位**的意图型接口：某家软件装在哪、靠什么认。
//
// 外头见过的落位形状并不统一（扁平命名与两层嵌套都有），
// ⇒ "装在哪"这件事必须先归一，上层（界面/引擎其它位）不许各自写一遍。
type Catalog interface {
	// InstalledPath 返回某家软件某版本在归墟账本里的安装目录。
	InstalledPath(id string, version string) (string, error)
	// Anchor 返回某家软件的落位锚点文件（如 airsnip.exe）。
	Anchor(id string) (string, error)
}

// OwnCatalog 是「目录」位的实现：只认**归墟自己家底**的落位。
//
// 为什么只认自己的树：目录位是"归墟按什么口径回答落位问题"的槽位，
// 外部工具的路径不受归墟控制；归墟的树由装链（host.go）与导入（adopt）维护。
type OwnCatalog struct {
	// Root 是归墟的数据根（空 = 用 dataroot.Root()）。
	Root string
}

func (c OwnCatalog) root() string {
	if c.Root != "" {
		return c.Root
	}
	return dataroot.Root()
}

// InstalledPath 返回某家某版在归墟里的目录，并**如实说不在**。
//
// 不在时返回错误而不是空串：空串会被上层拼成"根目录下的某个东西"，
// 那是最坏的一种含糊（红线 A2）。
func (c OwnCatalog) InstalledPath(id string, version string) (string, error) {
	if strings.TrimSpace(id) == "" {
		return "", fmt.Errorf("目录位：ID 不能为空")
	}
	v := NormalizeVersion(version)
	if v == "" {
		return "", fmt.Errorf("目录位：版本号不能为空（家 %s）", id)
	}
	dir := dataroot.VersionDirIn(c.root(), id, v)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", fmt.Errorf("家 %s 的版本 %s 不在归墟里（应落位 %s）—— 先接管它", id, v, dir)
	}
	return dir, nil
}

// Anchor 返回某家的落位锚点（来自 spec，本层不认识任何具体软件）。
func (c OwnCatalog) Anchor(id string) (string, error) {
	s, ok := spec.Get(id)
	if !ok {
		return "", fmt.Errorf("目录位：%s 没有登记 spec，无从知道锚点", id)
	}
	if s.Layout.Anchor == "" {
		return "", fmt.Errorf("目录位：spec %q 没填锚点", id)
	}
	return s.Layout.Anchor, nil
}

// CatalogSlot 返回目录位的实现。
func CatalogSlot() Catalog { return OwnCatalog{} }
