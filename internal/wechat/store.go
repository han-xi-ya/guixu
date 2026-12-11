package wechat

// store.go 是账号凭据的本地账：`<root>/state/wechat.json`。
//
// 与归墟其他现场文件同一口径（快捷轮盘的 guixu-wheel.json 同族）：
// 单进程内互斥 + 临时文件原子改名；**文件权限 0600**——botToken/contextToken
// 是登录凭据，明文只许躺在机主自己的数据根里，绝不进日志与界面回显。

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Account 是一个微信 ClawBot 账号的完整状态（凭据 + 会话游标 + 展示信息）。
type Account struct {
	ID                    string `json:"id"`
	RemarkName            string `json:"remarkName"`
	BotToken              string `json:"botToken"`
	IlinkBotID            string `json:"ilinkBotId"`
	IlinkUserID           string `json:"ilinkUserId"`
	ContextToken          string `json:"contextToken"`
	ContextTokenUpdatedAt string `json:"contextTokenUpdatedAt"`
	TargetUserID          string `json:"targetUserId"`
	BaseURL               string `json:"baseUrl"`
	CreatedAt             string `json:"createdAt"`
}

// doc 是 wechat.json 的落盘形状。
type doc struct {
	Accounts []Account `json:"accounts"`
}

// Store 读写账号账；构造无 IO，首次 Load 才读盘。
type Store struct {
	path   string
	mu     sync.Mutex
	data   doc
	loaded bool
}

// NewStore 指定 state/wechat.json 的完整路径。
func NewStore(path string) *Store {
	return &Store{path: path}
}

// Load 读盘（幂等）；文件不存在按空账处理，坏了如实报错——
// 凭据账不许被静默演成"没有账号"（归墟 A2 口径）。
func (s *Store) Load() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.loaded {
		return nil
	}
	b, err := os.ReadFile(s.path)
	if os.IsNotExist(err) {
		s.loaded = true
		return nil
	}
	if err != nil {
		return fmt.Errorf("读取微信账号账失败：%w", err)
	}
	var d doc
	if err := json.Unmarshal(b, &d); err != nil {
		return fmt.Errorf("微信账号账读不出来（%s）：%w", s.path, err)
	}
	s.data, s.loaded = d, true
	return nil
}

// Accounts 返回账号副本（调用方改不动底账）。
func (s *Store) Accounts() ([]Account, error) {
	if err := s.Load(); err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Account, len(s.data.Accounts))
	copy(out, s.data.Accounts)
	return out, nil
}

// AccountByID 按 ID 取一枚账号。
func (s *Store) AccountByID(id string) (Account, bool) {
	if err := s.Load(); err != nil {
		return Account{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.data.Accounts {
		if a.ID == id {
			return a, true
		}
	}
	return Account{}, false
}

// Update 在锁内改底账并落盘；fn 返回错误则不落盘。
func (s *Store) Update(fn func(accounts *[]Account) error) error {
	if err := s.Load(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := fn(&s.data.Accounts); err != nil {
		return err
	}
	return s.saveLocked()
}

// Upsert 新增或按 ID 覆盖一枚账号。
func (s *Store) Upsert(a Account) error {
	return s.Update(func(list *[]Account) error {
		for i := range *list {
			if (*list)[i].ID == a.ID {
				(*list)[i] = a
				return nil
			}
		}
		*list = append(*list, a)
		return nil
	})
}

// Delete 摘除一枚账号。
func (s *Store) Delete(id string) error {
	return s.Update(func(list *[]Account) error {
		out := (*list)[:0]
		for _, a := range *list {
			if a.ID != id {
				out = append(out, a)
			}
		}
		*list = out
		return nil
	})
}

// saveLocked 原子写（须持锁）：0600 临时文件 + Rename；Windows 上先删再改名。
func (s *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, s.path); err != nil {
		if rmErr := os.Remove(s.path); rmErr != nil && !os.IsNotExist(rmErr) {
			os.Remove(tmp)
			return fmt.Errorf("替换账号账失败：%w", rmErr)
		}
		if err := os.Rename(tmp, s.path); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	return nil
}

// nowStr 统一时间口径（与账里其他现场文件一致）。
func nowStr() string { return time.Now().Format("2006-01-02 15:04:05") }

// cleanID 归一账号 ID（空则按时刻造一枚）。
func cleanID(id string) string {
	if v := strings.TrimSpace(id); v != "" {
		return v
	}
	return fmt.Sprintf("wechat-%d", time.Now().Unix())
}
