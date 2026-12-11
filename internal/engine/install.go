package engine

import (
	"fmt"

	"guixu/internal/spec"
)

// Installer 是**「装」位**的意图型接口。
//
// # 政策口径
//
// **装法只许有一套，且就是归墟这一套**（README 硬约束 2）：
// 下载-校验-解包-落位-记账全部自己实现，不遥控任何外部工具。
//
// # "装"分两条路，只有一条是长期能力
//
//	自己托管（host.go）  上游取数 → 校验官方摘要 → 解包 → 落位 → 记账  **装位走这条**
//	导入本机副本（adopt）  盘上已有副本 → 复核 → 搬进来           **机主点名才用**
//
// 两条都归墟自己实现，都不依赖外部工具的**程序**；区别在于 adopt 吃的是
// 盘上现成文件。所以判据 legacy-free-runtime 禁止界面与装链引用外部工具的数据根。
//
// # 取数必须过的闸（无摘要不装）
//
// 上游（GitHub Releases API）给每个资产带一份 `digest: "sha256:<hex>"`，
// 这是信任根。**没有它就不入围**，有它但下载字节对不上就地删除并报错 ——
// 摘要校验之外没有第二条取数口径，也不许留"跳过校验"的暗开关（红线 A2）。
type Installer interface {
	// Install 从 spec 指定的发布源取数、校验并落位，不启动程序。
	Install(id string, version string) error
}

// installSpecOK 校验一份 spec 的"装"位字段是否齐。
//
// 齐不齐必须在填数据时就判出来 —— 否则搬到一半才发现没有锚点，
// 只能靠人肉猜"哪个文件算这家的主体"（旧实现病根：引擎位不齐，DECISIONS.md:1143）。
func installSpecOK(s spec.Spec) error {
	switch {
	case s.Source.Kind == "":
		return fmt.Errorf("spec %q 缺来源种类，将来取数无从下手", s.ID)
	case s.Asset.Pattern == "":
		return fmt.Errorf("spec %q 缺资产匹配式，将来取数无从下手", s.ID)
	case s.Layout.Anchor == "":
		return fmt.Errorf("spec %q 缺落位锚点，接管与取数都无法确认装成功了", s.ID)
	}
	return hostedFormOK(s)
}
