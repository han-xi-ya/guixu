package spec

// ArchiveSources are catalog entries for opaque release files, never launch targets.
// These are routed separately from the executable registry.
//
// 2026-12-11：heukms 已迁为完整托管家（RAR 解包落位 + 启动，见 spec/heukms.go）——
// 机主裁定"只归档不执行"的旧前提不再成立。机制保留给将来真正不可执行的包；
// 上一制在 archives/<id>/ 留过的原包属旧现场遗迹，判据与版本表都不再看它。
func ArchiveSources() []Spec {
	return nil
}
