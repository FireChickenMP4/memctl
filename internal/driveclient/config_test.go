package driveclient

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// writeConfig 在临时目录写入配置文件并返回路径。
func writeConfig(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("写配置文件失败: %v", err)
	}
	return path
}

// clearEnv 清掉可能影响用例的环境变量，避免宿主机污染。
func clearEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{EnvConfig, EnvEndpoint, EnvToken, EnvNamespace} {
		t.Setenv(k, "")
	}
}

func TestLoadConfigFromFile(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `{"endpoint":"https://script.google.com/macros/s/abc/exec","token":"t"}`)

	cfg, err := LoadConfigFrom(path)
	if err != nil {
		t.Fatalf("LoadConfigFrom 失败: %v", err)
	}
	if cfg.Endpoint != "https://script.google.com/macros/s/abc/exec" || cfg.Token != "t" {
		t.Fatalf("解析结果不符: %+v", cfg)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate 不应失败: %v", err)
	}
}

func TestLoadConfigMissingFileGivesGuidance(t *testing.T) {
	clearEnv(t)
	path := filepath.Join(t.TempDir(), "absent.json")
	_, err := LoadConfigFrom(path)
	if err == nil {
		t.Fatal("配置不存在应报错")
	}
	msg := err.Error()
	if !strings.Contains(msg, path) {
		t.Fatalf("错误信息应包含路径: %v", err)
	}
	if !strings.Contains(msg, "endpoint") {
		t.Fatalf("错误信息应给出放置指引: %v", err)
	}
}

func TestLoadConfigInvalidJSON(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `{"endpoint": not-json`)
	_, err := LoadConfigFrom(path)
	if err == nil || !strings.Contains(err.Error(), "不是合法 JSON") {
		t.Fatalf("非法 JSON 应报错: %v", err)
	}
}

func TestLoadConfigEnvOverridesFile(t *testing.T) {
	path := writeConfig(t, `{"endpoint":"https://file.example.com/exec","token":"file-token"}`)
	t.Setenv(EnvConfig, path)
	t.Setenv(EnvEndpoint, "https://env.example.com/exec")
	t.Setenv(EnvToken, "env-token")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if cfg.Endpoint != "https://env.example.com/exec" || cfg.Token != "env-token" {
		t.Fatalf("环境变量未覆盖配置: %+v", cfg)
	}
}

func TestLoadConfigEnvPartialOverride(t *testing.T) {
	path := writeConfig(t, `{"endpoint":"https://file.example.com/exec","token":"file-token"}`)
	t.Setenv(EnvConfig, path)
	t.Setenv(EnvEndpoint, "")
	t.Setenv(EnvToken, "env-token")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if cfg.Endpoint != "https://file.example.com/exec" {
		t.Fatalf("空环境变量不应覆盖 endpoint: %+v", cfg)
	}
	if cfg.Token != "env-token" {
		t.Fatalf("token 应被环境变量覆盖: %+v", cfg)
	}
}

func TestDefaultConfigPathHonoursEnv(t *testing.T) {
	t.Setenv(EnvConfig, "/tmp/custom-config.json")
	path, err := DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath 失败: %v", err)
	}
	if path != "/tmp/custom-config.json" {
		t.Fatalf("path = %q", path)
	}
}

func TestDefaultConfigPathFallsBackToHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(EnvConfig, "")
	stubHomeDir(t, home) // 避免回退到本机真实家目录
	path, err := DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath 失败: %v", err)
	}
	want := filepath.Join(home, DefaultConfigRelPath)
	if path != want {
		t.Fatalf("path = %q, 期望 %q", path, want)
	}
}

func TestValidateEndpointRules(t *testing.T) {
	cases := map[string]struct {
		cfg     Config
		wantErr string
	}{
		"https 合法":          {Config{Endpoint: "https://script.google.com/macros/s/x/exec", Token: "t"}, ""},
		"回环 http 合法":        {Config{Endpoint: "http://127.0.0.1:8080/exec", Token: "t"}, ""},
		"localhost http 合法": {Config{Endpoint: "http://localhost:8080/exec", Token: "t"}, ""},
		"外部 http 拒绝":        {Config{Endpoint: "http://example.com/exec", Token: "t"}, "只允许 https"},
		"缺 endpoint":        {Config{Token: "t"}, "缺少 endpoint"},
		"缺 token":           {Config{Endpoint: "https://x.example.com/exec"}, "缺少 token"},
		"协议不支持":             {Config{Endpoint: "ftp://x.example.com/exec", Token: "t"}, "协议不受支持"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := tc.cfg.Validate()
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("不应报错: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("err = %v, 期望包含 %q", err, tc.wantErr)
			}
		})
	}
}

func TestValidateErrorDoesNotLeakToken(t *testing.T) {
	cfg := Config{Endpoint: "http://example.com/exec", Token: testToken}
	err := cfg.Validate()
	if err == nil {
		t.Fatal("应报错")
	}
	if strings.Contains(err.Error(), testToken) {
		t.Fatalf("校验错误泄露了 token: %v", err)
	}
}

func TestLoadConfigAllowsEnvOnly(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvConfig, filepath.Join(t.TempDir(), "absent.json"))
	t.Setenv(EnvEndpoint, "https://env.example.com/exec")
	t.Setenv(EnvToken, "env-token")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("文件缺失但环境变量齐全时应可用: %v", err)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate 不应失败: %v", err)
	}
	if cfg.Endpoint != "https://env.example.com/exec" || cfg.Token != "env-token" {
		t.Fatalf("环境变量未生效: %+v", cfg)
	}
}

func TestLoadConfigMissingFileWithoutEnvErrors(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvConfig, filepath.Join(t.TempDir(), "absent.json"))

	_, err := LoadConfig()
	if err == nil {
		t.Fatal("无配置且无环境变量时应报错")
	}
	if !errors.Is(err, ErrConfigNotFound) {
		t.Fatalf("应返回 ErrConfigNotFound: %v", err)
	}
	if !strings.Contains(err.Error(), "endpoint") {
		t.Fatalf("应给出放置指引: %v", err)
	}
}

// stubHomeDir 注入 passwd 家目录查询的假实现。
func stubHomeDir(t *testing.T, dir string) {
	t.Helper()
	orig := homeDirLookup
	homeDirLookup = func() (string, error) { return dir, nil }
	t.Cleanup(func() { homeDirLookup = orig })
}

func TestDefaultConfigPathFallsBackToPasswdHome(t *testing.T) {
	clearEnv(t)
	realHome := t.TempDir()
	fakeHome := t.TempDir() // 模拟被改写后的隔离 HOME，里面没有配置
	t.Setenv("HOME", fakeHome)
	stubHomeDir(t, realHome)

	// 真实家目录存在配置时，应命中回退路径。
	realPath := filepath.Join(realHome, DefaultConfigRelPath)
	if err := os.MkdirAll(filepath.Dir(realPath), 0o700); err != nil {
		t.Fatalf("创建目录失败: %v", err)
	}
	if err := os.WriteFile(realPath, []byte(`{"endpoint":"https://x.example.com/exec","token":"t"}`), 0o600); err != nil {
		t.Fatalf("写文件失败: %v", err)
	}

	got, err := DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath 失败: %v", err)
	}
	if got != realPath {
		t.Fatalf("path = %q, 期望回退到 %q", got, realPath)
	}

	// 通过 LoadConfig 走完整链路，确认隔离 HOME 下仍能读到配置。
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if cfg.Endpoint != "https://x.example.com/exec" || cfg.Token != "t" {
		t.Fatalf("配置内容不符: %+v", cfg)
	}
}

func TestDefaultConfigPathPrefersCurrentHome(t *testing.T) {
	clearEnv(t)
	realHome := t.TempDir()
	fakeHome := t.TempDir()
	t.Setenv("HOME", fakeHome)
	stubHomeDir(t, realHome)

	for _, dir := range []string{realHome, fakeHome} {
		p := filepath.Join(dir, DefaultConfigRelPath)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatalf("创建目录失败: %v", err)
		}
		if err := os.WriteFile(p, []byte(`{"endpoint":"https://x/exec","token":"t"}`), 0o600); err != nil {
			t.Fatalf("写文件失败: %v", err)
		}
	}

	got, err := DefaultConfigPath()
	if err != nil {
		t.Fatalf("DefaultConfigPath 失败: %v", err)
	}
	if want := filepath.Join(fakeHome, DefaultConfigRelPath); got != want {
		t.Fatalf("path = %q, 期望优先使用当前 HOME 的 %q", got, want)
	}
}

func TestConfigPathCandidatesDedupesSameHome(t *testing.T) {
	clearEnv(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	stubHomeDir(t, home)

	paths, err := ConfigPathCandidates()
	if err != nil {
		t.Fatalf("ConfigPathCandidates 失败: %v", err)
	}
	if len(paths) != 1 {
		t.Fatalf("同一家目录应去重, 实际 %v", paths)
	}
}

func TestConfigPathCandidatesHonoursOverride(t *testing.T) {
	t.Setenv(EnvConfig, "/tmp/explicit.json")
	paths, err := ConfigPathCandidates()
	if err != nil {
		t.Fatalf("ConfigPathCandidates 失败: %v", err)
	}
	if len(paths) != 1 || paths[0] != "/tmp/explicit.json" {
		t.Fatalf("MEMCTL_CONFIG 应独占候选列表, 实际 %v", paths)
	}
}

func TestNamespaceDefaults(t *testing.T) {
	if got := (Config{}).EffectiveNamespace(); got != DefaultNamespace {
		t.Fatalf("空 namespace 应回退 %q, 实际 %q", DefaultNamespace, got)
	}
	if got := (Config{Namespace: "  "}).EffectiveNamespace(); got != DefaultNamespace {
		t.Fatalf("空白 namespace 应回退默认值, 实际 %q", got)
	}
	if got := (Config{Namespace: " team-x "}).EffectiveNamespace(); got != "team-x" {
		t.Fatalf("应去掉首尾空白, 实际 %q", got)
	}
}

func TestNamespaceFromConfigFile(t *testing.T) {
	clearEnv(t)
	path := writeConfig(t, `{"endpoint":"https://x.example.com/exec","token":"t","namespace":"demo"}`)

	cfg, err := LoadConfigFrom(path)
	if err != nil {
		t.Fatalf("LoadConfigFrom 失败: %v", err)
	}
	if got := cfg.EffectiveNamespace(); got != "demo" {
		t.Fatalf("namespace = %q, 期望 demo", got)
	}
}

func TestNamespaceEnvOverridesFile(t *testing.T) {
	path := writeConfig(t, `{"endpoint":"https://x.example.com/exec","token":"t","namespace":"file-ns"}`)
	t.Setenv(EnvConfig, path)
	t.Setenv(EnvEndpoint, "")
	t.Setenv(EnvToken, "")
	t.Setenv(EnvNamespace, "env-ns")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if got := cfg.EffectiveNamespace(); got != "env-ns" {
		t.Fatalf("环境变量未覆盖 namespace, 实际 %q", got)
	}
}

func TestNamespaceEmptyEnvKeepsFileValue(t *testing.T) {
	path := writeConfig(t, `{"endpoint":"https://x.example.com/exec","token":"t","namespace":"file-ns"}`)
	t.Setenv(EnvConfig, path)
	t.Setenv(EnvEndpoint, "")
	t.Setenv(EnvToken, "")
	t.Setenv(EnvNamespace, "")

	cfg, err := LoadConfig()
	if err != nil {
		t.Fatalf("LoadConfig 失败: %v", err)
	}
	if got := cfg.EffectiveNamespace(); got != "file-ns" {
		t.Fatalf("空环境变量不应覆盖文件值, 实际 %q", got)
	}
}

func TestValidateRejectsBadNamespace(t *testing.T) {
	cases := map[string]string{
		"含空格":   "team x",
		"含左方括号": "a[b",
		"含右方括号": "a]b",
		"含制表符":  "a\tb",
	}
	for name, ns := range cases {
		t.Run(name, func(t *testing.T) {
			cfg := Config{Endpoint: "https://x.example.com/exec", Token: "t", Namespace: ns}
			err := cfg.Validate()
			if err == nil || !strings.Contains(err.Error(), "namespace") {
				t.Fatalf("非法 namespace %q 应报错: %v", ns, err)
			}
		})
	}
}

func TestValidateAcceptsGoodNamespace(t *testing.T) {
	for _, ns := range []string{"ai", "demo", "team-x", "team_x", "ai2", ""} {
		cfg := Config{Endpoint: "https://x.example.com/exec", Token: "t", Namespace: ns}
		if err := cfg.Validate(); err != nil {
			t.Fatalf("namespace %q 应合法: %v", ns, err)
		}
	}
}
