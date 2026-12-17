package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
	"github.com/vivaui/viva/app"
	vivaui "github.com/vivaui/viva/ui"
	"guixu/internal/dataroot"
	"guixu/internal/engine"
	"guixu/internal/environment/detect"
	"guixu/internal/mcpwizard"
	"guixu/internal/spec"
)

type scopedHost struct{ id, label string }

func scopedServer(s spec.Spec, host scopedHost) mcpwizard.ServerSpec {
	return mcpwizard.ServerSpec{Name: s.MCP.Name, Exact: true, Env: map[string]string{s.MCP.UnsetProfileEnv: ""}, Args: append(slices.Clone(s.MCP.Args),
		"--host", host.id, "--access", "observe", "--allow-tool", "list_hosts", "--allow-tool", "host_resources",
		"--allow-tool", "sftp_list", "--allow-tool", "sftp_read", "--allow-tool", "sftp_stat", "--allow-tool", "sftp_checksum")}
}

// Query Motty's supported interface, not its private SQLite schema. Listing
// authorized hosts does not connect to any remote host.
func discoverScopedHosts(exe string, rule *spec.MCPRule) ([]scopedHost, error) {
	return runScopedCatalog(exe, rule.UnsetProfileEnv, append(slices.Clone(rule.Args), "--access", "observe", "--allow-tool", "list_hosts"))
}

func runScopedCatalog(exe, envKey string, args []string) ([]scopedHost, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	tr := transport.NewStdioWithOptions(exe, nil, args, transport.WithCommandFunc(func(ctx context.Context, exe string, _ []string, args []string) (*exec.Cmd, error) {
		cmd := exec.CommandContext(ctx, exe, args...)
		cmd.Dir = filepath.Dir(exe)
		// An inherited override would bypass the portable sibling, including
		// its vault. Empty values are ignored by the upstream resolver.
		cmd.Env = append(cmd.Environ(), envKey+"=")
		return cmd, nil
	}))
	if err := tr.Start(ctx); err != nil {
		return nil, err
	}
	stderr := tr.Stderr()
	go func() { _, _ = io.Copy(io.Discard, stderr) }()
	c := client.NewClient(tr)
	defer c.Close()
	if err := c.Start(ctx); err != nil {
		return nil, err
	}
	init := mcp.InitializeRequest{Params: mcp.InitializeParams{ProtocolVersion: mcp.LATEST_PROTOCOL_VERSION, ClientInfo: mcp.Implementation{Name: "guixu", Version: Version}}}
	if _, err := c.Initialize(ctx, init); err != nil {
		return nil, fmt.Errorf("无法打开后台 MCP（请检查该版本能否读取 Motty 资料）：%w", err)
	}
	var request mcp.CallToolRequest
	request.Params.Name = "list_hosts"
	result, err := c.CallTool(ctx, request)
	if err != nil {
		return nil, err
	}
	if result.IsError {
		return nil, errors.New("后台 MCP 未能读取已授权主机，请检查 Motty 的资料和主机授权")
	}
	var hosts []scopedHost
	for _, item := range result.Content {
		text, ok := mcp.AsTextContent(item)
		if !ok {
			continue
		}
		for line := range strings.SplitSeq(text.Text, "\n") {
			id, label, ok := strings.Cut(line, ": ")
			// Stable Motty catalog IDs. Do not register free text labels as
			// selectors: a future host could take over a name or address.
			if !ok || !validScopedHostID(id) {
				continue
			}
			hosts = append(hosts, scopedHost{id, label})
		}
	}
	return hosts, nil
}

func validScopedHostID(id string) bool {
	tail, ok := strings.CutPrefix(id, "host_")
	return ok && tail != "" && strings.IndexFunc(tail, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) < 0
}

func registeredScopedHost(s spec.Spec, exe string, hosts []scopedHost) scopedHost {
	args := mcpwizard.RegisteredArgs(detect.ToolOmp, s.MCP.Name, exe)
	for i := 0; i+1 < len(args); i++ {
		if args[i] != "--host" || !validScopedHostID(args[i+1]) {
			continue
		}
		host := scopedHost{args[i+1], args[i+1] + "（已登记）"}
		if index := slices.IndexFunc(hosts, func(h scopedHost) bool { return h.id == host.id }); index >= 0 {
			host = hosts[index]
		}
		if _, attached, _, _ := mcpwizard.Inspect(detect.ToolOmp, scopedServer(s, host), exe); attached {
			return host
		}
	}
	return scopedHost{}
}

func scopedMCPControls(s spec.Spec, inv *app.Invalidator) func(vivaui.C) {
	var hosts []scopedHost
	var selected, registered scopedHost
	var loadedExe, note string
	var busy bool
	return func(c vivaui.C) {
		managementSection(c, "接入 OMP", func() {
			vivaui.Wrap(c, "只读接入一台 "+s.NameCN+" 已授权的 SSH 主机；不开放命令执行，也不需要常开窗口。")
			if vivaui.Button(c.Key("mcp-host-discover"), "读取已授权主机").Outline().Disabled(busy).Clicked() {
				busy, note = true, "正在读取 Motty 已授权的主机…"
				go func() {
					exe, err := activeAnchorExe(s.ID)
					if err == nil {
						err = engine.PrepareActiveProfile(dataroot.Root(), s.ID, exe)
					}
					var found []scopedHost
					if err == nil {
						found, err = discoverScopedHosts(exe, s.MCP)
					}
					existing := registeredScopedHost(s, exe, found)
					inv.Post(func() {
						busy, hosts, registered, loadedExe = false, found, existing, exe
						selected, note = existing, ""
						if err != nil {
							note = err.Error()
						} else if len(found) == 0 {
							note = "没有已授权的 SSH 主机。请在 " + s.NameCN + " → 主机设置 → 高级开启「允许 MCP 代理主动连接此主机」。"
						} else if selected.id == "" && len(found) == 1 {
							selected = found[0]
						}
					})
				}()
			}
			if len(hosts) > 0 && registered.id == "" {
				vivaui.Select(c.Key("mcp-host"), &selected, hosts, func(h scopedHost) string { return h.label }).FillWidth().Disabled(busy)
			}
			if registered.id != "" {
				vivaui.Wrap(c, "已接入："+registered.label)
			}
			if len(hosts) > 0 || registered.id != "" {
				label := "接入 OMP"
				if registered.id != "" {
					label = "取消接入"
				}
				if vivaui.Button(c.Key("mcp-host-attach"), label).Disabled(busy || selected.id == "").Clicked() {
					host := selected
					if registered.id != "" {
						host = registered
					}
					exe, err := activeAnchorExe(s.ID)
					note = ""
					if err == nil && !strings.EqualFold(exe, loadedExe) {
						err = errors.New("生效版本已变化，请重新读取主机")
					}
					if err == nil {
						sv := scopedServer(s, host)
						if registered.id == "" {
							note, err = mcpwizard.AttachServer(detect.ToolOmp, sv, exe)
							if err == nil {
								registered = host
							}
						} else {
							note, err = mcpwizard.DetachServer(detect.ToolOmp, sv, exe)
							if err == nil {
								registered = scopedHost{}
							}
						}
					}
					if err != nil {
						note = err.Error()
					}
				}
			}
			if note != "" {
				vivaui.Wrap(c, note)
			}
			vivaui.Wrap(c, "接入或取消后，在 OMP 执行 /mcp reload 或重启 OMP。已有其他登记不会被覆盖。资料存放在归墟数据目录，不随卸载版本删除。").Muted()
		})
	}
}
