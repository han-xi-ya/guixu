package mcp

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"guixu/internal/engine"
)

// 归墟自产日志的口径（写侧见 cmd/guixu/window_logs.go，封闭词表）：
// 一天一份 <root>/logs/guixu-window-YYYY-MM-DD.log，每行「RFC3339 时刻 + 事件」，
// 事件只有 opened / hidden / restored / closed 四种——本就无路径、无命令、无密钥，
// 内容如实返回即可。
const (
	logFilePrefix  = "guixu-window-"
	logFileSuffix  = ".log"
	logDirName     = "logs"
	logTailDefault = 200
	logTailMax     = 5000
	logLineMax     = 64 << 10 // 单行上限：窗口日志行不过几十字节，越线即文件异常
	logFileMax     = 8 << 20  // 读量闸：正常一天远达不到，触线说明日志被撑坏
)

// logEvents 是事件词表（level 参数按它校验，词表外的值不是笔误就是误解口径）。
var logEvents = map[string]bool{"opened": true, "hidden": true, "restored": true, "closed": true}

// readWindowLog 按白名单文件名在日志目录内取一天的一份，跑过滤并截尾。
// 双闸：文件名只能由合法日期拼成（过 filepath.IsLocal）+ 读只走 os.Root
// 目录句柄（内核侧钉死在 logs 目录内，符号链接与 .. 都出不去）。
func readWindowLog(root, date, level, keyword string, tail int) (resultPayload, error) {
	name := logFilePrefix + date + logFileSuffix
	if !filepath.IsLocal(name) || filepath.Base(name) != name ||
		!strings.HasPrefix(name, logFilePrefix) || !strings.HasSuffix(name, logFileSuffix) {
		return nil, fmt.Errorf("日志文件名不合白名单（只许 %s<日期>%s）", logFilePrefix, logFileSuffix)
	}
	dir, err := os.OpenRoot(filepath.Join(root, logDirName))
	if err != nil {
		return nil, fmt.Errorf("日志目录不可用：%w", err)
	}
	defer dir.Close()
	info, err := dir.Stat(name)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf("%s 不存在（那天归墟没跑过，或日志已按保留期清理）", name)
		}
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s 不是常规文件，拒读", name)
	}
	if info.Size() > logFileMax {
		return nil, fmt.Errorf("%s 异常庞大（%d 字节），拒读", name, info.Size())
	}
	f, err := dir.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	var (
		lines   []string // 过滤命中的行（时间正序，只留最后 tail 条）
		total   int      // 文件原始行数
		matched int      // 过滤命中数（可能大于 returned）
	)
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), logLineMax)
	for sc.Scan() {
		total++
		line := sc.Text()
		if !matchLogLine(line, level, keyword) {
			continue
		}
		matched++
		if len(lines) < tail {
			lines = append(lines, line)
		} else {
			// 环形截尾：只留最后 tail 行，丢多少如实记账。
			lines = append(lines[1:], line)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("读日志失败（行超 %d 字节即视为文件损坏）：%w", logLineMax, err)
	}
	payload := resultPayload{
		"date":      date,
		"file":      name,
		"total":     total,
		"matched":   matched,
		"returned":  len(lines),
		"truncated": matched > len(lines),
		"lines":     lines,
	}
	if lines == nil {
		payload["lines"] = []string{}
	}
	if total > 0 && len(lines) == 0 {
		payload["note"] = "该日志有内容，但没有行命中过滤条件"
	}
	return payload, nil
}

// matchLogLine 判一行是否命中：level 比事件词（行式「时刻 事件」），keyword 子串匹配整行。
func matchLogLine(line, level, keyword string) bool {
	if level != "" {
		_, event, _ := strings.Cut(line, " ")
		if !strings.EqualFold(strings.TrimSpace(event), level) {
			return false
		}
	}
	if keyword != "" && !strings.Contains(strings.ToLower(line), strings.ToLower(keyword)) {
		return false
	}
	return true
}

// logsHandler 组 guixu_log_read 的处理器。
func logsHandler(ownRoot string) server.ToolHandlerFunc {
	return func(_ context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		root := engine.LocalProcess{OwnRoot: ownRoot}.Root()
		date := req.GetString("date", "")
		if date == "" {
			date = time.Now().Format(time.DateOnly)
		} else {
			d, err := time.Parse(time.DateOnly, strings.TrimSpace(date))
			if err != nil || d.Format(time.DateOnly) != strings.TrimSpace(date) {
				return mcp.NewToolResultErrorf("date 须为 YYYY-MM-DD 完整日期（如 %s），收到 %q", time.Now().Format(time.DateOnly), date), nil
			}
		}
		level := strings.TrimSpace(req.GetString("level", ""))
		if level != "" && !logEvents[strings.ToLower(level)] {
			return mcp.NewToolResultErrorf("level 只认窗口事件词 %s，收到 %q", strings.Join(sortedWords(logEvents), "/"), level), nil
		}
		keyword := req.GetString("keyword", "")
		tail := req.GetInt("tail", logTailDefault)
		if tail < 1 {
			tail = logTailDefault
		}
		clamped := tail > logTailMax
		if clamped {
			tail = logTailMax
		}
		payload, err := readWindowLog(root, date, strings.ToLower(level), keyword, tail)
		if err != nil {
			return mcp.NewToolResultErrorf("%v", err), nil
		}
		if clamped {
			payload["note"] = joinNotes(payload["note"], fmt.Sprintf("tail 已钳到上限 %d 行", logTailMax))
		}
		return textResult(payload)
	}
}

// joinNotes 把新说明接到既有的 note 后面（已有为空时只留新的一句）。
func joinNotes(existing any, extra string) string {
	s, _ := existing.(string)
	if s == "" {
		return extra
	}
	return s + "；" + extra
}

// sortedWords 把集合键排序拼串（错误文案要稳定，不给模型看随机序）。
func sortedWords(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	for i := 1; i < len(out); i++ {
		for j := i; j > 0 && out[j] < out[j-1]; j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// logReadTool 声明日志回读工具（只读、只碰自己数据根里的一份白名单文件）。
func logReadTool() mcp.Tool {
	return mcp.NewTool(toolLogRead,
		mcp.WithDescription("tail 归墟自身运行日志（只读，纯本机）：日志在归墟数据根 logs/ 下、"+
			"一天一份 guixu-window-YYYY-MM-DD.log，每行「RFC3339 时刻 + 窗口事件」，"+
			"事件封闭词表：opened / hidden / restored / closed（本就脱敏，无路径无命令）。"+
			"参数：date（YYYY-MM-DD，默认今天）、level（按事件词过滤）、keyword（整行子串过滤，忽略大小写）、"+
			"tail（返回行数上限，默认 200、最大 5000；命中更多时截尾并如实标 truncated）。"+
			"只许读该目录下白名单命名的当日文件，绝不越目录、不读其它任何文件。"),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithString("date", mcp.Description("要读哪一天（YYYY-MM-DD），默认今天")),
		mcp.WithString("level", mcp.Description("只回该事件的行（opened/hidden/restored/closed 之一），留空不过滤")),
		mcp.WithString("keyword", mcp.Description("整行子串过滤（忽略大小写），留空不过滤")),
		mcp.WithNumber("tail", mcp.Description("返回行数上限（默认 200，最大 5000），命中更多时截尾并标注 truncated")),
	)
}
