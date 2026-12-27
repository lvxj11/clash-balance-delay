# clash-balance-delay

给 **mihomo / Clash 系内核** 的 `load-balance` 代理组增加「延迟筛选」能力的**纯说明补丁仓库**：本仓库不含上游源码，只保存目的说明、AI 操作手册与补丁参考文件。

> **非官方项目**：与 MetaCubeX、Dreamacro 均无关联，也未获任何官方背书。仓库名里的 `clash` 仅用于直观说明适用的内核类型。

## 这个项目要做什么

在官方 `load-balance` 组的节点分配上增加四个可选配置，让连接只派发给满足延迟条件的节点：

| 配置键 | 类型 / 单位 | 默认 | 语义 |
|---|---|---|---|
| `max-delay` | `uint16`，毫秒 | `0` / 不填 = 关闭 | 只派发给该组 `url` 健康检查最近一次延迟 ≤ 此值的节点 |
| `lowest-delay-count` | `uint16`，个数 | `0` / 不填 = 关闭 | 只派发给延迟最低的 K 个“存活且有测速记录”的节点 |
| `lowest-delay-ttl` | `uint`，秒 | `0` / 不填 = 默认 5 秒 | 最低延迟排名缓存刷新间隔；仅 `lowest-delay-count > 0` 时有效 |
| `strict` | `bool` | `false` | 无合格节点时：`false` 退回官方策略选择；`true` 返回组的 `empty-fallback` |

> **注意**：使用 `strict: true` 时应配置 `empty-fallback: REJECT`。`empty-fallback` 默认为 `COMPATIBLE`（实际是 `Direct` 变体），无合格节点时会直连造成流量泄漏。

执行规则、缓存、兜底等完整语义见 `AGENTS.md` 与 `patch/loadbalance_delay.go` 注释。

## 状态与定位

- **临时补丁配方**：这类能力已在官方需求清单中，但编写时尚未实现。官方一旦提供等价功能，就应直接使用官方选项，废弃本仓库对应内容。
- **基线参考**：`MetaCubeX/mihomo` `v1.19.36`，commit `d3dadabf36a8bc9b957f3b023e2b41d47cc17cd0`（GPL-3.0）。基线只作参考，每次使用应拉取当时的最新稳定版并重新核对。
- **为什么是纯说明仓库**：避免维护一个长期分叉；不对外发布改过的二进制，自用编译保留官方二进制名 `mihomo`，不影响配置与客户端兼容。详细操作方式见 `AGENTS.md`。

## 目录

```
README.md                     本文件（人读）
AGENTS.md                     AI 操作手册 + 完整语义/适用性检查/验证步骤
CODEBUDDY.md                  CodeBuddy 等工具的入口，指向 AGENTS.md
docs/config-example.yaml      配置示例
patch/loadbalance_delay.go        参考实现（新增文件）
patch/loadbalance_delay_test.go   参考测试（新增文件）
patch/loadbalance.go.hunks.md     官方文件要加的两处修改
```

## 怎么用

克隆本仓库后，让 AI 智能体按 `AGENTS.md` 操作：

1. 拉取官方最新稳定版源码（临时目录）；
2. **先查官方是否已实现等价功能**——有则直接用官方参数，不套补丁；
3. 核查 `patch/` 配方与官方当前源码的适用性（符号、`LastDelayForTestUrl` 语义、empty-fallback 行为等），不适用则适配或停下报告；
4. 套用补丁、运行测试、编译出本地可用的 `mihomo`（按官方方式编译，默认 `GOAMD64=v3`）；
5. 汇报上游 tag/commit、查重结论、改动与验证结果。

**不要**用定时/自动工作流直接改源码或发布；只在人明确要求时手动让 AI 执行。

## 编译方式（与官方一致）

与官方 `Makefile` / CI 保持一致，本地编译使用：

```bash
VERSION=$(git describe --tags)
BUILDTIME=$(date -u)
CGO_ENABLED=0 GOAMD64=v3 go build -tags with_gvisor -trimpath \
  -ldflags "-X 'github.com/metacubex/mihomo/constant.Version=${VERSION}' \
    -X 'github.com/metacubex/mihomo/constant.BuildTime=${BUILDTIME}' \
    -w -s -buildid=" \
  -o mihomo .
```

- **`GOAMD64=v3` 默认开启**，与官方 `linux-amd64` 发布构建一致；需要兼容较老的 amd64 CPU 时改用 `GOAMD64=v1`（对应官方 `linux-amd64-compatible`）。
- **`-w -s -buildid=`** 是官方发布使用的剥离参数：去掉 DWARF 调试信息、符号表与 build id。漏掉会导致体积明显偏大（未剥离约 90M，按官方方式剥离后约 64M）。
- 其余 `CGO_ENABLED=0`、`-tags with_gvisor`、`-trimpath` 以及 `Version`/`BuildTime` 注入也与官方构建一致。

## 验证

```bash
go test ./adapter/outboundgroup/ -count=1
go test ./adapter/outboundgroup/ -run 'TestDelayFilter|TestLoadBalance' -count=1 -v
go vet ./adapter/outboundgroup/
go build ./...
./mihomo -t -f config.yaml    # 配置冒烟，-t 为官方自带的配置测试参数
```

## 许可与归属

- 上游 mihomo 及其源码遵循 GPL-3.0，版权归 MetaCubeX 及原作者所有；使用时请遵守其许可证，保留版权与修改说明。
- 本仓库的说明文字与 `patch/` 中的增量实现为本地原创内容；将其应用到上游源码并分发时，整体仍须遵循 GPL-3.0。
- 仅在个人使用场景下本地编译，不公开分发修改后的二进制；若将来要公开分发构建产物，请先处理 GPL 源码提供与下游命名问题（项目/产物名称不得含 `mihomo`）。
