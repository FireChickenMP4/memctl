package redact

import (
	"errors"
	"strings"
	"testing"
)

// 下面的「密钥样本」全部在运行时拼出来：源码里不出现能被 GitHub secret scanning
// 命中的完整字面量，避免仓库被误报成泄露，同时仍然覆盖到每一条扫描规则。
var (
	fakePEMPrivateKey = "-----BEGIN " + "RSA PRIVATE KEY-----"
	fakeGoogleAPIKey  = "AIza" + strings.Repeat("x", 35)
	fakeOAuthToken    = "ya" + "29." + strings.Repeat("a", 24)
	fakeOpenAIKey     = "sk" + "-" + strings.Repeat("a", 24)
	fakeGitHubToken   = "gh" + "p_" + strings.Repeat("a", 24)
	fakeGitHubPAT     = "github" + "_pat_" + strings.Repeat("a", 24)
)

func TestScanBlocksSensitiveContent(t *testing.T) {
	cases := map[string]struct {
		text string
		rule string
	}{
		"PEM 私钥": {
			text: fakePEMPrivateKey + "\nMIIE...\n-----END RSA PRIVATE KEY-----",
			rule: "pem-private-key",
		},
		"Google API key": {
			text: "const key = \"" + fakeGoogleAPIKey + "\"",
			rule: "google-api-key",
		},
		"Google OAuth token": {
			text: "Authorization: Bearer " + fakeOAuthToken,
			rule: "google-oauth-token",
		},
		"OpenAI key": {
			text: "OPENAI_API_KEY=" + fakeOpenAIKey,
			rule: "openai-api-key",
		},
		"GitHub classic token": {
			text: "token: " + fakeGitHubToken,
			rule: "github-token",
		},
		"GitHub fine-grained token": {
			text: "token: " + fakeGitHubPAT,
			rule: "github-fine-grained-token",
		},
		"高熵十六进制 token": {
			text: "token: 0123456789abcdef0123456789abcdef0123456789abcdef",
			rule: "high-entropy-hex-token",
		},
		"Service Account JSON": {
			text: `{"type":"service_account","private_key":"-----BEGIN ` + "PRIVATE KEY" + `-----\nMIIE"}`,
			rule: "pem-private-key",
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := Scan(tc.text)
			if err == nil {
				t.Fatalf("应命中规则 %s，实际未拦截", tc.rule)
			}
			var v *Violation
			if !errors.As(err, &v) {
				t.Fatalf("err 类型 = %T, 期望 *Violation", err)
			}
			if v.Rule != tc.rule {
				t.Fatalf("命中规则 = %q, 期望 %q", v.Rule, tc.rule)
			}
			// 报错信息绝不能回显敏感原文。
			msg := err.Error()
			for _, secret := range sensitiveFragments(tc.text) {
				if strings.Contains(msg, secret) {
					t.Fatalf("错误信息泄露了敏感原文片段 %q: %s", secret, msg)
				}
			}
			if !strings.Contains(msg, tc.rule) {
				t.Fatalf("错误信息应包含规则名: %s", msg)
			}
		})
	}
}

// sensitiveFragments 提取用于「不得回显」断言的片段。
func sensitiveFragments(text string) []string {
	var out []string
	for _, f := range []string{"AIza", "ya" + "29.", "sk-", "gh" + "p_", "github" + "_pat_", "MIIE", "0123456789abcdef"} {
		if strings.Contains(text, f) {
			out = append(out, f)
		}
	}
	return out
}

func TestScanAllowsNormalDocuments(t *testing.T) {
	text := `# [MEM][demo][global] PROFILE

Metadata:
- revision: 3
- updated_by: local-agent

## 环境

- 配置文件路径由 MEMCTL_CONFIG 覆盖，默认 ~/.config/memctl/config.json
- endpoint 与 token 可分别用 MEMCTL_ENDPOINT / MEMCTL_TOKEN 覆盖
- 说明：MEMCTL_TOKEN 未设置时回落到配置文件
- 脚本名：disk-usage-monitoring、task-management-script
- 说明：中转部署后需要完成一次授权
- 命令：memctl push board ./board.md --dry-run
`
	if err := Scan(text); err != nil {
		t.Fatalf("正常技术文档被误报: %v", err)
	}
}

func TestScanEmptyText(t *testing.T) {
	if err := Scan(""); err != nil {
		t.Fatalf("空文本不应报错: %v", err)
	}
}

func TestRuleNames(t *testing.T) {
	names := RuleNames()
	if len(names) == 0 {
		t.Fatal("规则列表为空")
	}
	for _, n := range names {
		if strings.TrimSpace(n) == "" {
			t.Fatalf("规则名不能为空: %v", names)
		}
	}
}

const hex64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestHighEntropyHexRequiresSensitiveKey(t *testing.T) {
	cases := map[string]string{
		"token 键":        "token: " + hex64,
		"secret 赋值":      "secret = \"" + hex64 + "\"",
		"API_KEY 大写下划线":  "API_KEY: " + hex64,
		"api-key 连字符":    "api-key=" + hex64,
		"private_key 前缀": `"private_key": "` + hex64 + `"`,
		"password 键":     "password: " + hex64,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			err := Scan(text)
			if err == nil {
				t.Fatalf("应命中 high-entropy-hex-token: %s", text)
			}
			var v *Violation
			if !errors.As(err, &v) || v.Rule != "high-entropy-hex-token" {
				t.Fatalf("命中规则不符: %v", err)
			}
			if strings.Contains(err.Error(), hex64) {
				t.Fatalf("错误信息泄露了 hex 原文: %v", err)
			}
		})
	}
}

func TestHighEntropyHexIgnoresPlainHashes(t *testing.T) {
	cases := map[string]string{
		"SHA-256 校验和":     "- sha256: " + hex64,
		"checksum 键":      "checksum: " + hex64,
		"git commit hash": "- commit 0123456789abcdef0123456789abcdef01234567",
		"裸 64 位 hex":      "指纹 " + hex64,
		"文档 ID":           "- doc_id: " + hex64,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if err := Scan(text); err != nil {
				t.Fatalf("普通哈希不应误报: %v", err)
			}
		})
	}
}

func TestHexTokenNeeds48Chars(t *testing.T) {
	if err := Scan("token: " + strings.Repeat("a", 47)); err != nil {
		t.Fatalf("47 位 hex 不应拦截: %v", err)
	}
	if err := Scan("token: " + strings.Repeat("a", 48)); err == nil {
		t.Fatal("48 位 hex 应拦截")
	}
}

func TestHighEntropyHexCoversPrefixedKeys(t *testing.T) {
	// 真实记忆文档里最常见的写法：环境变量名与 snake_case 键名。
	cases := map[string]string{
		"MEMCTL_TOKEN 赋值": "MEMCTL_TOKEN=" + hex64,
		"access_token 键":  "access_token: " + hex64,
		"refresh_token":   "refresh_token = " + hex64,
		"client_secret":   "client_secret: " + hex64,
		"secret_key":      "secret_key=" + hex64,
		"下划线转义的 api_key":  "api\\_key: " + hex64,
		"apikey 连写":       "apikey=" + hex64,
		"JSON 带前缀键":       `{"MEMCTL_TOKEN": "` + hex64 + `"}`,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if err := Scan(text); err == nil {
				t.Fatalf("应命中 high-entropy-hex-token: %s", text)
			}
		})
	}
}

func TestHighEntropyHexStillIgnoresUnrelatedKeys(t *testing.T) {
	cases := map[string]string{
		"sha256 键":   "- sha256: " + hex64,
		"git commit": "commit 0123456789abcdef0123456789abcdef01234567",
		"文档 id":      "- doc_id: " + hex64,
		"裸 hex":      "指纹 " + hex64,
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) {
			if err := Scan(text); err != nil {
				t.Fatalf("不应误报: %v", err)
			}
		})
	}
}
