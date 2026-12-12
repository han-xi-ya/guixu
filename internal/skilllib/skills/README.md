# 归墟内置技能库

一枚技能 = 本目录下的一个子文件夹，必须含 `SKILL.md`（可带附属文件）。
放好后重新构建，「设置 → AI 接入 → Skills 管理」即可把它一键装进
Claude Code / Codex / omp 等客户端的技能目录；更新与卸载按内容哈希对账，
机主手改过的落地技能归墟拒覆盖、拒删除。

SKILL.md 约定：开头 YAML frontmatter 写 `name` 与 `description`
（description 会显示在面板上）。
