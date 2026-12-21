package main

// frpc_domain_windows.go —— frpc 穿透项目的领域模型、项目库与 TOML 生成/解析。
// 口径照搬 hanxi frpc 模块：一份配置 = 一个项目 = 一个实例；屏上的 TOML 由
// 项目结构生成（v0.53+ 格式），机主手写的 TOML（新旧两种格式）经解析导入入库。

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pelletier/go-toml/v2"
)

// frpcServer 是服务端连接配置（项目级）。
type frpcServer struct {
	Addr     string `json:"addr"`
	Port     int    `json:"port"`
	Token    string `json:"token,omitempty"`
	Protocol string `json:"protocol,omitempty"` // tcp(默认)|kcp|quic|websocket|wss
	ProxyURL string `json:"proxyUrl,omitempty"` // socks5://... | http://...
	TLS      bool   `json:"tls,omitempty"`
	Encrypt  bool   `json:"encrypt,omitempty"`  // 项目级传输加密 → 下发到每条规则
	Compress bool   `json:"compress,omitempty"` // 项目级压缩 → 下发到每条规则
	LogLevel string `json:"logLevel,omitempty"` // trace|debug|info(默认)|warn|error
}

// frpcProxy 是一条隧道规则；Visitor 为真时走 [[visitors]]（仅 stcp/xtcp）。
type frpcProxy struct {
	Name        string `json:"name"`
	Type        string `json:"type"` // tcp|udp|http|https|stcp|xtcp
	Visitor     bool   `json:"visitor,omitempty"`
	LocalIP     string `json:"localIp,omitempty"`
	LocalPort   int    `json:"localPort,omitempty"`
	RemotePort  int    `json:"remotePort,omitempty"`
	Subdomain   string `json:"subdomain,omitempty"`
	Domains     string `json:"domains,omitempty"` // 逗号分隔（http/https customDomains）
	SecretKey   string `json:"secretKey,omitempty"`
	ServerName  string `json:"serverName,omitempty"` // visitor：目标规则名
	BindAddr    string `json:"bindAddr,omitempty"`   // visitor：本地监听地址
	BindPort    int    `json:"bindPort,omitempty"`   // visitor：本地监听端口
	HostRewrite string `json:"hostRewrite,omitempty"`
	PPVersion   string `json:"ppVersion,omitempty"` // ""|v1|v2 真实 IP 透传
	Bandwidth   string `json:"bandwidth,omitempty"` // 如 "1MB"、"500KB"
	Encrypt     bool   `json:"encrypt,omitempty"`   // 规则级传输加密
}

// frpcProject 一个穿透项目；Version 绑定归墟落位树里的版本号（X.Y.Z，不带前导 v）。
type frpcProject struct {
	ID        string      `json:"id"`
	Name      string      `json:"name"`
	Server    frpcServer  `json:"server"`
	Proxies   []frpcProxy `json:"proxies"`
	Version   string      `json:"version"`
	CreatedAt string      `json:"createdAt"`
	UpdatedAt string      `json:"updatedAt"`
}

// ---- 项目库（严格档：损坏驻留 loadErr，禁止以空库覆盖落盘文件）----

type frpcProjectDB struct {
	file     string
	projects []frpcProject
	loadErr  error
}

func openFrpcProjects(file string) *frpcProjectDB {
	db := &frpcProjectDB{file: file}
	db.loadErr = db.reload()
	return db
}

func (db *frpcProjectDB) reload() error {
	raw, err := os.ReadFile(db.file)
	if errors.Is(err, os.ErrNotExist) {
		db.projects = nil
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取项目库失败：%w", err)
	}
	var data struct {
		Projects []frpcProject `json:"projects"`
	}
	if json.Unmarshal(raw, &data) != nil {
		return errors.New("项目库不是合法 JSON，已拒绝覆盖写入；请修复或移除 " + filepath.Base(db.file))
	}
	for i := range data.Projects {
		if data.Projects[i].ID == "" {
			data.Projects[i].ID = newFrpcID()
		}
		// 旧项目库里存的是上游标签 vX.Y.Z：读入即归一成落位版本号。
		data.Projects[i].Version = frpcCanonicalVersion(data.Projects[i].Version)
	}
	db.projects = data.Projects
	return nil
}

func (db *frpcProjectDB) save() error {
	if db.loadErr != nil {
		return db.loadErr // 损坏档在机主处置前一律拒写（hanxi 同纪律）
	}
	data := struct {
		Projects  []frpcProject `json:"projects"`
		UpdatedAt string        `json:"updatedAt"`
	}{db.projects, time.Now().Format("2006-01-02 15:04:05")}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return err
	}
	if err = os.MkdirAll(filepath.Dir(db.file), 0o700); err != nil {
		return err
	}
	tmp := db.file + ".writing"
	if err = os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	if err = os.Rename(tmp, db.file); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func newFrpcID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		for i := range b {
			b[i] = byte(time.Now().UnixNano() >> (8 * i))
		}
	}
	return fmt.Sprintf("p%x", b)
}

// ---- TOML 生成（v0.53+；hanxi docgen 同规则）----

type gxTomlAuth struct {
	Method string `toml:"method"`
	Token  string `toml:"token"`
}
type gxTomlLog struct {
	Level string `toml:"level"`
}
type gxTomlTLS struct {
	Enable *bool `toml:"enable"`
}
type gxTomlServerTransport struct {
	Protocol string    `toml:"protocol,omitempty"`
	ProxyURL string    `toml:"proxyURL,omitempty"`
	TLS      gxTomlTLS `toml:"tls"`
}
type gxTomlProxyTransport struct {
	UseEncryption        bool   `toml:"useEncryption"`
	UseCompression       bool   `toml:"useCompression"`
	ProxyProtocolVersion string `toml:"proxyProtocolVersion,omitempty"`
	BandwidthLimit       string `toml:"bandwidthLimit,omitempty"`
}
type gxTomlProxy struct {
	Name              string               `toml:"name"`
	Type              string               `toml:"type"`
	LocalIP           string               `toml:"localIP"`
	LocalPort         int                  `toml:"localPort"`
	RemotePort        int                  `toml:"remotePort,omitempty"`
	CustomDomains     []string             `toml:"customDomains,omitempty"`
	Subdomain         string               `toml:"subdomain,omitempty"`
	SecretKey         string               `toml:"secretKey,omitempty"`
	HostHeaderRewrite string               `toml:"hostHeaderRewrite,omitempty"`
	Transport         gxTomlProxyTransport `toml:"transport"`
}
type gxTomlVisitor struct {
	Name       string `toml:"name"`
	Type       string `toml:"type"`
	ServerName string `toml:"serverName"`
	SecretKey  string `toml:"secretKey,omitempty"`
	BindAddr   string `toml:"bindAddr"`
	BindPort   int    `toml:"bindPort"`
	Transport  struct {
		UseEncryption  bool `toml:"useEncryption"`
		UseCompression bool `toml:"useCompression"`
	} `toml:"transport"`
}
type gxTomlFile struct {
	ServerAddr string                `toml:"serverAddr"`
	ServerPort int                   `toml:"serverPort"`
	Auth       gxTomlAuth            `toml:"auth"`
	Log        gxTomlLog             `toml:"log"`
	Transport  gxTomlServerTransport `toml:"transport"`
	Proxies    []gxTomlProxy         `toml:"proxies,omitempty"`
	Visitors   []gxTomlVisitor       `toml:"visitors,omitempty"`
}

// frpcGenerateTOML 把项目序列化为 frpc 消费的配置正文；校验闸全在生成前。
func frpcGenerateTOML(p *frpcProject) (string, error) {
	addr := strings.TrimSpace(p.Server.Addr)
	if addr == "" {
		return "", errors.New("服务端地址不能为空")
	}
	if p.Server.Port <= 0 || p.Server.Port > 65535 {
		return "", fmt.Errorf("服务端端口无效：%d", p.Server.Port)
	}
	level := p.Server.LogLevel
	if level == "" {
		level = "info"
	}
	proto := strings.TrimSpace(p.Server.Protocol)
	if proto == "" {
		proto = "tcp"
	}
	tls := p.Server.TLS
	root := gxTomlFile{
		ServerAddr: addr,
		ServerPort: p.Server.Port,
		Auth:       gxTomlAuth{Method: "token", Token: p.Server.Token},
		Log:        gxTomlLog{Level: level},
		Transport:  gxTomlServerTransport{Protocol: proto, ProxyURL: strings.TrimSpace(p.Server.ProxyURL), TLS: gxTomlTLS{Enable: &tls}},
	}
	seen := map[string]bool{}
	for i, pr := range p.Proxies {
		name := strings.TrimSpace(pr.Name)
		if name == "" {
			return "", fmt.Errorf("第 %d 条规则名称不能为空", i+1)
		}
		if seen[name] {
			return "", fmt.Errorf("规则名称重复：%s", name)
		}
		seen[name] = true
		switch pr.Type {
		case "tcp", "udp", "http", "https", "stcp", "xtcp":
		default:
			return "", fmt.Errorf("规则 %s 类型不支持：%s", name, pr.Type)
		}
		localIP := strings.TrimSpace(pr.LocalIP)
		if localIP == "" {
			localIP = "127.0.0.1"
		}
		if pr.Visitor {
			if pr.Type != "stcp" && pr.Type != "xtcp" {
				return "", fmt.Errorf("访客端规则 %s 仅支持 stcp 或 xtcp，当前为 %s", name, pr.Type)
			}
			if strings.TrimSpace(pr.ServerName) == "" {
				return "", fmt.Errorf("访客端规则 %s 的目标服务名不能为空", name)
			}
			if pr.BindPort <= 0 || pr.BindPort > 65535 {
				return "", fmt.Errorf("访客端规则 %s 的本地绑定端口无效", name)
			}
			bindAddr := strings.TrimSpace(pr.BindAddr)
			if bindAddr == "" {
				bindAddr = "127.0.0.1"
			}
			v := gxTomlVisitor{Name: name, Type: pr.Type, ServerName: strings.TrimSpace(pr.ServerName), SecretKey: pr.SecretKey, BindAddr: bindAddr, BindPort: pr.BindPort}
			v.Transport.UseEncryption = pr.Encrypt || p.Server.Encrypt
			v.Transport.UseCompression = p.Server.Compress
			root.Visitors = append(root.Visitors, v)
			continue
		}
		if pr.LocalPort <= 0 || pr.LocalPort > 65535 {
			return "", fmt.Errorf("规则 %s 的本地端口无效", name)
		}
		proxy := gxTomlProxy{Name: name, Type: pr.Type, LocalIP: localIP, LocalPort: pr.LocalPort, Subdomain: strings.TrimSpace(pr.Subdomain), SecretKey: pr.SecretKey, HostHeaderRewrite: strings.TrimSpace(pr.HostRewrite)}
		for _, d := range strings.Split(pr.Domains, ",") {
			if d = strings.TrimSpace(d); d != "" {
				proxy.CustomDomains = append(proxy.CustomDomains, d)
			}
		}
		if pr.Type == "tcp" || pr.Type == "udp" {
			if pr.RemotePort <= 0 || pr.RemotePort > 65535 {
				return "", fmt.Errorf("规则 %s 的远程端口无效", name)
			}
			proxy.RemotePort = pr.RemotePort
		}
		proxy.Transport = gxTomlProxyTransport{UseEncryption: pr.Encrypt || p.Server.Encrypt, UseCompression: p.Server.Compress, ProxyProtocolVersion: strings.TrimSpace(pr.PPVersion), BandwidthLimit: strings.TrimSpace(pr.Bandwidth)}
		root.Proxies = append(root.Proxies, proxy)
	}
	raw, err := toml.Marshal(root)
	if err != nil {
		return "", fmt.Errorf("生成 TOML 失败：%w", err)
	}
	return string(raw), nil
}

// ---- TOML 解析（导入档：v0.53+ 新格式与 v0.x [common] 旧格式都认）----

type gxParseProxy struct {
	Name              string   `toml:"name"`
	Type              string   `toml:"type"`
	LocalIP           string   `toml:"localIP"`
	LocalPort         int      `toml:"localPort"`
	RemotePort        int      `toml:"remotePort"`
	CustomDomains     []string `toml:"customDomains"`
	Subdomain         string   `toml:"subdomain"`
	SecretKey         string   `toml:"secretKey"`
	HostHeaderRewrite string   `toml:"hostHeaderRewrite"`
	Transport         struct {
		UseEncryption        bool   `toml:"useEncryption"`
		UseCompression       bool   `toml:"useCompression"`
		ProxyProtocolVersion string `toml:"proxyProtocolVersion"`
		BandwidthLimit       string `toml:"bandwidthLimit"`
	} `toml:"transport"`
}
type gxParseVisitor struct {
	Name       string `toml:"name"`
	Type       string `toml:"type"`
	ServerName string `toml:"serverName"`
	SecretKey  string `toml:"secretKey"`
	BindAddr   string `toml:"bindAddr"`
	BindPort   int    `toml:"bindPort"`
	Transport  struct {
		UseEncryption  bool `toml:"useEncryption"`
		UseCompression bool `toml:"useCompression"`
	} `toml:"transport"`
}
type gxParseFile struct {
	ServerAddr string `toml:"serverAddr"`
	ServerPort int    `toml:"serverPort"`
	Auth       struct {
		Token string `toml:"token"`
	} `toml:"auth"`
	Log struct {
		Level string `toml:"level"`
	} `toml:"log"`
	Transport struct {
		Protocol string `toml:"protocol"`
		ProxyURL string `toml:"proxyURL"`
		TLS      struct {
			Enable *bool `toml:"enable"`
		} `toml:"tls"`
	} `toml:"transport"`
	Proxies  []gxParseProxy   `toml:"proxies"`
	Visitors []gxParseVisitor `toml:"visitors"`
}
type gxParseLegacy struct {
	Common struct {
		ServerAddr     string `toml:"server_addr"`
		ServerPort     int    `toml:"server_port"`
		Token          string `toml:"token"`
		TLSEnable      bool   `toml:"tls_enable"`
		UseEncryption  bool   `toml:"use_encryption"`
		UseCompression bool   `toml:"use_compression"`
		LogLevel       string `toml:"log_level"`
	} `toml:"common"`
	Proxies []struct {
		Name          string   `toml:"name"`
		Type          string   `toml:"type"`
		LocalIP       string   `toml:"local_ip"`
		LocalPort     int      `toml:"local_port"`
		RemotePort    int      `toml:"remote_port"`
		Subdomain     string   `toml:"subdomain"`
		SecretKey     string   `toml:"secret_key"`
		CustomDomains []string `toml:"custom_domains"`
	} `toml:"proxies"`
}

// frpcParseTOML 读回领域模型（hanxi projectFromNew 同口径：项目级加密/压缩
// 只在全部规则一致开启时回填为真）。
func frpcParseTOML(content string) (frpcProject, error) {
	var tf gxParseFile
	if toml.Unmarshal([]byte(content), &tf) == nil && tf.ServerAddr != "" {
		p := frpcProject{Server: frpcServer{
			Addr: tf.ServerAddr, Port: tf.ServerPort, Token: tf.Auth.Token,
			Protocol: orDefault(tf.Transport.Protocol, "tcp"), ProxyURL: tf.Transport.ProxyURL,
			TLS: tf.Transport.TLS.Enable == nil || *tf.Transport.TLS.Enable, LogLevel: tf.Log.Level,
		}}
		allEnc, anyEnc, allCmp, anyCmp := true, false, true, false
		for _, pr := range tf.Proxies {
			allEnc = allEnc && pr.Transport.UseEncryption
			anyEnc = anyEnc || pr.Transport.UseEncryption
			allCmp = allCmp && pr.Transport.UseCompression
			anyCmp = anyCmp || pr.Transport.UseCompression
			p.Proxies = append(p.Proxies, frpcProxy{
				Name: pr.Name, Type: pr.Type, LocalIP: orDefault(pr.LocalIP, "127.0.0.1"), LocalPort: pr.LocalPort,
				RemotePort: pr.RemotePort, Subdomain: pr.Subdomain, Domains: strings.Join(pr.CustomDomains, ", "),
				SecretKey: pr.SecretKey, HostRewrite: pr.HostHeaderRewrite, PPVersion: pr.Transport.ProxyProtocolVersion,
				Bandwidth: pr.Transport.BandwidthLimit, Encrypt: pr.Transport.UseEncryption,
			})
		}
		for _, v := range tf.Visitors {
			allEnc = allEnc && v.Transport.UseEncryption
			anyEnc = anyEnc || v.Transport.UseEncryption
			allCmp = allCmp && v.Transport.UseCompression
			anyCmp = anyCmp || v.Transport.UseCompression
			p.Proxies = append(p.Proxies, frpcProxy{
				Name: v.Name, Type: v.Type, Visitor: true, ServerName: v.ServerName, SecretKey: v.SecretKey,
				BindAddr: orDefault(v.BindAddr, "127.0.0.1"), BindPort: v.BindPort, Encrypt: v.Transport.UseEncryption,
			})
		}
		if len(tf.Proxies)+len(tf.Visitors) > 0 {
			p.Server.Encrypt = allEnc && anyEnc
			p.Server.Compress = allCmp && anyCmp
		}
		return p, nil
	}
	var old gxParseLegacy
	if toml.Unmarshal([]byte(content), &old) != nil {
		return frpcProject{}, errors.New("TOML 解析失败（新旧两种格式都不成）")
	}
	c := old.Common
	if c.ServerAddr == "" {
		return frpcProject{}, errors.New("未识别到有效的 frp 配置（缺 serverAddr / server_addr）")
	}
	p := frpcProject{Server: frpcServer{Addr: c.ServerAddr, Port: c.ServerPort, Token: c.Token, TLS: c.TLSEnable, Encrypt: c.UseEncryption, Compress: c.UseCompression, LogLevel: c.LogLevel}}
	for _, pr := range old.Proxies {
		p.Proxies = append(p.Proxies, frpcProxy{
			Name: pr.Name, Type: pr.Type, LocalIP: orDefault(pr.LocalIP, "127.0.0.1"), LocalPort: pr.LocalPort,
			RemotePort: pr.RemotePort, Subdomain: pr.Subdomain, Domains: strings.Join(pr.CustomDomains, ", "), SecretKey: pr.SecretKey,
		})
	}
	return p, nil
}

func orDefault(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}
