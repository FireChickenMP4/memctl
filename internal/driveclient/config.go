package driveclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
)

// 配置相关常量：默认路径与覆盖用的环境变量名。
const (
	// DefaultConfigRelPath 是配置文件默认位置（相对 HOME）。
	DefaultConfigRelPath = ".config/memctl/config.json"
	// EnvConfig / EnvEndpoint / EnvToken / EnvNamespace 都是只覆盖单项的逃生口，
	// 便于在 CI 或临时会话里不落盘就切换环境。
	EnvConfig    = "MEMCTL_CONFIG"
	EnvEndpoint  = "MEMCTL_ENDPOINT"
	EnvToken     = "MEMCTL_TOKEN"
	EnvNamespace = "MEMCTL_NAMESPACE"

	// DefaultNamespace 是未配置 namespace 时使用的文档标题标签。
	// 文档标题形如 [MEM][<namespace>][global] PROFILE。
	DefaultNamespace = "ai"
)

// Config 是中转连接参数。
type Config struct {
	Endpoint  string `json:"endpoint"`
	Token     string `json:"token"`
	Namespace string `json:"namespace"`
}

// EffectiveNamespace 返回实际生效的命名空间：空值回退到默认值。
func (c Config) EffectiveNamespace() string {
	if ns := strings.TrimSpace(c.Namespace); ns != "" {
		return ns
	}
	return DefaultNamespace
}

// homeDirLookup 查询当前 uid 在 /etc/passwd 里的真实家目录。
// 独立成变量是为了单测能注入假实现，避免依赖运行机器的 passwd 内容。
var homeDirLookup = passwdHomeDir

func passwdHomeDir() (string, error) {
	u, err := user.LookupId(strconv.Itoa(os.Getuid()))
	if err != nil {
		return "", err
	}
	return u.HomeDir, nil
}

// ConfigPathCandidates 返回配置文件候选路径，按优先级排列：
//  1. MEMCTL_CONFIG（显式指定，命中后不再回退）
//  2. $HOME/.config/memctl/config.json
//  3. passwd 真实家目录下的同一路径
//
// 第 3 项是给把 $HOME 改写到隔离目录的工具用（多账号、沙箱、桌面环境
// 隔离启动等场景）：它们不需要复制 config.json，也能读到同一份凭证。
func ConfigPathCandidates() ([]string, error) {
	if p := strings.TrimSpace(os.Getenv(EnvConfig)); p != "" {
		return []string{p}, nil
	}
	var paths []string
	homeErr := error(nil)
	if home, err := os.UserHomeDir(); err != nil {
		homeErr = err
	} else if home != "" {
		paths = append(paths, filepath.Join(home, DefaultConfigRelPath))
	}
	real, err := homeDirLookup()
	if err == nil && real != "" {
		p := filepath.Join(real, DefaultConfigRelPath)
		if len(paths) == 0 || paths[0] != p {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		if homeErr != nil {
			return nil, fmt.Errorf("无法确定用户主目录: %w", homeErr)
		}
		return nil, errors.New("无法确定配置文件路径")
	}
	return paths, nil
}

// DefaultConfigPath 返回第一个实际存在的候选路径；都不存在时返回优先级最高的一个，
// 让后续错误信息指向用户最可能想创建的位置。
func DefaultConfigPath() (string, error) {
	paths, err := ConfigPathCandidates()
	if err != nil {
		return "", err
	}
	for _, p := range paths {
		if _, statErr := os.Stat(p); statErr == nil {
			return p, nil
		}
	}
	return paths[0], nil
}

// ErrConfigNotFound 表示配置文件不存在。独立成哨兵错误，方便 LoadConfig
// 区分「没文件但环境变量齐全」与真实读取失败。
var ErrConfigNotFound = errors.New("配置文件不存在")

// LoadConfig 读取并校验配置。优先级：环境变量 > 配置文件。
// 配置文件缺失但 MEMCTL_ENDPOINT 已给出时继续向下（供 CI / 临时会话不落盘使用），
// 其余情况返回带放置指引的错误。
func LoadConfig() (Config, error) {
	path, err := DefaultConfigPath()
	if err != nil {
		return Config{}, err
	}
	cfg, err := LoadConfigFrom(path)
	if err != nil {
		envOnly := errors.Is(err, ErrConfigNotFound) && strings.TrimSpace(os.Getenv(EnvEndpoint)) != ""
		if !envOnly {
			return Config{}, err
		}
		cfg = Config{}
	}
	return applyEnvOverrides(cfg), nil
}

// LoadConfigFrom 读取指定路径的配置文件，不做环境变量覆盖，便于单测逐项验证。
func LoadConfigFrom(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, fmt.Errorf("%w: %s\n创建方式：写入 {\"endpoint\":\"https://script.google.com/macros/s/<DEPLOY_ID>/exec\",\"token\":\"<共享 token>\"}（权限建议 600）", ErrConfigNotFound, path)
		}
		return Config{}, fmt.Errorf("无法读取配置文件 %s: %w", path, err)
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		// 不打印文件内容，避免把 token 写进错误文本。
		return Config{}, fmt.Errorf("配置文件 %s 不是合法 JSON: %w", path, err)
	}
	cfg.Endpoint = strings.TrimSpace(cfg.Endpoint)
	cfg.Token = strings.TrimSpace(cfg.Token)
	return cfg, nil
}

// applyEnvOverrides 用环境变量覆盖单项配置。空字符串视为未设置，
// 避免 IDE 里留一个空占位把配置文件顶掉。
func applyEnvOverrides(cfg Config) Config {
	if v := strings.TrimSpace(os.Getenv(EnvEndpoint)); v != "" {
		cfg.Endpoint = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvToken)); v != "" {
		cfg.Token = v
	}
	if v := strings.TrimSpace(os.Getenv(EnvNamespace)); v != "" {
		cfg.Namespace = v
	}
	return cfg
}

// Validate 校验配置可用性。endpoint 只允许 https，
// 例外是本地回环的 http（供 httptest / 本地 mock 使用）。
func (c Config) Validate() error {
	if c.Endpoint == "" {
		return errors.New("配置缺少 endpoint")
	}
	u, err := url.Parse(c.Endpoint)
	if err != nil {
		return fmt.Errorf("endpoint 不是合法 URL: %w", err)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return fmt.Errorf("endpoint 只允许 https，明文 http 仅限本机回环（当前 host: %s）", u.Hostname())
		}
	default:
		return fmt.Errorf("endpoint 协议不受支持: %q（只允许 https）", u.Scheme)
	}
	if u.Host == "" {
		return errors.New("endpoint 缺少主机名")
	}
	if c.Token == "" {
		return errors.New("配置缺少 token")
	}
	if err := validateNamespace(c.Namespace); err != nil {
		return err
	}
	return nil
}

// validateNamespace 拒绝会把文档标题结构写坏的字符：空白与方括号。
// 允许值为空（回落到 DefaultNamespace）。
func validateNamespace(ns string) error {
	if ns == "" {
		return nil
	}
	for _, r := range ns {
		if unicode.IsSpace(r) || r == '[' || r == ']' {
			return fmt.Errorf("namespace %q 含非法字符：不允许空白或方括号", ns)
		}
	}
	return nil
}

func isLoopbackHost(host string) bool {
	switch strings.ToLower(host) {
	case "127.0.0.1", "localhost", "::1":
		return true
	}
	return false
}
