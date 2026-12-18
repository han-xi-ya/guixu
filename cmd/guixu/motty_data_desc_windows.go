package main

import (
	"strings"

	"guixu/internal/spec"
)

// mottyDataDesc 是 Motty 数据目录里各条目的用途说明（rel 为相对数据根、斜杠分隔）。
// 放在装配层：界面不认识具体软件，说明由这里注入（红线：具体差异只在数据/装配面）。
var mottyDataDesc = map[string]string{
	"icons":           "界面图标缓存",
	"logs":            "运行日志目录",
	"config.db":       "主机与连接配置（SQLite）",
	"config.db.bak":   "配置备份",
	"vault.json":      "凭据库：加密保存的主机口令 / 密钥",
	"vault.key":       "凭据库解密密钥",
	"known_hosts":     "SSH 受信主机指纹",
	"ai.db":           "AI 助手会话数据（SQLite）",
	"session-logs.db": "会话操作记录（SQLite）",
	"secrets-layout":  "凭据存储布局版本标记",
	"README.txt":      "归墟放置的数据目录说明",
	"logs/motty.log":  "主运行日志",
}

// mottyDataDescribe 返回某条目用途；未知文件对崩溃日志给通用说明，其余留空。
func mottyDataDescribe(id, rel string) string {
	if id != spec.AppMotty {
		return ""
	}
	if d, ok := mottyDataDesc[rel]; ok {
		return d
	}
	if strings.HasPrefix(rel, "logs/crash-") {
		return "崩溃日志"
	}
	return ""
}
