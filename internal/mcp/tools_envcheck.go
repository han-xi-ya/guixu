package mcp

import (
	"context"

	"github.com/mark3labs/mcp-go/mcp"
	"github.com/mark3labs/mcp-go/server"

	"guixu/internal/environment/detect"
)

// envDetector 是工具链体检的探测面（真装配 = detect 包的注册表；
// 表驱动测试注入假件，不碰真 PATH 与真命令）。
type envDetector interface {
	All(ctx context.Context) []detect.ToolInfo
	One(ctx context.Context, name string) (detect.ToolInfo, error)
}

// packageEnv 把 detect.RunAll / detect.RunOne 缝成 envDetector（纯转发，无第二套语义）。
type packageEnv struct{}

func (packageEnv) All(ctx context.Context) []detect.ToolInfo { return detect.RunAll(ctx) }

func (packageEnv) One(ctx context.Context, name string) (detect.ToolInfo, error) {
	return detect.RunOne(ctx, name)
}

// envRow 把一条探测结果折进模型可见载荷。字段与状态词全部沿用 detect
// 已有口径（installed/missing/error/store-stub；note 即面向用户的说明），
// 不在通道层另造一套判定。
func envRow(t detect.ToolInfo) resultPayload {
	return resultPayload{
		"name":    t.Name,
		"status":  string(t.Status),
		"version": t.Version,
		"path":    t.Path,
		"note":    t.Hint,
	}
}

// envcheckHandler 组 guixu_envcheck 的处理器：不带 name 查全表（已按可用性
// 排序），带 name 精确查一项；单项失败也如实出账（status 分档在工具级）。
func envcheckHandler(det envDetector) server.ToolHandlerFunc {
	return func(ctx context.Context, req mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		name := req.GetString("name", "")
		var rows []resultPayload
		if name != "" {
			info, err := det.One(ctx, name)
			if err != nil {
				return mcp.NewToolResultErrorf("环境探测失败：%v（不带 name 调用可查全部已注册项）", err), nil
			}
			rows = []resultPayload{envRow(info)}
		} else {
			all := det.All(ctx)
			rows = make([]resultPayload, 0, len(all))
			for _, info := range all {
				rows = append(rows, envRow(info))
			}
		}
		return textResult(resultPayload{"count": len(rows), "tools": rows})
	}
}

// envcheckTool 声明环境体检工具（只读：只执行工具的版本查询命令，
// 不安装、不修改任何东西）。
func envcheckTool() mcp.Tool {
	return mcp.NewTool(toolEnvcheck,
		mcp.WithDescription("本机开发工具链体检（只读，纯本机）：对已注册的每个工具做 "+
			"PATH 查找 + 版本命令探测，返回 name/status/version/path/note。"+
			"status 四档：installed、missing、error、store-stub（WindowsApps 商店存根）。"+
			"可选参数 name 按注册名精确查一项（先不带 name 查全表可得可用名）。"+
			"不安装、不修改任何环境，只回答『装没装、哪个版本、在哪』。"),
		mcp.WithReadOnlyHintAnnotation(true),
		mcp.WithDestructiveHintAnnotation(false),
		mcp.WithIdempotentHintAnnotation(true),
		mcp.WithOpenWorldHintAnnotation(false),
		mcp.WithString("name", mcp.Description("只查这一个注册名（如 git、node 等本机已注册项）；留空查全表")),
	)
}
