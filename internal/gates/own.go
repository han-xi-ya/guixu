package gates

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/ledger"
	"guixu/internal/spec"
)

// 本文件的两条判据卡的是**接管之后**的现场 —— 也就是"只留归墟"这条目标的落地面。
//
// 为什么必须落成判据而不是文档里一句话：机主裁定旧实现会消失，
// 消失之后归墟自己的 `<root>/versions/` 树就是**唯一的软件落位**。
// 那棵树长歪（残留目录、账实不符、冒出没登记 spec 的家），
// 症状会在几个月后以"某家点不开、某家版本对不上"的形式出现，
// 而那时已没有别的账可对照 —— 只能现在卡住。

// OwnLayout：**归墟自己的落位树必须是 `<root>/versions/<id>/<version>/` 两层，
// 每个版本目录里必须有该家 spec 声明的锚点，且不许有中间态残留**。
//
// 四条子规矩与它们的由来（全部是实测踩过的坑）：
//
//  1. 两层嵌套 —— 归墟的口径（dataroot 写死），不是 旧实现的扁平 `<id>_<version>`；
//     扁平形状要靠拆目录名反推版本，实测 21 个条目里有 3 个不是干净版本目录
//     （`.zip` 同级文件、`.removing-<ts>` 残留、无版本号的裸目录）。
//  2. 版本目录名不许带前导 v —— 实测 旧实现的 `state` 写 `v0.14.0` 而目录是
//     `airsnip_0.14.0`，两边写法不同；不归一会造出一堆假漂移（红线 F5）。
//  3. 锚点必须在（根目录或**单层**包装目录）—— 没有锚点的版本目录
//     就是"装了一半"，界面上会显示一家装了但点不开的软件（红线 A2）。
//  4. `.adopting-` / `.removing-` 之类中间态一律算红 —— 这正是旧实现现场留着的病。
//
// 数据根还不存在时**跳过**（跳过 ≠ 通过，红线 E3）。
func OwnLayout() Result { return ownLayoutIn(dataroot.Root()) }

// Windows 枚举普通文件也可能返回不存在；只在路径本身不存在时跳过。
func missingVersionTree(path string, err error) bool {
	if !os.IsNotExist(err) {
		return false
	}
	_, statErr := os.Lstat(path)
	return os.IsNotExist(statErr)
}

func ownLayoutIn(root string) Result {
	const name = "own-layout"
	versionsDir := dataroot.VersionsDirIn(root)
	entries, err := os.ReadDir(versionsDir)
	if err != nil {
		if !missingVersionTree(versionsDir, err) {
			return Result{Name: name, Message: err.Error()}
		}
		return Result{
			Name:    name,
			Skipped: true,
			Message: fmt.Sprintf(
				"%s 不存在（还没接管过任何一家）—— 跳过 ≠ 通过；接管一次之后再跑这条才算真判过", versionsDir),
		}
	}
	var problems []string
	homeCount := 0
	for _, e := range entries {
		if !e.IsDir() {
			// 实测教训：现场曾有 `flclash_0.9.3.zip` 就与版本目录**同级躺着**。
			problems = append(problems, fmt.Sprintf("versions/ 下混着非目录条目 %s", e.Name()))
			continue
		}
		homeCount++
		id := e.Name()
		s, registered := spec.Get(id)
		if !registered {
			// 落位里有一家居然没登记 spec ⇒ 差异面从代码别处冒出来了（红线 F7 同族）。
			problems = append(problems, fmt.Sprintf("落位里的 %s 没有登记 spec，锚点无从校验", id))
		}
		vers, verr := os.ReadDir(filepath.Join(versionsDir, id))
		if verr != nil {
			problems = append(problems, fmt.Sprintf("%s 目录读不出来：%v", id, verr))
			continue
		}
		if len(vers) == 0 {
			// 实测教训：旧实现侧有 `bcu`、`heukms` 两枚**空目录**（装失败留下的）。
			problems = append(problems, fmt.Sprintf("%s 下面一个版本都没有（空目录 = 装失败的残骸）", id))
			continue
		}
		for _, v := range vers {
			if !v.IsDir() {
				problems = append(problems, fmt.Sprintf("%s 下混着非目录条目 %s", id, v.Name()))
				continue
			}
			vn := v.Name()
			if dataroot.IsResidue(vn) {
				problems = append(problems, fmt.Sprintf("%s/%s 是中间态残留（不许留在落位树里）", id, vn))
				continue
			}
			if hasVersionPrefix(vn) {
				problems = append(problems, fmt.Sprintf("%s/%s 版本号带了前导 v —— 归墟的口径是不带（红线 F5）", id, vn))
				continue
			}
			if !registered {
				continue // 没登记 spec 已经记过一条了，锚点无从判
			}
			dir := filepath.Join(versionsDir, id, vn)
			if _, aerr := engine.AnchorPath(dir, s); aerr != nil {
				problems = append(problems, fmt.Sprintf("%s/%s 没有锚点：%v", id, vn, aerr))
				continue
			}
			if emptyDir(dir) {
				problems = append(problems, fmt.Sprintf("%s/%s 是空目录", id, vn))
			}
		}
	}
	if len(problems) > 0 {
		return Result{Name: name, Message: fmt.Sprintf(
			"归墟自己的落位树不合契约（%d 处，树在 %s）：%s",
			len(problems), versionsDir, strings.Join(problems, "; "))}
	}
	if homeCount == 0 {
		return Result{Name: name, Skipped: true,
			Message: "versions/ 是空的 —— 跳过 ≠ 通过（还没接管任何一家）"}
	}
	return Result{Name: name, OK: true,
		Message: fmt.Sprintf("落位树合契约：%d 家，全部两层命名且有锚点", homeCount)}
}

// OwnLedgerTruth：**归墟自己的账必须与现场双向对得上**。
//
// 判四件事：
//
//  1. 账里记着的版本，盘上必须真有（账说有、盘上没有 = 谎报，红线 B5）；
//  2. 盘上真有的版本目录，账里必须记着（搬进来了却没登记 = 未来无从解释）；
//  3. 生效版本必须在已接管清单里（"生效版本磁盘上没有"是旧实现那枚死链快捷方式同族病）；
//  4. 账本里记的数据根必须与实际数据根一致（否则说明家被搬走、账还在原地）。
//
// 实测教训来源：旧实现的 `shortcuts.json` 记着 airsnip 的 `.lnk` 在桌面上，
// 实测那枚 .lnk 已经不在 —— **登记说有了、现场没有，就必须以现场为准并标红**。
//
// 账本还不存在时跳过（跳过 ≠ 通过）。
func OwnLedgerTruth() Result { return ownLedgerTruthIn(dataroot.Root()) }

func ownLedgerTruthIn(root string) Result {
	const name = "own-ledger-truth"
	led, err := ledger.ReadOwnLedger(root)
	if err != nil {
		return Result{Name: name, Message: err.Error()}
	}
	var problems []string
	if led.Root != "" && filepath.Clean(led.Root) != filepath.Clean(root) {
		problems = append(problems, fmt.Sprintf(
			"账本记的数据根是 %s，与实际的 %s 不一致", led.Root, root))
	}

	dir := dataroot.VersionsDirIn(root)
	homes, err := os.ReadDir(dir)
	if err != nil && !missingVersionTree(dir, err) {
		return Result{Name: name, Message: err.Error()}
	}
	for _, home := range homes {
		if !home.IsDir() {
			continue // own-layout reports loose files
		}
		versions, err := os.ReadDir(filepath.Join(dir, home.Name()))
		if err != nil {
			problems = append(problems, err.Error())
			continue
		}
		entry := led.Entries[home.Name()]
		for _, v := range versions {
			if !v.IsDir() || dataroot.IsResidue(v.Name()) {
				continue
			}
			if entry == nil || !contains(entry.Versions, v.Name()) {
				problems = append(problems, fmt.Sprintf("%s %s：盘上有这个版本目录，账里未登记版本", home.Name(), v.Name()))
			} else if _, ok := entry.Takeovers[v.Name()]; !ok {
				problems = append(problems, fmt.Sprintf("%s %s：盘上有这个版本目录，账里却没登记接管凭据", home.Name(), v.Name()))
			}
		}
	}

	for _, id := range sortedKeys(led.Entries) {
		e := led.Entries[id]
		for _, v := range e.Versions {
			if !ledger.InstalledHere(root, id, v) {
				problems = append(problems, fmt.Sprintf(
					"%s %s：账上记着已接管，盘上却没有 %s", id, v,
					dataroot.VersionDirIn(root, id, v)))
			}
		}
		if e.ActiveVersion != "" && !contains(e.Versions, e.ActiveVersion) {
			problems = append(problems, fmt.Sprintf(
				"%s：生效版本 %s 不在已接管清单里（%s）", id, e.ActiveVersion,
				strings.Join(e.Versions, ",")))
		}
	}
	if len(problems) > 0 {
		return Result{Name: name, Message: fmt.Sprintf(
			"归墟自己的账与现场对不上（%d 处）：%s", len(problems), strings.Join(problems, "; "))}
	}
	if len(led.Entries) == 0 {
		return Result{Name: name, Skipped: true,
			Message: "无已登记版本，也未发现落位版本 —— 跳过 ≠ 通过"}
	}
	return Result{Name: name, OK: true,
		Message: fmt.Sprintf("账与现场双向对得上：%d 家", len(led.Entries))}
}

// hasVersionPrefix 认 `v1.2.3` / `V1.2` 这种带前导 v 的版本目录名。
func hasVersionPrefix(name string) bool {
	if len(name) < 2 {
		return false
	}
	c := name[0]
	return (c == 'v' || c == 'V') && name[1] >= '0' && name[1] <= '9'
}

// sortedKeys 让判据的输出**稳定**（同一次现场跑两次结论必须一模一样，
// 否则"红字"每次内容不同，人会把偶发差异当成变化）。
func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// emptyDir 判断目录是否为空。
func emptyDir(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) == 0
}

// contains 判字符串切片。
func contains(in []string, s string) bool {
	for _, x := range in {
		if x == s {
			return true
		}
	}
	return false
}
