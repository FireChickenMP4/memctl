// Package redact 在写入 Google Drive 前拦截明显的敏感信息。
// 设计取舍：只做高置信度模式匹配，宁可漏报低置信度内容，也不要误伤
// 正常技术文档（例如变量名 MEMCTL_CREDENTIALS、普通驼峰标识符）。
package redact

import (
	"fmt"
	"regexp"
)

// Violation 描述一次命中。只保留规则名，绝不携带命中的原文。
type Violation struct {
	Rule string
}

func (v *Violation) Error() string {
	return fmt.Sprintf("检测到敏感信息（规则 %s），已拒绝写入", v.Rule)
}

type rule struct {
	name string
	re   *regexp.Regexp
}

// 规则顺序即报告优先级：私钥危害最大，优先报告。
var rules = []rule{
	{"pem-private-key", regexp.MustCompile(`-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----`)},
	{"google-api-key", regexp.MustCompile(`AIza[0-9A-Za-z_\-]{35}`)},
	{"google-oauth-token", regexp.MustCompile(`ya29\.[0-9A-Za-z._\-]{10,}`)},
	// 前缀用 \b 限定，避免 disk-usage、task-management 这类普通词尾被误判成 key。
	{"openai-api-key", regexp.MustCompile(`\bsk-[A-Za-z0-9_\-]{20,}`)},
	{"github-token", regexp.MustCompile(`ghp_[A-Za-z0-9]{20,}`)},
	{"github-fine-grained-token", regexp.MustCompile(`github_pat_[A-Za-z0-9_]{20,}`)},
	{"service-account-private-key", regexp.MustCompile(`"private_key"\s*:\s*"-----BEGIN`)},
	// Apps Script 中转的 token 是长十六进制串。必须同时出现敏感键名
	// （token/secret/key/password 等）才拦截，避免把 64 位 SHA-256 哈希或
	// git commit hash 当成密钥误报。
	// 键名允许带前缀（MEMCTL_TOKEN、access_token、client_secret、secret_key）
	// 与 Google Docs 导出的下划线转义（api\_key），这些是记忆文档里的真实写法。
	{"high-entropy-hex-token", regexp.MustCompile(`(?i)(?:^|[^A-Za-z0-9])[A-Za-z0-9_\\-]*(?:token|secret|password|passwd|key)["\']?\s*[:=]\s*["\']?[0-9a-f]{48,}`)},
}

// Scan 扫描文本，命中任意规则时返回 *Violation。
// 返回的错误信息只包含规则名，调用方可以直接打印或上报日志。
func Scan(text string) error {
	for _, r := range rules {
		if r.re.MatchString(text) {
			return &Violation{Rule: r.name}
		}
	}
	return nil
}

// RuleNames 返回已启用的规则名，便于文档与自检使用。
func RuleNames() []string {
	names := make([]string, 0, len(rules))
	for _, r := range rules {
		names = append(names, r.name)
	}
	return names
}
