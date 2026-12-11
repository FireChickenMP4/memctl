# memctl

本地 coding agent 与 Google Drive 之间的跨端记忆同步 CLI。

Drive 里放三份原生 Google Docs 当「全局记忆 + 交接板」，本地用 `memctl`
把它们当成 Markdown 文件读写：`pull` 导出为 `text/markdown`，`push` 用同一格式写回。
适合在台式机、笔记本、云端沙箱之间传递上下文，或者让本地 agent 与网页端 agent
交换进展。

## 设计边界

- **零外部依赖**：只用 Go 标准库（`net/http`、`encoding/json`、`flag`），
  编译出来是单个可执行文件，没有 SDK、没有 OAuth 库。
- **本地不持有 Google 凭证**：所有 Drive 调用由部署在 Google Apps Script 的
  Web App 中转完成，本地只有 `endpoint` + 共享 `token`。
- **Google Docs <-> Markdown 双向转换**：读写都走 Drive 的 `text/markdown`
  导出/导入能力；解析层兼容 Docs 导出后的反引号、加粗、下划线转义等变形。
- **客户端乐观锁**：文档头部有 `revision`，`push` 会先读远端比对，不一致就拒绝写入，
  `--force` 才覆盖。这是尽力而为的检查，不是服务端 CAS。
- **写前脱敏**：`push` 与 `handoff` 在写入前扫描私钥、token、常见密钥前缀与高熵十六进制
  密钥，命中直接拒绝，报错只回规则名不回原文。
- **只管全局记忆**：项目内的代码级记忆留在各自仓库（例如 `.ai/`），不占跨端文档。

## 3 分钟部署中转

1. 打开 <https://script.google.com> 新建项目，把 `relay/Code.gs` 粘进 `Code.gs`，
   把 `relay/appsscript.json` 的内容填进「项目设置 -> 显示 `appsscript.json`」。
2. `relay/appsscript.json` 已在 `dependencies.enabledAdvancedServices` 里声明 Drive API v3
   （`userSymbol` 为 `Drive`），粘进清单后 Apps Script 会自动挂载该服务；
   若编辑器里没出现，在左侧「服务」里手动添加 Drive API v3。
   `Code.gs` 通过 `UrlFetchApp` 直连 Drive REST 端点，不需要额外 SDK。
3. 「项目设置 -> 脚本属性」添加两项：
   - `MEMCTL_TOKEN`：自己生成的长随机串（建议 32 字节以上），本地配置必须一致。
   - `MEMCTL_PREFIX`：可选，文档标题前缀，默认 `[MEM]`。
4. 「部署 -> 新建部署 -> Web 应用」，执行身份选「我」，访问权限选「任何人」，
   复制形如 `https://script.google.com/macros/s/<DEPLOY_ID>/exec` 的地址。
5. 首次调用会弹一次授权，同意后即生效。Apps Script 对 POST 会返回 302 跳转，
   `memctl` 已处理这个重定向链路。

在 Drive 里建三份原生 Google Docs，标题按下面的命名约定，内容随意（建议一开始只写
一个 `Metadata:` 块，见「文档格式」）。

## 中转协议

所有请求都是 `POST <endpoint>`（`Content-Type: application/json`），携带共享 token。

| action | 请求体 | 成功响应 |
| --- | --- | --- |
| `ls` | `{"token":"...","action":"ls"}` | `{"ok":true,"files":[{"id","name","modifiedTime"}]}` |
| `pull` | 追加 `"title":"<标题>"` | `{"ok":true,"file":{...},"content":"<Markdown>"}` |
| `push` | 追加 `"title"` 与 `"content"` | `{"ok":true,"file":{...}}` |

失败统一为 `{"ok":false,"error":"...","detail":"..."}`。常见 `error`：
`unauthorized`（token 不匹配）、`forbidden_title_prefix`（标题不在前缀内）、
`doc_not_found`、`ambiguous_doc_title`（同名文档不止一份）、`internal_error`。
`doc_not_found` 会被客户端识别为「文档不存在」。

## 本地配置

默认路径 `~/.config/memctl/config.json`，权限建议 `600`：

```json
{
  "endpoint": "https://script.google.com/macros/s/<DEPLOY_ID>/exec",
  "token": "<与 MEMCTL_TOKEN 相同>",
  "namespace": "ai"
}
```

环境变量优先级高于配置文件：

| 变量 | 作用 |
| --- | --- |
| `MEMCTL_CONFIG` | 指定配置文件路径 |
| `MEMCTL_ENDPOINT` | 覆盖 endpoint |
| `MEMCTL_TOKEN` | 覆盖 token |
| `MEMCTL_NAMESPACE` | 覆盖 namespace |

`namespace` 决定文档标题标签，默认 `ai`；不允许空白和方括号。
改了 HOME 的隔离环境（多账号、沙箱）读不到 `$HOME` 下的配置时，会自动回退到
`/etc/passwd` 里记录的真实家目录，不用复制 `config.json`。

## 用法

```
memctl ls [--verbose]
memctl pull <target> [-o <path>]
memctl push <target> <file> [--by <agent>] [--dry-run] [--force]
memctl handoff --project <name> --to <agent> --done <text> [--decisions <text>] --next <text> [--by <agent>] [--dry-run]
```

`target` 可以是别名或精确标题：

| 别名 | 标题（`<ns>` 为 namespace） |
| --- | --- |
| `profile` | `[MEM][<ns>][global] PROFILE` |
| `index` | `[MEM][<ns>][global] ACTIVE-INDEX` |
| `board` | `[MEM][<ns>][handoff] BOARD` |

示例：

```bash
# 看有哪些文档（默认不打印底层 id）
memctl ls

# 拉取到 stdout，或原子写入文件（先写临时文件再 rename，权限 0600）
memctl pull profile
memctl pull board -o board.md

# 写回前先预览：会打印 revision 变化、updated_at/updated_by 与内容预览
memctl push index ./index.md --dry-run --by local-agent
memctl push index ./index.md --by local-agent

# 在交接板顶部插一条记录（自动递增 revision，历史条目不删改）
memctl handoff --project demo \
  --to web-agent --by local-agent \
  --done "实现 CLI 四个子命令" \
  --decisions "用 Apps Script 中转，本地不存 Google 凭证" \
  --next "在网页端实读交接板验证闭环"
```

`--by` 用来标明写入来源，方便多端排查；不填时默认 `local-agent`。
`push` / `handoff` 都支持 `--dry-run`，写云端之前建议先跑一次。

## 文档格式

`memctl` 依赖文档头部的 `Metadata:` 块：

```markdown
# 标题

Metadata:
- revision: 3
- updated_at: 2026-12-10T08:00:00Z
- updated_by: local-agent

## 正文
```

- 解析兼容 Google Docs 导出后的变形：`**Metadata:**`、`` `Metadata:` ``、
  列表项带两空格缩进、下划线被转义成 `updated\_at`。
- 写回时统一规范化为上面的干净形式，未知的键按原顺序保留。
- 缺少有效 `revision` 时 `push` / `handoff` 直接报错，不会静默改写文档。
- `handoff` 要求文档里有「交接记录」标题（`#`、`##`、`# **交接记录**`、
  `# **`交接记录`**` 都能识别），新条目插在标题正下方，因此多次 handoff 天然倒序。

## 安全说明

- `token` 是唯一的鉴权手段，泄露即等于拿到这三份文档的读写权；请用长随机串，
  并只把 `config.json` 权限设成 `600`。
- 中转只允许操作标题以 `MEMCTL_PREFIX` 开头的文档，即使 token 泄露也不会变成
  任意 Drive 文件读取器。
- 客户端写前脱敏是第一道闸，不是唯一防线：不要把密钥写进记忆文档。
- 乐观锁挡不住「两端几乎同时写入」的窗口；需要强一致要在中转侧做基于 revision 的
  条件写入。

## 开发

```bash
gofmt -l .        # 无输出
go vet ./...
go test -race ./...
go build -o memctl ./cmd/memctl
```

目录：

```
cmd/memctl          参数路由与装配
internal/app        子命令逻辑（依赖 Client 接口，可用 fake 单测）
internal/driveclient 配置加载与 Apps Script 中转客户端
internal/memdoc     Metadata 解析/改写与交接条目插入
internal/redact     写入前的敏感信息扫描
relay               Apps Script 中转模板
```

## License

MIT
